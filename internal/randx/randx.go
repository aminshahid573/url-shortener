// Package randx generates cryptographically random strings.
package randx

import (
	"crypto/rand"
	"fmt"
)

const Base62 = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// maxByte is the largest multiple of len(Base62) that fits in a byte.
// Bytes at or above it are dropped so every character is equally likely.
const maxByte = 256 - (256 % len(Base62))

// String returns n characters drawn uniformly from Base62 using crypto/rand.
func String(n int) (string, error) {
	if n <= 0 {
		return "", fmt.Errorf("invalid length %d", n)
	}

	out := make([]byte, 0, n)
	buf := make([]byte, n*2)
	for len(out) < n {
		if _, err := rand.Read(buf); err != nil {
			return "", fmt.Errorf("read random bytes: %w", err)
		}
		for _, b := range buf {
			if int(b) >= maxByte {
				continue
			}
			out = append(out, Base62[int(b)%len(Base62)])
			if len(out) == n {
				break
			}
		}
	}
	return string(out), nil
}
