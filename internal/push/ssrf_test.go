package push

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestValidateEndpoint(t *testing.T) {
	tooLong := "https://fcm.googleapis.com/fcm/send/" + strings.Repeat("a", 2048)

	cases := []struct {
		name     string
		endpoint string
		wantErr  error
	}{
		{name: "valid https", endpoint: "https://fcm.googleapis.com/fcm/send/abc123", wantErr: nil},
		{name: "valid explicit 443", endpoint: "https://updates.push.services.mozilla.com:443/wpush/v2/abc", wantErr: nil},
		{name: "empty", endpoint: "", wantErr: ErrInvalidEndpoint},
		{name: "too long", endpoint: tooLong, wantErr: ErrInvalidEndpoint},
		{name: "http scheme", endpoint: "http://fcm.googleapis.com/fcm/send/abc", wantErr: ErrInvalidEndpoint},
		{name: "userinfo", endpoint: "https://user:pass@fcm.googleapis.com/fcm/send/abc", wantErr: ErrInvalidEndpoint},
		{name: "port 8443", endpoint: "https://fcm.googleapis.com:8443/fcm/send/abc", wantErr: ErrInvalidEndpoint},
		{name: "loopback ipv4", endpoint: "https://127.0.0.1/push", wantErr: ErrInvalidEndpoint},
		{name: "loopback ipv6", endpoint: "https://[::1]/push", wantErr: ErrInvalidEndpoint},
		{name: "private 10/8", endpoint: "https://10.0.0.1/push", wantErr: ErrInvalidEndpoint},
		{name: "private 172.16/12", endpoint: "https://172.16.5.4/push", wantErr: ErrInvalidEndpoint},
		{name: "private 192.168/16", endpoint: "https://192.168.1.10/push", wantErr: ErrInvalidEndpoint},
		{name: "link local metadata", endpoint: "https://169.254.169.254/latest/meta-data/", wantErr: ErrInvalidEndpoint},
		{name: "cgnat", endpoint: "https://100.64.0.1/push", wantErr: ErrInvalidEndpoint},
		{name: "multicast", endpoint: "https://224.0.0.1/push", wantErr: ErrInvalidEndpoint},
		{name: "unspecified", endpoint: "https://0.0.0.0/push", wantErr: ErrInvalidEndpoint},
		{name: "ipv4 mapped loopback", endpoint: "https://[::ffff:127.0.0.1]/push", wantErr: ErrInvalidEndpoint},
		{name: "ipv6 unique local", endpoint: "https://[fc00::1]/push", wantErr: ErrInvalidEndpoint},
		{name: "ipv6 link local", endpoint: "https://[fe80::1]/push", wantErr: ErrInvalidEndpoint},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ValidateEndpoint(tc.endpoint)
			if !errors.Is(err, tc.wantErr) {
				t.Errorf("ValidateEndpoint(%q) err = %v, want %v", tc.endpoint, err, tc.wantErr)
			}
		})
	}
}

func TestValidateEndpointWithResolver(t *testing.T) {
	resolver := func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
	}
	if _, err := ValidateEndpointWithResolver(context.Background(), "https://evil.example/push", resolver); !errors.Is(err, ErrInvalidEndpoint) {
		t.Errorf("err = %v, want ErrInvalidEndpoint", err)
	}

	publicResolver := func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("142.250.79.106")}, nil
	}
	if _, err := ValidateEndpointWithResolver(context.Background(), "https://fcm.googleapis.com/fcm/send/abc", publicResolver); err != nil {
		t.Errorf("err = %v, want nil", err)
	}
}

func TestNewSafeHTTPClient_BlocksPrivateDialAndRedirects(t *testing.T) {
	dialCalled := false
	var dialedAddr string

	rebindClient := NewSafeHTTPClient(
		5*time.Second,
		func(context.Context, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("169.254.169.254")}, nil
		},
		func(_ context.Context, _, addr string) (net.Conn, error) {
			dialCalled = true
			dialedAddr = addr
			return nil, errors.New("should not dial")
		},
	)

	if rebindClient.Timeout != 5*time.Second {
		t.Fatalf("Timeout = %s, want 5s", rebindClient.Timeout)
	}
	if err := rebindClient.CheckRedirect(&http.Request{}, nil); !errors.Is(err, http.ErrUseLastResponse) {
		t.Fatalf("CheckRedirect err = %v, want ErrUseLastResponse", err)
	}

	tr, ok := rebindClient.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("Transport type = %T, want *http.Transport", rebindClient.Transport)
	}
	if _, err := tr.DialContext(context.Background(), "tcp", "rebind.example:443"); !errors.Is(err, ErrInvalidEndpoint) {
		t.Errorf("DialContext err = %v, want ErrInvalidEndpoint", err)
	}
	if dialCalled {
		t.Errorf("dialer called unexpectedly for %s", dialedAddr)
	}

	if _, err := tr.DialContext(context.Background(), "tcp", "fcm.googleapis.com:8443"); !errors.Is(err, ErrInvalidEndpoint) {
		t.Errorf("DialContext port 8443 err = %v, want ErrInvalidEndpoint", err)
	}

	publicClient := NewSafeHTTPClient(
		5*time.Second,
		func(context.Context, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("142.250.79.106")}, nil
		},
		func(_ context.Context, _, addr string) (net.Conn, error) {
			dialedAddr = addr
			return nil, errors.New("dial reached")
		},
	)
	publicTr := publicClient.Transport.(*http.Transport)
	if publicTr.Proxy != nil {
		t.Errorf("Transport.Proxy is non-nil, want nil")
	}
	_, err := publicTr.DialContext(context.Background(), "tcp", "fcm.googleapis.com:443")
	if err == nil || err.Error() != "dial reached" {
		t.Fatalf("DialContext public err = %v, want dial reached", err)
	}
	if dialedAddr != "142.250.79.106:443" {
		t.Errorf("dialedAddr = %q, want validated IP literal 142.250.79.106:443", dialedAddr)
	}

	var attempts []string
	fallbackClient := NewSafeHTTPClient(
		5*time.Second,
		func(context.Context, string) ([]netip.Addr, error) {
			return []netip.Addr{
				netip.MustParseAddr("142.250.79.106"),
				netip.MustParseAddr("142.250.79.107"),
			}, nil
		},
		func(_ context.Context, _, addr string) (net.Conn, error) {
			attempts = append(attempts, addr)
			if len(attempts) == 1 {
				return nil, errors.New("first ip failed")
			}
			return nil, errors.New("second ip reached")
		},
	)
	_, err = fallbackClient.Transport.(*http.Transport).DialContext(context.Background(), "tcp", "fcm.googleapis.com:443")
	if err == nil || err.Error() != "second ip reached" {
		t.Fatalf("fallback err = %v, want second ip reached", err)
	}
	if len(attempts) != 2 || attempts[0] != "142.250.79.106:443" || attempts[1] != "142.250.79.107:443" {
		t.Errorf("attempts = %v, want both validated IPs tried", attempts)
	}
}
