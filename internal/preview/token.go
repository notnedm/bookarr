// Package preview lets the browser read a library EPUB or PDF in place: it
// signs the short-lived tokens of resource URLs and reads EPUB structure.
package preview

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"time"
)

// ErrToken means a preview token is malformed, forged or expired.
var ErrToken = errors.New("preview: invalid or expired token")

const (
	payloadLen = 3 * 8 // file id, user id, expiry
	tokenLen   = payloadLen + sha256.Size
)

// Signer issues and checks preview tokens. Its key lives only in memory, so
// tokens do not survive a restart.
type Signer struct {
	key [32]byte
	now func() time.Time
}

// NewSigner returns a signer with a random key.
func NewSigner() *Signer {
	s := &Signer{now: time.Now}
	rand.Read(s.key[:]) // never fails
	return s
}

func (s *Signer) mac(payload []byte) []byte {
	h := hmac.New(sha256.New, s.key[:])
	h.Write(payload)
	return h.Sum(payload)
}

// Sign returns a URL-safe token granting userID the file for ttl.
func (s *Signer) Sign(fileID, userID int64, ttl time.Duration) string {
	b := make([]byte, 0, tokenLen)
	b = binary.BigEndian.AppendUint64(b, uint64(fileID))
	b = binary.BigEndian.AppendUint64(b, uint64(userID))
	b = binary.BigEndian.AppendUint64(b, uint64(s.now().Add(ttl).Unix()))
	return base64.RawURLEncoding.EncodeToString(s.mac(b))
}

// Verify returns what a token made by Sign grants.
func (s *Signer) Verify(token string) (fileID, userID int64, err error) {
	// Strict: no second spelling of a token decodes to the same bytes.
	b, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(b) != tokenLen || !hmac.Equal(b, s.mac(b[:payloadLen:payloadLen])) {
		return 0, 0, ErrToken
	}
	if s.now().Unix() >= int64(binary.BigEndian.Uint64(b[16:])) {
		return 0, 0, ErrToken
	}
	return int64(binary.BigEndian.Uint64(b)), int64(binary.BigEndian.Uint64(b[8:])), nil
}
