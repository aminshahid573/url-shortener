package shortener

import "github.com/aminshahid573/url-shortener/internal/randx"

// CodeGenerator produces random short codes.
type CodeGenerator interface {
	Generate() (string, error)
}

// RandomCode generates base62 codes of a fixed length using crypto/rand.
type RandomCode struct {
	Length int
}

func (g RandomCode) Generate() (string, error) {
	return randx.String(g.Length)
}
