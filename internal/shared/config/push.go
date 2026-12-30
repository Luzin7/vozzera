package config

import (
	"bytes"
	"crypto/ecdh"
	"encoding/base64"
	"errors"
	"net/mail"
	"net/url"
	"os"
	"strings"
)

var (
	ErrVAPIDConfigIncomplete  = errors.New("VAPID_PUBLIC_KEY, VAPID_PRIVATE_KEY e VAPID_SUBJECT devem ser todas definidas ou todas vazias")
	ErrVAPIDPublicKeyInvalid  = errors.New("VAPID_PUBLIC_KEY inválida")
	ErrVAPIDPrivateKeyInvalid = errors.New("VAPID_PRIVATE_KEY inválida")
	ErrVAPIDKeyPairMismatch   = errors.New("VAPID_PUBLIC_KEY não corresponde a VAPID_PRIVATE_KEY")
	ErrVAPIDSubjectInvalid    = errors.New("VAPID_SUBJECT deve ser mailto:<email> ou https://<host>")
)

type PushConfig struct {
	PublicKey  string
	PrivateKey string
	Subject    string
}

func loadPushConfig() PushConfig {
	return PushConfig{
		PublicKey:  strings.TrimSpace(os.Getenv("VAPID_PUBLIC_KEY")),
		PrivateKey: strings.TrimSpace(os.Getenv("VAPID_PRIVATE_KEY")),
		Subject:    strings.TrimSpace(os.Getenv("VAPID_SUBJECT")),
	}
}

func (c PushConfig) allEmpty() bool {
	return c.PublicKey == "" && c.PrivateKey == "" && c.Subject == ""
}

func (c PushConfig) allSet() bool {
	return c.PublicKey != "" && c.PrivateKey != "" && c.Subject != ""
}

func (c PushConfig) Enabled() bool {
	if !c.allSet() {
		return false
	}
	return c.Validate() == nil
}

func (c PushConfig) Validate() error {
	if c.allEmpty() {
		return nil
	}
	if !c.allSet() {
		return ErrVAPIDConfigIncomplete
	}

	pubKey, err := parseVAPIDPublicKey(c.PublicKey)
	if err != nil {
		return err
	}
	privKey, err := parseVAPIDPrivateKey(c.PrivateKey)
	if err != nil {
		return err
	}
	if !bytes.Equal(privKey.PublicKey().Bytes(), pubKey.Bytes()) {
		return ErrVAPIDKeyPairMismatch
	}
	return validateVAPIDSubject(c.Subject)
}

func decodeBase64URL(raw string) ([]byte, error) {
	if decoded, err := base64.RawURLEncoding.DecodeString(raw); err == nil {
		return decoded, nil
	}
	return base64.URLEncoding.DecodeString(raw)
}

func parseVAPIDPublicKey(raw string) (*ecdh.PublicKey, error) {
	decoded, err := decodeBase64URL(raw)
	if err != nil {
		return nil, ErrVAPIDPublicKeyInvalid
	}
	key, err := ecdh.P256().NewPublicKey(decoded)
	if err != nil {
		return nil, ErrVAPIDPublicKeyInvalid
	}
	return key, nil
}

func parseVAPIDPrivateKey(raw string) (*ecdh.PrivateKey, error) {
	decoded, err := decodeBase64URL(raw)
	if err != nil {
		return nil, ErrVAPIDPrivateKeyInvalid
	}
	key, err := ecdh.P256().NewPrivateKey(decoded)
	if err != nil {
		return nil, ErrVAPIDPrivateKeyInvalid
	}
	return key, nil
}

func validateVAPIDSubject(subject string) error {
	if strings.HasPrefix(subject, "mailto:") {
		addr := strings.TrimPrefix(subject, "mailto:")
		parsed, err := mail.ParseAddress(addr)
		if err != nil || parsed.Address != addr {
			return ErrVAPIDSubjectInvalid
		}
		return nil
	}

	u, err := url.Parse(subject)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return ErrVAPIDSubjectInvalid
	}
	return nil
}
