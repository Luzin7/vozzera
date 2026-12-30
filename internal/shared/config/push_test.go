package config

import (
	"errors"
	"testing"

	"github.com/SherClockHolmes/webpush-go"
)

func TestValidatePushConfig(t *testing.T) {
	priv, pub, err := webpush.GenerateVAPIDKeys()
	if err != nil {
		t.Fatalf("GenerateVAPIDKeys() erro: %v", err)
	}
	otherPriv, _, err := webpush.GenerateVAPIDKeys()
	if err != nil {
		t.Fatalf("GenerateVAPIDKeys() erro: %v", err)
	}

	tests := []struct {
		name    string
		config  PushConfig
		enabled bool
		wantErr error
	}{
		{name: "all empty disabled", config: PushConfig{}, enabled: false, wantErr: nil},
		{name: "valid mailto", config: PushConfig{PublicKey: pub, PrivateKey: priv, Subject: "mailto:ops@vozzera.com"}, enabled: true, wantErr: nil},
		{name: "valid https", config: PushConfig{PublicKey: pub, PrivateKey: priv, Subject: "https://vozzera.com"}, enabled: true, wantErr: nil},
		{name: "partial only public key", config: PushConfig{PublicKey: pub}, enabled: false, wantErr: ErrVAPIDConfigIncomplete},
		{name: "partial missing subject", config: PushConfig{PublicKey: pub, PrivateKey: priv}, enabled: false, wantErr: ErrVAPIDConfigIncomplete},
		{name: "partial only subject", config: PushConfig{Subject: "mailto:ops@vozzera.com"}, enabled: false, wantErr: ErrVAPIDConfigIncomplete},
		{name: "invalid public key", config: PushConfig{PublicKey: "not-base64!!!", PrivateKey: priv, Subject: "mailto:ops@vozzera.com"}, enabled: false, wantErr: ErrVAPIDPublicKeyInvalid},
		{name: "invalid private key", config: PushConfig{PublicKey: pub, PrivateKey: "short", Subject: "mailto:ops@vozzera.com"}, enabled: false, wantErr: ErrVAPIDPrivateKeyInvalid},
		{name: "mismatched keypair", config: PushConfig{PublicKey: pub, PrivateKey: otherPriv, Subject: "mailto:ops@vozzera.com"}, enabled: false, wantErr: ErrVAPIDKeyPairMismatch},
		{name: "invalid subject http", config: PushConfig{PublicKey: pub, PrivateKey: priv, Subject: "http://vozzera.com"}, enabled: false, wantErr: ErrVAPIDSubjectInvalid},
		{name: "invalid subject bare email", config: PushConfig{PublicKey: pub, PrivateKey: priv, Subject: "ops@vozzera.com"}, enabled: false, wantErr: ErrVAPIDSubjectInvalid},
		{name: "invalid subject mailto bad addr", config: PushConfig{PublicKey: pub, PrivateKey: priv, Subject: "mailto:not-an-email"}, enabled: false, wantErr: ErrVAPIDSubjectInvalid},
		{name: "invalid subject https no host", config: PushConfig{PublicKey: pub, PrivateKey: priv, Subject: "https://"}, enabled: false, wantErr: ErrVAPIDSubjectInvalid},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.config.Enabled(); got != tt.enabled {
				t.Errorf("Enabled() = %v, want %v", got, tt.enabled)
			}
			if err := tt.config.Validate(); !errors.Is(err, tt.wantErr) {
				t.Errorf("Validate() = %v, want %v", err, tt.wantErr)
			}
		})
	}
}
