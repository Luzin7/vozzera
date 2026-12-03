package r2

import (
	"context"
	"net/url"
	"testing"
	"time"
)

func TestPresignGet(t *testing.T) {
	client := NewClient(Config{AccountID: "testaccount", AccessKeyID: "testaccess", SecretAccessKey: "testsecret", Bucket: "images"})
	signed, err := client.PresignGet(context.Background(), "u/user/image.png", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(signed.URL)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Host != "testaccount.r2.cloudflarestorage.com" {
		t.Errorf("host: %s", parsed.Host)
	}
	if parsed.Path != "/images/u/user/image.png" {
		t.Errorf("path: %s", parsed.Path)
	}
	if parsed.Query().Get("X-Amz-Expires") != "3600" || parsed.Query().Get("X-Amz-Signature") == "" {
		t.Error("missing signed expiration or signature")
	}
}
