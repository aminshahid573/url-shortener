package auth_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aminshahid573/url-shortener/internal/auth"
	"github.com/aminshahid573/url-shortener/internal/storage/memory"
)

func TestIssueAndAuthenticate(t *testing.T) {
	svc := auth.NewService(memory.NewKeyStore())
	ctx := context.Background()

	token, key, err := svc.Issue(ctx, "ci")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(token, "usk_") || len(token) != 44 {
		t.Fatalf("token %q has unexpected shape", token)
	}
	if strings.Contains(string(key.SecretHash), token) {
		t.Fatal("plaintext token must not be stored")
	}

	got, err := svc.Authenticate(ctx, token)
	if err != nil {
		t.Fatalf("Authenticate: %v", err)
	}
	if got.ID != key.ID || got.Name != "ci" {
		t.Fatalf("Authenticate = %+v", got)
	}
}

func TestAuthenticateRejects(t *testing.T) {
	svc := auth.NewService(memory.NewKeyStore())
	ctx := context.Background()

	token, key, err := svc.Issue(ctx, "app")
	if err != nil {
		t.Fatal(err)
	}

	// Same id, different secret.
	tampered := token[:len(token)-1] + "x"
	if tampered == token {
		tampered = token[:len(token)-1] + "y"
	}

	bad := []string{
		"",
		"Bearer " + token,
		token[:len(token)-1],
		"abc_" + token[4:],
		tampered,
		"usk_00000000" + strings.Repeat("a", 32),
	}
	for _, tok := range bad {
		if _, err := svc.Authenticate(ctx, tok); !errors.Is(err, auth.ErrInvalidKey) {
			t.Errorf("Authenticate(%q) err = %v, want ErrInvalidKey", tok, err)
		}
	}

	if err := svc.Revoke(ctx, key.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Authenticate(ctx, token); !errors.Is(err, auth.ErrInvalidKey) {
		t.Fatalf("revoked key err = %v, want ErrInvalidKey", err)
	}
}

func TestIssueValidatesName(t *testing.T) {
	svc := auth.NewService(memory.NewKeyStore())
	for _, name := range []string{"", "   ", strings.Repeat("n", 101)} {
		if _, _, err := svc.Issue(context.Background(), name); err == nil {
			t.Errorf("Issue(%q) should fail", name)
		}
	}
}

func TestRevokeUnknown(t *testing.T) {
	svc := auth.NewService(memory.NewKeyStore())
	if err := svc.Revoke(context.Background(), "nope"); !errors.Is(err, auth.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestContext(t *testing.T) {
	ctx := context.Background()
	if _, ok := auth.FromContext(ctx); ok {
		t.Fatal("empty context should have no key")
	}
	ctx = auth.WithKey(ctx, auth.Key{ID: "abc"})
	if k, ok := auth.FromContext(ctx); !ok || k.ID != "abc" {
		t.Fatalf("FromContext = %+v, %v", k, ok)
	}
}

func FuzzAuthenticate(f *testing.F) {
	svc := auth.NewService(memory.NewKeyStore())
	token, _, err := svc.Issue(context.Background(), "fuzz")
	if err != nil {
		f.Fatal(err)
	}
	f.Add(token[:len(token)-1] + "Z")
	f.Add("usk_" + strings.Repeat("0", 40))
	f.Add("")

	f.Fuzz(func(t *testing.T, candidate string) {
		if candidate == token {
			return
		}
		if _, err := svc.Authenticate(context.Background(), candidate); !errors.Is(err, auth.ErrInvalidKey) {
			t.Fatalf("Authenticate(%q) err = %v, want ErrInvalidKey", candidate, err)
		}
	})
}

func BenchmarkAuthenticate(b *testing.B) {
	svc := auth.NewService(memory.NewKeyStore())
	token, _, err := svc.Issue(context.Background(), "bench")
	if err != nil {
		b.Fatal(err)
	}
	ctx := context.Background()
	b.ReportAllocs()
	for b.Loop() {
		if _, err := svc.Authenticate(ctx, token); err != nil {
			b.Fatal(err)
		}
	}
}
