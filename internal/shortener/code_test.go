package shortener

import "testing"

func TestRandomCode(t *testing.T) {
	code, err := RandomCode{Length: 7}.Generate()
	if err != nil {
		t.Fatal(err)
	}
	if len(code) != 7 || !ValidCode(code) {
		t.Fatalf("code %q is not a valid 7 character code", code)
	}
}

func TestRandomCodeInvalidLength(t *testing.T) {
	if _, err := (RandomCode{}).Generate(); err == nil {
		t.Fatal("expected error for zero length")
	}
}
