package memory

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/aminshahid573/url-shortener/internal/shortener"
)

func TestLinkStoreConcurrentCreate(t *testing.T) {
	store := NewLinkStore()
	ctx := context.Background()

	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		success  int
		conflict int
	)
	for range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := store.Create(ctx, shortener.Link{Code: "same", URL: "https://example.com"})
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				success++
			case errors.Is(err, shortener.ErrCodeTaken):
				conflict++
			default:
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}
	wg.Wait()

	if success != 1 || conflict != 49 {
		t.Fatalf("success=%d conflict=%d, want 1 and 49", success, conflict)
	}
}
