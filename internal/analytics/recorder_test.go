package analytics

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"
)

type captureStore struct {
	mu      sync.Mutex
	batches [][]Click
	block   chan struct{}
}

func (s *captureStore) SaveClicks(_ context.Context, clicks []Click) error {
	if s.block != nil {
		<-s.block
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.batches = append(s.batches, append([]Click(nil), clicks...))
	return nil
}

func (s *captureStore) Stats(context.Context, string, time.Time) (Stats, error) {
	return Stats{}, nil
}

func (s *captureStore) total() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, b := range s.batches {
		n += len(b)
	}
	return n
}

func (s *captureStore) batchCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.batches)
}

var discard = slog.New(slog.NewTextHandler(io.Discard, nil))

func closeRecorder(t *testing.T, r *Recorder) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := r.Close(ctx); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestRecorderFlushesFullBatches(t *testing.T) {
	store := &captureStore{}
	r := NewRecorder(store, RecorderConfig{BatchSize: 10, FlushInterval: time.Hour}, discard)

	for range 25 {
		r.Record(Click{Code: "abc"})
	}

	deadline := time.Now().Add(time.Second)
	for store.batchCount() < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := store.batchCount(); got != 2 {
		t.Fatalf("batches before close = %d, want 2", got)
	}

	closeRecorder(t, r)
	if got := store.total(); got != 25 {
		t.Fatalf("total saved = %d, want 25", got)
	}
}

func TestRecorderFlushesOnInterval(t *testing.T) {
	store := &captureStore{}
	r := NewRecorder(store, RecorderConfig{BatchSize: 1000, FlushInterval: 20 * time.Millisecond}, discard)
	defer closeRecorder(t, r)

	r.Record(Click{Code: "abc"})

	deadline := time.Now().Add(time.Second)
	for store.total() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if store.total() != 1 {
		t.Fatal("click was not flushed on the interval")
	}
}

func TestRecorderDropsWhenFull(t *testing.T) {
	store := &captureStore{block: make(chan struct{})}
	r := NewRecorder(store, RecorderConfig{BufferSize: 2, BatchSize: 1, FlushInterval: time.Hour}, discard)

	// The first click is taken by the worker, which then blocks in SaveClicks.
	r.Record(Click{Code: "a"})
	deadline := time.Now().Add(time.Second)
	for len(r.ch) != 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}

	for range 5 {
		r.Record(Click{Code: "b"})
	}
	if got := r.Dropped(); got != 3 {
		t.Fatalf("dropped = %d, want 3", got)
	}

	close(store.block)
	closeRecorder(t, r)
	if got := store.total(); got != 3 {
		t.Fatalf("saved = %d, want 3", got)
	}
}

func TestRecordAfterCloseIsSafe(t *testing.T) {
	r := NewRecorder(&captureStore{}, RecorderConfig{}, discard)
	closeRecorder(t, r)
	closeRecorder(t, r)

	r.Record(Click{Code: "late"})
	if r.Dropped() != 1 {
		t.Fatalf("dropped = %d, want 1", r.Dropped())
	}
}

func TestCloseRespectsContext(t *testing.T) {
	store := &captureStore{block: make(chan struct{})}
	defer close(store.block)
	r := NewRecorder(store, RecorderConfig{BatchSize: 1}, discard)
	r.Record(Click{Code: "a"})

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := r.Close(ctx); err == nil {
		t.Fatal("expected context error while store is blocked")
	}
}

func BenchmarkRecord(b *testing.B) {
	r := NewRecorder(&captureStore{}, RecorderConfig{BufferSize: 1 << 16, BatchSize: 1000}, discard)
	b.Cleanup(func() { _ = r.Close(context.Background()) })
	c := Click{Code: "abc", At: time.Now(), Referrer: "example.com"}

	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			r.Record(c)
		}
	})
}

func TestRecorderCountsBotsWithoutStoring(t *testing.T) {
	store := &captureStore{}
	r := NewRecorder(store, RecorderConfig{}, discard)
	r.Record(Click{Code: "a", Bot: true})
	r.Record(Click{Code: "a", Bot: true})
	r.Record(Click{Code: "a"})
	closeRecorder(t, r)

	if r.Bots() != 2 || store.total() != 1 {
		t.Fatalf("bots=%d stored=%d, want 2 and 1", r.Bots(), store.total())
	}
}
