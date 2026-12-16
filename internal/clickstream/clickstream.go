// Package clickstream moves clicks from the redirect path to storage through
// a Redis stream.
//
// Every replica produces into the same stream and consumes from it as a
// member of one consumer group, so each click is processed by exactly one
// replica. Clicks are acknowledged only after they are stored; if a replica
// dies mid-batch, another one claims the unacknowledged entries once they
// have been idle long enough. Every click carries an event ID that stores
// deduplicate on, so the at-least-once delivery of the stream still counts
// each click once.
package clickstream

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strconv"
	"time"

	"github.com/aminshahid573/url-shortener/internal/analytics"
)

const (
	DefaultStream = "urlshort:clicks"
	DefaultGroup  = "click-writers"
)

func encode(c analytics.Click) map[string]any {
	return map[string]any{
		"i": c.ID,
		"c": c.Code,
		"t": strconv.FormatInt(c.At.UnixMicro(), 10),
		"r": c.Referrer,
		"d": c.Device,
		"v": c.Visitor,
		"s": c.Variant,
	}
}

func decode(id string, values map[string]any) (analytics.Click, error) {
	str := func(k string) string {
		s, _ := values[k].(string)
		return s
	}
	code := str("c")
	micros, err := strconv.ParseInt(str("t"), 10, 64)
	if code == "" || err != nil {
		return analytics.Click{}, fmt.Errorf("malformed stream entry %s", id)
	}

	eventID := str("i")
	if eventID == "" {
		eventID = id
	}
	return analytics.Click{
		ID:       eventID,
		Code:     code,
		At:       time.UnixMicro(micros).UTC(),
		Referrer: str("r"),
		Device:   str("d"),
		Visitor:  str("v"),
		Variant:  str("s"),
	}, nil
}

func newEventID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
