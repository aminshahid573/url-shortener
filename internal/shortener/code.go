package shortener

import (
	"crypto/rand"
	"fmt"
)

const alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// maxByte is the largest multiple of len(alphabet) that fits in a byte.
// Bytes at or above it are dropped so every character is equally likely.
const maxByte = 256 - (256 % len(alphabet))

// CodeGenerator produces random short codes.
type CodeGenerator interface {
	Generate() (string, error)
}

// RandomCode generates base62 codes of a fixed length using crypto/rand.
type RandomCode struct {
	Length int
}

func (g RandomCode) Generate() (string, error) {
	if g.Length <= 0 {
		return "", fmt.Errorf("invalid code length %d", g.Length)
	}

	out := make([]byte, 0, g.Length)
	buf := make([]byte, g.Length*2)
	for len(out) < g.Length {
		if _, err := rand.Read(buf); err != nil {
			return "", fmt.Errorf("read random bytes: %w", err)
		}
		for _, b := range buf {
			if int(b) >= maxByte {
				continue
			}
			out = append(out, alphabet[int(b)%len(alphabet)])
			if len(out) == g.Length {
				break
			}
		}
	}
	return string(out), nil
}
