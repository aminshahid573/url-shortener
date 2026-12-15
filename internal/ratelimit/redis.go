package ratelimit

import (
	"context"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// gcraScript implements the generic cell rate algorithm. Only the theoretical
// arrival time (TAT) is stored per key, in microseconds. The clock comes from
// Redis itself so that every replica agrees on the time.
//
// ARGV: interval_us, burst, cost.
// Returns {allowed, remaining, retry_after_us, reset_after_us}.
var gcraScript = redis.NewScript(`
local key      = KEYS[1]
local interval = tonumber(ARGV[1])
local burst    = tonumber(ARGV[2])
local cost     = tonumber(ARGV[3])

local t   = redis.call('TIME')
local now = tonumber(t[1]) * 1000000 + tonumber(t[2])

local tat = tonumber(redis.call('GET', key))
if not tat or tat < now then
  tat = now
end

local new_tat  = tat + interval * cost
local allow_at = new_tat - burst * interval

if now < allow_at then
  return {0, 0, allow_at - now, tat - now}
end

redis.call('SET', key, new_tat, 'PX', math.ceil((new_tat - now) / 1000))
return {1, math.floor((now - allow_at) / interval), 0, new_tat - now}
`)

// Redis is a limiter shared by every instance that uses the same Redis.
// Like Memory it allows bursts of limit requests and refills evenly over window.
type Redis struct {
	rdb      redis.Scripter
	limit    int
	interval int64 // microseconds per request
	prefix   string
}

func NewRedis(rdb redis.Scripter, limit int, window time.Duration, prefix string) (*Redis, error) {
	if limit <= 0 {
		return nil, fmt.Errorf("limit must be positive, got %d", limit)
	}
	interval := window.Microseconds() / int64(limit)
	if interval <= 0 {
		return nil, fmt.Errorf("window %s is too short for %d requests", window, limit)
	}
	if prefix == "" {
		prefix = "urlshort:rl:"
	}
	return &Redis{rdb: rdb, limit: limit, interval: interval, prefix: prefix}, nil
}

func (r *Redis) Allow(ctx context.Context, key string, cost int) (Decision, error) {
	if cost < 1 {
		return Decision{}, fmt.Errorf("cost must be positive, got %d", cost)
	}
	if cost > r.limit {
		return Decision{Limit: r.limit, RetryAfter: -1}, nil
	}
	res, err := gcraScript.Run(ctx, r.rdb, []string{r.prefix + key}, r.interval, r.limit, cost).Int64Slice()
	if err != nil {
		return Decision{}, fmt.Errorf("rate limit script: %w", err)
	}
	if len(res) != 4 {
		return Decision{}, fmt.Errorf("rate limit script returned %d values", len(res))
	}

	return Decision{
		Allowed:    res[0] == 1,
		Limit:      r.limit,
		Remaining:  int(res[1]),
		RetryAfter: time.Duration(res[2]) * time.Microsecond,
		Reset:      time.Duration(res[3]) * time.Microsecond,
	}, nil
}
