// Package visitors counts unique visitors without keeping anything that
// identifies them.
//
// A visitor ID is an HMAC of the link code, the client's address and its
// user agent, keyed with a random salt that belongs to one UTC day. Salts
// are deleted after two days, after which that day's IDs can no longer be
// matched to an address. The same person gets unrelated IDs on different
// days and on different links, so IDs cannot be joined into a history.
//
// IPv6 addresses are reduced to their /64 network first. Devices commonly
// rotate the rest of the address, which would otherwise make one visitor
// look like many.
package visitors

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/netip"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

// SaltSource hands out the salt for a UTC day, creating it on first use.
// Every replica must get the same salt for the same day.
type SaltSource interface {
	Salt(ctx context.Context, day time.Time) ([]byte, error)
}

const (
	saltSize = 32
	// saltTimeout bounds fetching a salt, which happens once per day per
	// process but holds up every redirect that is waiting for it.
	saltTimeout = time.Second
)

// Hasher turns requests into visitor IDs.
type Hasher struct {
	salts SaltSource
	group singleflight.Group

	mu   sync.RWMutex
	day  time.Time
	salt []byte
}

func NewHasher(salts SaltSource) *Hasher {
	return &Hasher{salts: salts}
}

// ID returns the visitor ID for a request to code made at at.
func (h *Hasher) ID(ctx context.Context, code string, addr netip.Addr, userAgent string, at time.Time) (string, error) {
	salt, err := h.saltFor(ctx, startOfDay(at))
	if err != nil {
		return "", err
	}

	mac := hmac.New(sha256.New, salt)
	mac.Write([]byte(code))
	mac.Write([]byte{0})
	mac.Write(addrBytes(addr))
	mac.Write([]byte{0})
	mac.Write([]byte(userAgent))
	// 64 bits keep collisions far below the counting error of a HyperLogLog.
	return hex.EncodeToString(mac.Sum(nil)[:8]), nil
}

func (h *Hasher) saltFor(ctx context.Context, day time.Time) ([]byte, error) {
	h.mu.RLock()
	if h.day.Equal(day) {
		salt := h.salt
		h.mu.RUnlock()
		return salt, nil
	}
	h.mu.RUnlock()

	// Requests that arrive together at the start of a day share one fetch.
	// It is detached from any single request so that one client going away
	// does not fail the others.
	ch := h.group.DoChan(day.Format(time.DateOnly), func() (any, error) {
		fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), saltTimeout)
		defer cancel()
		salt, err := h.salts.Salt(fetchCtx, day)
		if err != nil {
			return nil, err
		}
		if len(salt) < 16 {
			return nil, fmt.Errorf("salt for %s is too short", day.Format(time.DateOnly))
		}
		h.mu.Lock()
		// A request from just before midnight must not replace a newer day.
		if day.After(h.day) {
			h.day, h.salt = day, salt
		}
		h.mu.Unlock()
		return salt, nil
	})

	select {
	case res := <-ch:
		if res.Err != nil {
			return nil, fmt.Errorf("visitor salt: %w", res.Err)
		}
		return res.Val.([]byte), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func addrBytes(addr netip.Addr) []byte {
	addr = addr.Unmap()
	if addr.Is6() {
		if p, err := addr.Prefix(64); err == nil {
			addr = p.Addr()
		}
	}
	return addr.AsSlice()
}

func startOfDay(t time.Time) time.Time {
	y, m, d := t.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func newSalt() ([]byte, error) {
	salt := make([]byte, saltSize)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	return salt, nil
}
