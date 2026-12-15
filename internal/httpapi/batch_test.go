package httpapi

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/aminshahid573/url-shortener/internal/ratelimit"
)

func TestBatchCreate(t *testing.T) {
	h := newTestRouter(t)
	do(t, h, http.MethodPost, "/api/v1/links", `{"url":"https://example.com","alias":"taken"}`)

	body := `{"links":[
		{"url":"https://example.com/a","alias":"first"},
		{"url":"ftp://bad"},
		{"url":"https://example.com/c","alias":"taken"},
		{"url":"https://example.com/d"}
	]}`
	rec := do(t, h, http.MethodPost, "/api/v1/links/batch", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	resp := decode[batchCreateResponse](t, rec)

	if resp.Created != 2 || resp.Failed != 2 || len(resp.Results) != 4 {
		t.Fatalf("summary = %d created, %d failed, %d results", resp.Created, resp.Failed, len(resp.Results))
	}
	wantStatus := []int{201, 422, 409, 201}
	for i, res := range resp.Results {
		if res.Index != i || res.Status != wantStatus[i] {
			t.Errorf("result %d = index %d status %d, want status %d", i, res.Index, res.Status, wantStatus[i])
		}
		if (res.Error == nil) == (res.Link == nil) {
			t.Errorf("result %d must have exactly one of link or error", i)
		}
	}
	if resp.Results[0].Link.Code != "first" {
		t.Errorf("first code = %q", resp.Results[0].Link.Code)
	}
	if rec := do(t, h, http.MethodGet, "/first", ""); rec.Code != http.StatusFound {
		t.Errorf("created link does not redirect: %d", rec.Code)
	}
}

func TestBatchValidation(t *testing.T) {
	h := newTestRouter(t)

	var items []string
	for i := range MaxBatchSize + 1 {
		items = append(items, fmt.Sprintf(`{"url":"https://example.com/%d"}`, i))
	}
	cases := map[string]string{
		"empty":    `{"links":[]}`,
		"missing":  `{}`,
		"too many": `{"links":[` + strings.Join(items, ",") + `]}`,
	}
	for name, body := range cases {
		if rec := do(t, h, http.MethodPost, "/api/v1/links/batch", body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", name, rec.Code)
		}
	}

	full := `{"links":[` + strings.Join(items[:MaxBatchSize], ",") + `]}`
	if rec := do(t, h, http.MethodPost, "/api/v1/links/batch", full); rec.Code != http.StatusOK {
		t.Fatalf("batch of %d: status %d", MaxBatchSize, rec.Code)
	}
}

func TestBatchIsChargedPerItem(t *testing.T) {
	limiter, err := ratelimit.NewMemory(5, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(limiter.Close)
	h := newTestRouter(t, func(o *Options) { o.CreateLimiter = limiter })

	batch := func(n int) string {
		items := make([]string, n)
		for i := range items {
			items[i] = `{"url":"https://example.com"}`
		}
		return `{"links":[` + strings.Join(items, ",") + `]}`
	}

	if rec := do(t, h, http.MethodPost, "/api/v1/links/batch", batch(4)); rec.Code != http.StatusOK {
		t.Fatalf("batch of 4: %d", rec.Code)
	}
	if rec := do(t, h, http.MethodPost, "/api/v1/links/batch", batch(2)); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("batch of 2 with 1 unit left: %d, want 429", rec.Code)
	}
	if rec := do(t, h, http.MethodPost, "/api/v1/links", `{"url":"https://example.com"}`); rec.Code != http.StatusCreated {
		t.Fatalf("single create with 1 unit left: %d", rec.Code)
	}

	rec := do(t, h, http.MethodPost, "/api/v1/links/batch", batch(6))
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "" {
		t.Fatalf("batch larger than the limit: %d, Retry-After %q", rec.Code, rec.Header().Get("Retry-After"))
	}
}
