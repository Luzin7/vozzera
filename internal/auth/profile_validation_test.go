package auth

import (
	"strings"
	"testing"
)

func TestValidateProfile(t *testing.T) {
	cases := []struct {
		name    string
		profile ProfileFields
		valid   bool
	}{
		{name: "empty fields", profile: ProfileFields{}, valid: true},
		{name: "allowed limits", profile: ProfileFields{DisplayName: strings.Repeat("á", 32), Bio: strings.Repeat("b", 160), StatusText: strings.Repeat("s", 60)}, valid: true},
		{name: "name too long", profile: ProfileFields{DisplayName: strings.Repeat("á", 33)}},
		{name: "bio too long", profile: ProfileFields{Bio: strings.Repeat("b", 161)}},
		{name: "status too long", profile: ProfileFields{StatusText: strings.Repeat("s", 61)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateProfile(tc.profile)
			if (err == nil) != tc.valid {
				t.Fatalf("valid=%v err=%v", tc.valid, err)
			}
		})
	}
}
