package auth

import (
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/Luzin7/vozzera-backend/internal/shared/httpx"
)

type ProfileFields struct {
	DisplayName string
	Bio         string
	StatusText  string
}

func ErrInvalidProfile() error {
	return httpx.Errorf(http.StatusBadRequest, "Dados de perfil inválidos")
}

const DisplayNameTakenCode = "display_name_taken"

func ErrDisplayNameTaken() error {
	return httpx.ErrorfWithCode(http.StatusUnprocessableEntity, DisplayNameTakenCode, "Esse nome pertence a outra pessoa. Escolha outro.")
}

func ValidateProfile(profile ProfileFields) error {
	if !utf8.ValidString(profile.DisplayName) || !utf8.ValidString(profile.Bio) || !utf8.ValidString(profile.StatusText) {
		return ErrInvalidProfile()
	}
	if utf8.RuneCountInString(strings.TrimSpace(profile.DisplayName)) > 32 || utf8.RuneCountInString(profile.Bio) > 160 || utf8.RuneCountInString(profile.StatusText) > 60 {
		return ErrInvalidProfile()
	}
	return nil
}
