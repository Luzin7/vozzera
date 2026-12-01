package config

import (
	"errors"
	"os"
	"strconv"
	"time"
)

var (
	ErrR2Incomplete          = errors.New("credenciais R2 incompletas")
	ErrUploadViewTTLInvalid  = errors.New("UPLOAD_VIEW_TTL deve estar entre 1s e 24h")
	ErrUploadMaxBytesInvalid = errors.New("UPLOAD_MAX_BYTES deve ser positivo e não exceder 8 MiB")
	ErrUploadQuotaInvalid    = errors.New("UPLOAD_QUOTA_BYTES deve ser maior que UPLOAD_MAX_BYTES")
	ErrUploadNumberInvalid   = errors.New("valor numérico de upload inválido")
)

type UploadConfig struct {
	AccountID       string
	AccessKeyID     string
	SecretAccessKey string
	Bucket          string
	MaxBytes        int64
	ViewTTL         time.Duration
	QuotaBytes      int64
	parseError      error
}

func loadUploadConfig() UploadConfig {
	cfg := UploadConfig{AccountID: os.Getenv("R2_ACCOUNT_ID"), AccessKeyID: os.Getenv("R2_ACCESS_KEY_ID"), SecretAccessKey: os.Getenv("R2_SECRET_ACCESS_KEY"), Bucket: os.Getenv("R2_BUCKET"), MaxBytes: 8 << 20, ViewTTL: 24 * time.Hour, QuotaBytes: 1 << 30}
	if raw := os.Getenv("UPLOAD_MAX_BYTES"); raw != "" {
		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			cfg.parseError = ErrUploadNumberInvalid
			return cfg
		}
		cfg.MaxBytes = value
	}
	if raw := os.Getenv("UPLOAD_QUOTA_BYTES"); raw != "" {
		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			cfg.parseError = ErrUploadNumberInvalid
			return cfg
		}
		cfg.QuotaBytes = value
	}
	if raw := os.Getenv("UPLOAD_VIEW_TTL"); raw != "" {
		value, err := time.ParseDuration(raw)
		if err != nil {
			cfg.parseError = ErrUploadViewTTLInvalid
			return cfg
		}
		cfg.ViewTTL = value
	}
	return cfg
}

func (c UploadConfig) Validate() error {
	if c.Bucket == "" {
		return nil
	}
	if c.AccountID == "" || c.AccessKeyID == "" || c.SecretAccessKey == "" {
		return ErrR2Incomplete
	}
	if c.parseError != nil {
		return c.parseError
	}
	if c.ViewTTL < time.Second || c.ViewTTL > 24*time.Hour {
		return ErrUploadViewTTLInvalid
	}
	if c.MaxBytes <= 0 || c.MaxBytes > 8<<20 {
		return ErrUploadMaxBytesInvalid
	}
	if c.QuotaBytes <= c.MaxBytes {
		return ErrUploadQuotaInvalid
	}
	return nil
}
