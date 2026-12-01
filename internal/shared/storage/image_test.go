package storage

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"testing"
)

func TestDetectImageType(t *testing.T) {
	tests := []struct {
		name string
		data []byte
		want string
		err  error
	}{
		{"png", []byte{137, 80, 78, 71, 13, 10, 26, 10}, "image/png", nil},
		{"jpeg", []byte{255, 216, 255, 224}, "image/jpeg", nil},
		{"webp", []byte("RIFFxxxxWEBP"), "image/webp", nil},
		{"svg", []byte("<svg></svg>"), "", ErrUnsupportedImage},
		{"short", []byte{137, 80}, "", ErrUnsupportedImage},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := DetectImageType(tt.data)
			if got != tt.want || !errors.Is(err, tt.err) {
				t.Errorf("got %q, %v; want %q, %v", got, err, tt.want, tt.err)
			}
		})
	}
}

func TestValidateImage(t *testing.T) {
	var imageBuffer bytes.Buffer
	if err := png.Encode(&imageBuffer, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	data := imageBuffer.Bytes()
	if err := ValidateImage(data, "image/png", 1024); err != nil {
		t.Fatal(err)
	}
	if err := ValidateImage(data, "image/jpeg", 1024); !errors.Is(err, ErrUnsupportedImage) {
		t.Fatalf("wrong type: %v", err)
	}
	if err := ValidateImage(data, "image/png", 1); !errors.Is(err, ErrImageTooLarge) {
		t.Fatalf("large file: %v", err)
	}
	if err := ValidateImage([]byte{137, 80, 78, 71, 13, 10, 26, 10}, "image/png", 1024); !errors.Is(err, ErrUnsupportedImage) {
		t.Fatalf("invalid header: %v", err)
	}
}
