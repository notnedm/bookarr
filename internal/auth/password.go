package auth

import (
	"context"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/notnedm/bookarr/internal/store"
)

// Password length limits, in characters.
const (
	MinPasswordLength = 8
	MaxPasswordLength = 256
)

const (
	passwordScheme  = "pbkdf2-sha256"
	passwordIter    = 600_000
	maxPasswordIter = 10_000_000 // bounds the work a stored hash can demand
	saltLength      = 16
	keyLength       = sha256.Size
)

var b64 = base64.RawStdEncoding

// ValidatePassword reports whether pw may be used as a password. The error is
// safe to show to the user.
func ValidatePassword(pw string) error {
	if n := utf8.RuneCountInString(pw); n < MinPasswordLength || n > MaxPasswordLength {
		return errors.New("the password must be 8 to 256 characters long")
	}
	return nil
}

// HashPassword returns "pbkdf2-sha256$<iterations>$<salt>$<key>" for pw.
func HashPassword(pw string) (string, error) {
	var salt [saltLength]byte
	rand.Read(salt[:]) // never fails
	key, err := pbkdf2.Key(sha256.New, pw, salt[:], passwordIter, keyLength)
	if err != nil {
		return "", err
	}
	return passwordScheme + "$" + strconv.Itoa(passwordIter) + "$" + b64.EncodeToString(salt[:]) + "$" + b64.EncodeToString(key), nil
}

// CheckPassword reports whether pw matches a hash made by HashPassword. Any
// other format never matches.
func CheckPassword(hash, pw string) bool {
	parts := strings.Split(hash, "$")
	if len(parts) != 4 || parts[0] != passwordScheme {
		return false
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter < 1 || iter > maxPasswordIter {
		return false
	}
	salt, err := b64.DecodeString(parts[2])
	if err != nil || len(salt) == 0 {
		return false
	}
	want, err := b64.DecodeString(parts[3])
	if err != nil || len(want) != keyLength {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, pw, salt, iter, keyLength)
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1
}

// DeleteOtherSessions signs userID out everywhere except the session holding
// keepToken; an empty keepToken ends every session.
func DeleteOtherSessions(ctx context.Context, st *store.Store, userID int64, keepToken string) error {
	keep := ""
	if keepToken != "" {
		keep = hashToken(keepToken)
	}
	return st.DeleteUserSessions(ctx, userID, keep)
}
