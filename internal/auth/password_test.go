package auth

import (
	"strings"
	"testing"
)

func TestPassword(t *testing.T) {
	hash, err := HashPassword("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(hash, "pbkdf2-sha256$600000$") {
		t.Fatalf("hash = %q", hash)
	}
	if !CheckPassword(hash, "correct horse") {
		t.Error("right password rejected")
	}
	if CheckPassword(hash, "correct horsf") {
		t.Error("wrong password accepted")
	}
	other, err := HashPassword("correct horse")
	if err != nil || other == hash {
		t.Errorf("hashes are not salted: %q, %v", other, err)
	}
	parts := strings.Split(hash, "$")
	for _, bad := range []string{
		"", "correct horse", "$2a$10$abcdefghijklmnopqrstuv",
		strings.Replace(hash, "sha256", "sha1", 1),
		strings.Replace(hash, "$600000$", "$2000000000$", 1),
		strings.Join(parts[:3], "$") + "$",
	} {
		if CheckPassword(bad, "correct horse") {
			t.Errorf("accepted %q", bad)
		}
	}

	for pw, ok := range map[string]bool{
		"1234567": false, "12345678": true, "ääääääää": true,
		strings.Repeat("x", 256): true, strings.Repeat("x", 257): false,
	} {
		if err := ValidatePassword(pw); (err == nil) != ok {
			t.Errorf("ValidatePassword(%d bytes) = %v", len(pw), err)
		}
	}
}
