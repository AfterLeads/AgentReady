package core

import (
	"crypto/rand"
	"encoding/hex"
	"sync"
	"time"
)

// Clock is the only source of time for the engine; tests inject a fixed clock.
type Clock interface {
	Now() time.Time
}

// Random is the only source of randomness for the engine; tests inject a deterministic source.
type Random interface {
	Read(p []byte) (int, error)
}

// SystemClock reads the real clock in UTC.
type SystemClock struct{}

// Now implements Clock.
func (SystemClock) Now() time.Time { return time.Now().UTC() }

// SystemRandom reads the operating system's secure random source.
type SystemRandom struct{}

// Read implements Random.
func (SystemRandom) Read(p []byte) (int, error) { return rand.Read(p) }

// FixedClock is a clock for tests that advances only when told.
type FixedClock struct {
	mu sync.Mutex
	T  time.Time
}

// Now implements Clock.
func (c *FixedClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.T
}

// Advance moves the clock forward.
func (c *FixedClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.T = c.T.Add(d)
	c.mu.Unlock()
}

// RandomHex returns n random bytes as lowercase hexadecimal.
func RandomHex(r Random, n int) (string, error) {
	b := make([]byte, n)
	if _, err := r.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// TimeFormat is the timestamp format of every record: UTC with milliseconds.
const TimeFormat = "2006-01-02T15:04:05.000Z"

// FormatTime formats t in the record format.
func FormatTime(t time.Time) string { return t.UTC().Format(TimeFormat) }

// ParseTime parses a record timestamp (also accepting RFC 3339).
func ParseTime(s string) (time.Time, error) {
	if t, err := time.Parse(TimeFormat, s); err == nil {
		return t, nil
	}
	return time.Parse(time.RFC3339Nano, s)
}

// RandomCode returns n characters drawn uniformly from alphabet (rejection sampling, no modulo bias).
func RandomCode(r Random, alphabet string, n int) (string, error) {
	limit := 256 - 256%len(alphabet)
	out := make([]byte, 0, n)
	buf := make([]byte, 1)
	for len(out) < n {
		if _, err := r.Read(buf); err != nil {
			return "", err
		}
		if int(buf[0]) < limit {
			out = append(out, alphabet[int(buf[0])%len(alphabet)])
		}
	}
	return string(out), nil
}
