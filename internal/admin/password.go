package admin

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Passwords are hashed with PBKDF2-HMAC-SHA256 from the standard library, at
// the 600,000 iterations OWASP recommends. The result is stored as
// "pbkdf2-sha256$<iterations>$<salt>$<hash>", so the work factor can be raised
// later without breaking existing hashes.
const (
	hashScheme   = "pbkdf2-sha256"
	saltBytes    = 16
	keyBytes     = 32
	MinPassword  = 12
	maxPassword  = 256
	defaultIters = 600_000
)

// iterations is a variable so tests can use a cheaper setting.
var iterations = defaultIters

var errMalformedHash = errors.New("malformed password hash")

func ValidatePassword(pw string) error {
	if len(pw) < MinPassword {
		return fmt.Errorf("password must be at least %d characters", MinPassword)
	}
	if len(pw) > maxPassword {
		return fmt.Errorf("password must be at most %d characters", maxPassword)
	}
	return nil
}

func HashPassword(pw string) (string, error) {
	if err := ValidatePassword(pw); err != nil {
		return "", err
	}
	salt := make([]byte, saltBytes)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, err := pbkdf2.Key(sha256.New, pw, salt, iterations, keyBytes)
	if err != nil {
		return "", err
	}
	enc := base64.RawStdEncoding
	return strings.Join([]string{hashScheme, strconv.Itoa(iterations), enc.EncodeToString(salt), enc.EncodeToString(key)}, "$"), nil
}

// CheckPassword reports whether pw matches the stored hash.
func CheckPassword(stored, pw string) (bool, error) {
	parts := strings.Split(stored, "$")
	if len(parts) != 4 || parts[0] != hashScheme {
		return false, errMalformedHash
	}
	iters, err := strconv.Atoi(parts[1])
	if err != nil || iters < 1 {
		return false, errMalformedHash
	}
	enc := base64.RawStdEncoding
	salt, err := enc.DecodeString(parts[2])
	if err != nil {
		return false, errMalformedHash
	}
	want, err := enc.DecodeString(parts[3])
	if err != nil || len(want) == 0 {
		return false, errMalformedHash
	}

	got, err := pbkdf2.Key(sha256.New, pw, salt, iters, len(want))
	if err != nil {
		return false, err
	}
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}
