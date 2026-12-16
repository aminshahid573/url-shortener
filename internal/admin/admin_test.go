package admin_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aminshahid573/url-shortener/internal/admin"
	"github.com/aminshahid573/url-shortener/internal/storage/memory"
)

func TestPasswordHashing(t *testing.T) {
	hash, err := admin.HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(hash, "pbkdf2-sha256$") || strings.Contains(hash, "correct horse") {
		t.Fatalf("unexpected hash format: %s", hash)
	}
	if ok, err := admin.CheckPassword(hash, "correct horse battery"); err != nil || !ok {
		t.Fatalf("correct password rejected: %v", err)
	}
	if ok, _ := admin.CheckPassword(hash, "correct horse batterY"); ok {
		t.Fatal("wrong password accepted")
	}
	other, _ := admin.HashPassword("correct horse battery")
	if other == hash {
		t.Fatal("hashes of the same password must differ (random salt)")
	}
	for _, bad := range []string{"", "md5$1$x$y", "pbkdf2-sha256$x$aa$bb", "pbkdf2-sha256$10$!!$bb"} {
		if _, err := admin.CheckPassword(bad, "x"); err == nil {
			t.Errorf("CheckPassword(%q) should fail", bad)
		}
	}
	if _, err := admin.HashPassword("short"); err == nil {
		t.Fatal("short password accepted")
	}
}

func newService(t *testing.T) *admin.Service {
	t.Helper()
	svc, err := admin.NewService(memory.NewAdminStore())
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

func TestLoginAndSessions(t *testing.T) {
	svc := newService(t)
	ctx := context.Background()

	if _, err := svc.CreateUser(ctx, "Shahid", "a very long password"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateUser(ctx, "shahid", "another long password"); !errors.Is(err, admin.ErrUserExists) {
		t.Fatalf("duplicate user: err = %v", err)
	}
	for _, name := range []string{"ab", "has space", "UPPER!", strings.Repeat("a", 40)} {
		if _, err := svc.CreateUser(ctx, name, "a very long password"); err == nil {
			t.Errorf("username %q accepted", name)
		}
	}

	for _, tc := range []struct{ user, pass string }{
		{"shahid", "wrong password here"},
		{"nobody", "a very long password"},
	} {
		if _, _, err := svc.Login(ctx, tc.user, tc.pass); !errors.Is(err, admin.ErrInvalidCredentials) {
			t.Errorf("Login(%s) err = %v, want ErrInvalidCredentials", tc.user, err)
		}
	}

	token, sess, err := svc.Login(ctx, "SHAHID", "a very long password")
	if err != nil {
		t.Fatal(err)
	}
	if sess.Username != "shahid" || sess.CSRFToken == "" || sess.IDHash == token {
		t.Fatalf("session = %+v", sess)
	}

	got, err := svc.Authenticate(ctx, token)
	if err != nil || got.UserID != sess.UserID {
		t.Fatalf("Authenticate = %+v, %v", got, err)
	}
	if _, err := svc.Authenticate(ctx, token+"x"); err == nil {
		t.Fatal("tampered token accepted")
	}

	// Changing the password signs out every session.
	if err := svc.SetPassword(ctx, "shahid", "a brand new long password"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Authenticate(ctx, token); err == nil {
		t.Fatal("session survived a password change")
	}

	token, _, err = svc.Login(ctx, "shahid", "a brand new long password")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Logout(ctx, token); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Authenticate(ctx, token); err == nil {
		t.Fatal("session survived logout")
	}
}

func TestAuditLog(t *testing.T) {
	svc := newService(t)
	ctx := context.Background()
	for i, action := range []string{"link.disable", "key.create", "link.delete"} {
		if err := svc.Audit(ctx, "shahid", action, "target", "", "10.0.0."+string(rune('1'+i))); err != nil {
			t.Fatal(err)
		}
	}
	page, err := svc.AuditLog(ctx, 0, 2)
	if err != nil || len(page) != 2 || page[0].Action != "link.delete" {
		t.Fatalf("first page = %+v, %v", page, err)
	}
	rest, err := svc.AuditLog(ctx, page[1].ID, 10)
	if err != nil || len(rest) != 1 || rest[0].Action != "link.disable" {
		t.Fatalf("second page = %+v, %v", rest, err)
	}
}
