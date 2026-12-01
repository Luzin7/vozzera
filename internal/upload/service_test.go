package upload

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"testing"

	"github.com/google/uuid"
)

type fakeUploader struct {
	bytes      int64
	created    int
	puts       int
	failCreate bool
	deleted    int
}

func (f *fakeUploader) WithinOwner(_ context.Context, _ uuid.UUID, fn func(UploadRepository) error) error {
	return fn(f)
}
func (f *fakeUploader) OwnerBytes(context.Context, uuid.UUID) (int64, error) { return f.bytes, nil }
func (f *fakeUploader) Create(_ context.Context, _ CreateAttachmentParams) error {
	f.created++
	if f.failCreate {
		return errors.New("db")
	}
	return nil
}
func (f *fakeUploader) Put(_ context.Context, _ string, _ string, _ []byte) error {
	f.puts++
	return nil
}
func (f *fakeUploader) Delete(_ context.Context, _ string) error { f.deleted++; return nil }

func pngData(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
func TestUploadQuota(t *testing.T) {
	f := &fakeUploader{bytes: 95}
	s := NewUploadService(f, f, 100)
	_, err := s.Execute(context.Background(), UploadInput{OwnerID: uuid.New(), ContentType: "image/png", Data: pngData(t)})
	if !errors.Is(err, ErrQuotaExceeded) || f.puts != 0 {
		t.Fatalf("err=%v puts=%d", err, f.puts)
	}
}
func TestUploadCleanupOnDatabaseFailure(t *testing.T) {
	f := &fakeUploader{failCreate: true}
	s := NewUploadService(f, f, 1000)
	_, err := s.Execute(context.Background(), UploadInput{OwnerID: uuid.New(), ContentType: "image/png", Data: pngData(t)})
	if err == nil || f.deleted != 1 {
		t.Fatalf("err=%v deleted=%d", err, f.deleted)
	}
}
