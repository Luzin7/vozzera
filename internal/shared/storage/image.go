package storage

import (
	"bytes"
	"errors"
	_ "golang.org/x/image/webp" // Register the WebP decoder.
	"image"
	_ "image/jpeg" // Register the JPEG decoder.
	_ "image/png"  // Register the PNG decoder.
)

var ErrUnsupportedImage = errors.New("formato de imagem não suportado")

func DetectImageType(data []byte) (string, error) {
	if len(data) >= 8 && bytes.Equal(data[:8], []byte{137, 80, 78, 71, 13, 10, 26, 10}) {
		return "image/png", nil
	}
	if len(data) >= 3 && bytes.Equal(data[:3], []byte{255, 216, 255}) {
		return "image/jpeg", nil
	}
	if len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		return "image/webp", nil
	}
	return "", ErrUnsupportedImage
}

var ErrImageTooLarge = errors.New("imagem excede o tamanho permitido")

func ValidateImage(data []byte, contentType string, maxBytes int64) error {
	if int64(len(data)) > maxBytes {
		return ErrImageTooLarge
	}
	detected, err := DetectImageType(data)
	if err != nil || detected != contentType {
		return ErrUnsupportedImage
	}
	dimensions, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || dimensions.Width <= 0 || dimensions.Height <= 0 {
		return ErrUnsupportedImage
	}
	if int64(dimensions.Width)*int64(dimensions.Height) > 12_000_000 {
		return ErrImageTooLarge
	}
	return nil
}
