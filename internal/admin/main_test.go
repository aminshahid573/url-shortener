package admin_test

import (
	"os"
	"testing"

	"github.com/aminshahid573/url-shortener/internal/admin"
)

func TestMain(m *testing.M) {
	admin.SetIterationsForTesting(1_000)
	os.Exit(m.Run())
}
