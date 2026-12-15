package platform

import "bytes"

// CapBuffer keeps the first and the last half of at most Cap bytes written to it, so that a command with a huge
// output cannot exhaust memory while its beginning and its end stay readable.
type CapBuffer struct {
	Cap   int
	head  bytes.Buffer
	tail  []byte
	Total int64
}

// Write implements io.Writer; it never fails.
func (b *CapBuffer) Write(p []byte) (int, error) {
	b.Total += int64(len(p))
	if b.Cap <= 0 {
		b.head.Write(p)
		return len(p), nil
	}
	half := b.Cap / 2
	rest := p
	if room := half - b.head.Len(); room > 0 {
		n := min(room, len(rest))
		b.head.Write(rest[:n])
		rest = rest[n:]
	}
	if len(rest) > 0 {
		b.tail = append(b.tail, rest...)
		if over := len(b.tail) - (b.Cap - half); over > 0 {
			b.tail = append(b.tail[:0:0], b.tail[over:]...)
		}
	}
	return len(p), nil
}

// Truncated reports whether bytes were dropped.
func (b *CapBuffer) Truncated() bool { return b.Total > int64(b.head.Len()+len(b.tail)) }

// Bytes returns the kept output, with a marker where bytes were dropped.
func (b *CapBuffer) Bytes() []byte {
	out := append([]byte{}, b.head.Bytes()...)
	if b.Truncated() {
		out = append(out, []byte("\n[… output truncated by agentready …]\n")...)
	}
	return append(out, b.tail...)
}
