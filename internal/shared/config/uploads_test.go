package config

import (
	"errors"
	"testing"
	"time"
)

func TestValidateUploads(t *testing.T) {
	valid := UploadConfig{AccountID: "account", AccessKeyID: "access", SecretAccessKey: "secret", Bucket: "uploads", MaxBytes: 8 << 20, ViewTTL: 24 * time.Hour, QuotaBytes: 1 << 30}
	tests := []struct {
		name   string
		config UploadConfig
		want   error
	}{
		{"disabled", UploadConfig{}, nil},
		{"valid", valid, nil},
		{"missing credentials", UploadConfig{Bucket: "uploads"}, ErrR2Incomplete},
		{"zero ttl", UploadConfig{AccountID: "account", AccessKeyID: "access", SecretAccessKey: "secret", Bucket: "uploads", MaxBytes: 8 << 20, QuotaBytes: 1 << 30}, ErrUploadViewTTLInvalid},
		{"ttl exceeds 24h", UploadConfig{AccountID: "account", AccessKeyID: "access", SecretAccessKey: "secret", Bucket: "uploads", MaxBytes: 8 << 20, ViewTTL: 25 * time.Hour, QuotaBytes: 1 << 30}, ErrUploadViewTTLInvalid},
		{"quota too small", UploadConfig{AccountID: "account", AccessKeyID: "access", SecretAccessKey: "secret", Bucket: "uploads", MaxBytes: 8 << 20, ViewTTL: time.Hour, QuotaBytes: 8 << 20}, ErrUploadQuotaInvalid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.config.Validate(); !errors.Is(err, tt.want) {
				t.Errorf("got %v, want %v", err, tt.want)
			}
		})
	}
}
