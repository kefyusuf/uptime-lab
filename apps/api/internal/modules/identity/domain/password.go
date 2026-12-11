package domain

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
)

// Password hashing uses PBKDF2-HMAC-SHA256 from the standard library with
// OWASP-level iteration counts. The encoded form is self-describing:
// pbkdf2-sha256$<iterations>$<salt b64>$<key b64>.
const (
	passwordIterations = 600_000
	passwordSaltBytes  = 16
	passwordKeyBytes   = 32
	passwordMinLength  = 12
	passwordMaxBytes   = 128
)

var ErrInvalidPassword = errors.New("invalid password")

// PasswordPolicySatisfied reports whether a candidate password meets the
// length policy (12–128 bytes). Content rules beyond length are deliberately
// absent: passphrases are welcome.
func PasswordPolicySatisfied(password string) bool {
	return len(password) >= passwordMinLength && len(password) <= passwordMaxBytes
}

// HashPassword derives a self-describing PBKDF2 hash for storage.
func HashPassword(password string) (string, error) {
	if !PasswordPolicySatisfied(password) {
		return "", ErrInvalidPassword
	}
	salt := make([]byte, passwordSaltBytes)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, err := pbkdf2.Key(sha256.New, password, salt, passwordIterations, passwordKeyBytes)
	if err != nil {
		return "", err
	}
	return "pbkdf2-sha256$" + strconv.Itoa(passwordIterations) + "$" +
		base64.RawStdEncoding.EncodeToString(salt) + "$" +
		base64.RawStdEncoding.EncodeToString(key), nil
}

// DummyPasswordHash is a well-formed hash of a throwaway secret, verified
// for unknown/disabled users so login timing does not enumerate accounts.
const DummyPasswordHash = "pbkdf2-sha256$600000$AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

// VerifyPassword reports whether password matches the encoded hash. The
// comparison is constant-time over the derived key.
func VerifyPassword(password, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return false
	}
	iterations, err := strconv.Atoi(parts[1])
	if err != nil || iterations < 1 || iterations > 2_000_000 {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[2])
	if err != nil || len(salt) == 0 {
		return false
	}
	expected, err := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil || len(expected) == 0 {
		return false
	}
	key, err := pbkdf2.Key(sha256.New, password, salt, iterations, len(expected))
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(key, expected) == 1
}
