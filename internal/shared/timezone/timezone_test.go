package timezone

import (
	"errors"
	"strings"
	"testing"
	_ "time/tzdata"
)

func TestValidate_AceitaFusosIANAVálidos(t *testing.T) {
	cases := []string{"UTC", "America/Sao_Paulo", "Europe/Lisbon", "Asia/Tokyo", " America/New_York "}
	for _, raw := range cases {
		got, err := Validate(raw)
		if err != nil {
			t.Fatalf("Validate(%q) erro inesperado: %v", raw, err)
		}
		want := strings.TrimSpace(raw)
		if got != want {
			t.Errorf("Validate(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestValidate_RejeitaEntradasInválidas(t *testing.T) {
	cases := []string{"", "   ", "Local", "local", "Mars/Olympus_Mons", strings.Repeat("a", MaxTimezoneLen+1)}
	for _, raw := range cases {
		if _, err := Validate(raw); !errors.Is(err, ErrInvalidTimezone) {
			t.Errorf("Validate(%q) err = %v, want ErrInvalidTimezone", raw, err)
		}
	}
}
