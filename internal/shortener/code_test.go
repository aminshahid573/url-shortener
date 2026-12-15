package shortener

import (
	"strings"
	"testing"
)

func TestRandomCode(t *testing.T) {
	g := RandomCode{Length: 7}
	seen := make(map[string]struct{}, 1000)

	for range 1000 {
		code, err := g.Generate()
		if err != nil {
			t.Fatalf("Generate: %v", err)
		}
		if len(code) != 7 {
			t.Fatalf("len(%q) = %d, want 7", code, len(code))
		}
		for _, r := range code {
			if !strings.ContainsRune(alphabet, r) {
				t.Fatalf("code %q contains %q outside the alphabet", code, r)
			}
		}
		seen[code] = struct{}{}
	}

	if len(seen) < 990 {
		t.Errorf("only %d unique codes out of 1000", len(seen))
	}
}

func TestRandomCodeInvalidLength(t *testing.T) {
	if _, err := (RandomCode{}).Generate(); err == nil {
		t.Fatal("expected error for zero length")
	}
}
