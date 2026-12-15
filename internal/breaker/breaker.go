// Package breaker implements a circuit breaker.
//
// After Threshold consecutive failures the breaker opens and rejects calls
// immediately for Cooldown, instead of letting every request wait for a
// dependency that is down. It then lets a single trial call through: success
// closes the breaker, failure opens it again.
package breaker

import (
	"errors"
	"sync"
	"time"
)

var ErrOpen = errors.New("circuit breaker is open")

type State int

const (
	Closed State = iota
	HalfOpen
	Open
)

func (s State) String() string {
	switch s {
	case Closed:
		return "closed"
	case HalfOpen:
		return "half-open"
	case Open:
		return "open"
	default:
		return "unknown"
	}
}

type Config struct {
	Threshold int
	Cooldown  time.Duration
	// OnStateChange, if set, is called after every transition. It runs with
	// the breaker locked, so it must not call back into the breaker.
	OnStateChange func(from, to State)
}

type Breaker struct {
	cfg Config
	now func() time.Time

	mu       sync.Mutex
	state    State
	failures int
	openedAt time.Time
	trial    bool
	rejected int64
}

func New(cfg Config) *Breaker {
	if cfg.Threshold <= 0 {
		cfg.Threshold = 5
	}
	if cfg.Cooldown <= 0 {
		cfg.Cooldown = 10 * time.Second
	}
	return &Breaker{cfg: cfg, now: time.Now}
}

// Allow asks permission for one call. On success the caller must report the
// outcome through done exactly once.
func (b *Breaker) Allow() (done func(success bool), err error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	switch b.state {
	case Open:
		if b.now().Sub(b.openedAt) < b.cfg.Cooldown {
			b.rejected++
			return nil, ErrOpen
		}
		b.setState(HalfOpen)
		fallthrough
	case HalfOpen:
		if b.trial {
			b.rejected++
			return nil, ErrOpen
		}
		b.trial = true
	}

	var once sync.Once
	return func(success bool) {
		once.Do(func() { b.record(success) })
	}, nil
}

func (b *Breaker) record(success bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.state == HalfOpen {
		b.trial = false
		if success {
			b.failures = 0
			b.setState(Closed)
		} else {
			b.trip()
		}
		return
	}

	if success {
		b.failures = 0
		return
	}
	b.failures++
	if b.state == Closed && b.failures >= b.cfg.Threshold {
		b.trip()
	}
}

func (b *Breaker) trip() {
	b.openedAt = b.now()
	b.setState(Open)
}

func (b *Breaker) setState(to State) {
	from := b.state
	if from == to {
		return
	}
	b.state = to
	if b.cfg.OnStateChange != nil {
		b.cfg.OnStateChange(from, to)
	}
}

// Rejected returns how many calls were refused without being attempted.
func (b *Breaker) Rejected() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.rejected
}

func (b *Breaker) State() State {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.state
}
