package visitors

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

// saltLifetime is how long after the start of its day a salt is kept.
// Clicks from the previous day can still be in flight just after midnight.
const saltLifetime = 48 * time.Hour

// MemorySalts keeps salts in the process. It only suits a single replica,
// and salts change when the process restarts.
type MemorySalts struct {
	mu    sync.Mutex
	salts map[time.Time][]byte
	now   func() time.Time
}

func NewMemorySalts() *MemorySalts {
	return &MemorySalts{salts: make(map[time.Time][]byte), now: time.Now}
}

func (m *MemorySalts) Salt(_ context.Context, day time.Time) ([]byte, error) {
	day = startOfDay(day)

	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.now()
	for d := range m.salts {
		if !now.Before(d.Add(saltLifetime)) {
			delete(m.salts, d)
		}
	}
	if !now.Before(day.Add(saltLifetime)) {
		return nil, fmt.Errorf("salt for %s has already been discarded", day.Format(time.DateOnly))
	}
	if salt, ok := m.salts[day]; ok {
		return salt, nil
	}
	salt, err := newSalt()
	if err != nil {
		return nil, err
	}
	m.salts[day] = salt
	return salt, nil
}

// RedisSalts shares salts between replicas. The first replica to need a
// day's salt creates it; the others read that one. Requires Redis 7 or
// Valkey, for SET with both NX and GET.
type RedisSalts struct {
	rdb    redis.UniversalClient
	prefix string
}

func NewRedisSalts(rdb redis.UniversalClient, prefix string) *RedisSalts {
	if prefix == "" {
		prefix = "urlshort:visitor-salt:"
	}
	return &RedisSalts{rdb: rdb, prefix: prefix}
}

func (s *RedisSalts) Salt(ctx context.Context, day time.Time) ([]byte, error) {
	day = startOfDay(day)
	expires := day.Add(saltLifetime)
	if !time.Now().Before(expires) {
		return nil, fmt.Errorf("salt for %s has already been discarded", day.Format(time.DateOnly))
	}

	salt, err := newSalt()
	if err != nil {
		return nil, err
	}
	existing, err := s.rdb.SetArgs(ctx, s.prefix+day.Format("20060102"), salt, redis.SetArgs{
		Mode:     "NX",
		Get:      true,
		ExpireAt: expires,
	}).Bytes()
	switch {
	case errors.Is(err, redis.Nil):
		return salt, nil
	case err != nil:
		return nil, err
	}
	return existing, nil
}
