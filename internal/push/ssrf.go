package push

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"time"
)

const (
	maxEndpointLength  = 2048
	defaultHTTPTimeout = 5 * time.Second
)

var (
	cgnatPrefix = netip.MustParsePrefix("100.64.0.0/10")
	linkLocalV4 = netip.MustParsePrefix("169.254.0.0/16")
)

func DefaultResolver(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

func ValidateEndpoint(raw string) (*url.URL, error) {
	if len(raw) == 0 || len(raw) > maxEndpointLength {
		return nil, ErrInvalidEndpoint
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, ErrInvalidEndpoint
	}
	if u.Scheme != "https" || u.User != nil {
		return nil, ErrInvalidEndpoint
	}
	host := u.Hostname()
	if host == "" {
		return nil, ErrInvalidEndpoint
	}
	if port := u.Port(); port != "" && port != "443" {
		return nil, ErrInvalidEndpoint
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		if err := validatePublicAddr(addr); err != nil {
			return nil, err
		}
	}
	return u, nil
}

func ValidateEndpointWithResolver(ctx context.Context, raw string, resolver Resolver) (*url.URL, error) {
	u, err := ValidateEndpoint(raw)
	if err != nil {
		return nil, err
	}
	host := u.Hostname()
	if _, err := netip.ParseAddr(host); err == nil {
		return u, nil
	}
	if resolver == nil {
		resolver = DefaultResolver
	}
	addrs, err := resolver(ctx, host)
	if err != nil || len(addrs) == 0 {
		return nil, ErrInvalidEndpoint
	}
	for _, addr := range addrs {
		if err := validatePublicAddr(addr); err != nil {
			return nil, err
		}
	}
	return u, nil
}

func validatePublicAddr(addr netip.Addr) error {
	addr = addr.Unmap()
	if !addr.IsValid() || !addr.IsGlobalUnicast() {
		return ErrInvalidEndpoint
	}
	if addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() || addr.IsMulticast() || addr.IsUnspecified() {
		return ErrInvalidEndpoint
	}
	if cgnatPrefix.Contains(addr) || linkLocalV4.Contains(addr) {
		return ErrInvalidEndpoint
	}
	return nil
}

func NewSafeHTTPClient(timeout time.Duration, resolver Resolver, dial func(ctx context.Context, network, addr string) (net.Conn, error)) *http.Client {
	if timeout <= 0 {
		timeout = defaultHTTPTimeout
	}
	if resolver == nil {
		resolver = DefaultResolver
	}
	if dial == nil {
		d := &net.Dialer{Timeout: timeout}
		dial = d.DialContext
	}

	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		return safeDial(ctx, network, addr, resolver, dial)
	}

	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func safeDial(ctx context.Context, network, addr string, resolver Resolver, dial func(ctx context.Context, network, addr string) (net.Conn, error)) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || port != "443" {
		return nil, ErrInvalidEndpoint
	}
	if literal, err := netip.ParseAddr(host); err == nil {
		if err := validatePublicAddr(literal); err != nil {
			return nil, err
		}
		return dial(ctx, network, net.JoinHostPort(literal.Unmap().String(), port))
	}
	addrs, err := resolver(ctx, host)
	if err != nil || len(addrs) == 0 {
		return nil, ErrInvalidEndpoint
	}
	for _, candidate := range addrs {
		if err := validatePublicAddr(candidate); err != nil {
			return nil, err
		}
	}
	var lastErr error
	for _, candidate := range addrs {
		conn, err := dial(ctx, network, net.JoinHostPort(candidate.Unmap().String(), port))
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	return nil, lastErr
}
