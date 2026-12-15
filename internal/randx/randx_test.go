package randx

import (
	"strings"
	"testing"
)

func TestString(t *testing.T) {
	seen := make(map[string]struct{}, 1000)
	for range 1000 {
		s, err := String(7)
		if err != nil {
			t.Fatal(err)
		}
		if len(s) != 7 {
			t.Fatalf("len(%q) = %d, want 7", s, len(s))
		}
		for _, r := range s {
			if !strings.ContainsRune(Base62, r) {
				t.Fatalf("%q contains %q outside the alphabet", s, r)
			}
		}
		seen[s] = struct{}{}
	}
	if len(seen) < 990 {
		t.Errorf("only %d unique values out of 1000", len(seen))
	}
}

func TestStringInvalidLength(t *testing.T) {
	if _, err := String(0); err == nil {
		t.Fatal("expected error for zero length")
	}
}
