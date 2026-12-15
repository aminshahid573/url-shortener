package idempotency

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

// Memory keeps records in process memory. It only protects retries that
// reach the same instance, so use Redis when running replicas.
type Memory struct {
	mu      sync.Mutex
	records map[string]memoryEntry
	now     func() time.Time
}

type memoryEntry struct {
	rec     Record
	expires time.Time
}

func NewMemory() *Memory {
	return &Memory{records: make(map[string]memoryEntry), now: time.Now}
}

func (m *Memory) Begin(_ context.Context, scope, fingerprint string, lockTTL time.Duration) (Record, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.now()
	if e, ok := m.records[scope]; ok && now.Before(e.expires) {
		return e.rec, false, nil
	}
	// Sweep expired entries once the map grows, so keys that are never
	// retried do not pile up.
	if len(m.records) > 10_000 {
		for k, e := range m.records {
			if !now.Before(e.expires) {
				delete(m.records, k)
			}
		}
	}
	m.records[scope] = memoryEntry{
		rec:     Record{State: StateInProgress, Fingerprint: fingerprint},
		expires: now.Add(lockTTL),
	}
	return Record{}, true, nil
}

func (m *Memory) Complete(_ context.Context, scope string, rec Record, ttl time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.records[scope]; !ok {
		return ErrNotStarted
	}
	rec.State = StateDone
	m.records[scope] = memoryEntry{rec: rec, expires: m.now().Add(ttl)}
	return nil
}

func (m *Memory) Release(_ context.Context, scope string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.records, scope)
	return nil
}

// Redis shares records between replicas.
type Redis struct {
	rdb    redis.UniversalClient
	prefix string
}

func NewRedis(rdb redis.UniversalClient, prefix string) *Redis {
	if prefix == "" {
		prefix = "urlshort:idem:"
	}
	return &Redis{rdb: rdb, prefix: prefix}
}

func (r *Redis) Begin(ctx context.Context, scope, fingerprint string, lockTTL time.Duration) (Record, bool, error) {
	key := r.prefix + scope
	claim, err := json.Marshal(Record{State: StateInProgress, Fingerprint: fingerprint})
	if err != nil {
		return Record{}, false, err
	}

	// SET NX makes the claim atomic across replicas.
	ok, err := r.rdb.SetNX(ctx, key, claim, lockTTL).Result()
	if err != nil {
		return Record{}, false, fmt.Errorf("claim idempotency key: %w", err)
	}
	if ok {
		return Record{}, true, nil
	}

	raw, err := r.rdb.Get(ctx, key).Bytes()
	if errors.Is(err, redis.Nil) {
		// The claim expired between SETNX and GET; try once more.
		ok, err = r.rdb.SetNX(ctx, key, claim, lockTTL).Result()
		if err != nil {
			return Record{}, false, fmt.Errorf("claim idempotency key: %w", err)
		}
		if ok {
			return Record{}, true, nil
		}
		raw, err = r.rdb.Get(ctx, key).Bytes()
	}
	if err != nil {
		return Record{}, false, fmt.Errorf("read idempotency record: %w", err)
	}

	var rec Record
	if err := json.Unmarshal(raw, &rec); err != nil {
		return Record{}, false, fmt.Errorf("decode idempotency record: %w", err)
	}
	return rec, false, nil
}

func (r *Redis) Complete(ctx context.Context, scope string, rec Record, ttl time.Duration) error {
	rec.State = StateDone
	raw, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	// XX: only overwrite an existing claim, never create a record from nothing.
	ok, err := r.rdb.SetXX(ctx, r.prefix+scope, raw, ttl).Result()
	if err != nil {
		return fmt.Errorf("store idempotency record: %w", err)
	}
	if !ok {
		return ErrNotStarted
	}
	return nil
}

func (r *Redis) Release(ctx context.Context, scope string) error {
	if err := r.rdb.Del(ctx, r.prefix+scope).Err(); err != nil {
		return fmt.Errorf("release idempotency key: %w", err)
	}
	return nil
}
