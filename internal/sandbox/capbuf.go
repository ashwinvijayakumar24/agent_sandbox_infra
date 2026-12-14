package sandbox

import "sync"

// CapBuffer keeps the first Max bytes written to it and drops the rest while
// still reporting success, so a process flooding its output never blocks and
// never exhausts the caller's memory.
type CapBuffer struct {
	mu        sync.Mutex
	Max       int
	buf       []byte
	truncated bool
}

// NewCapBuffer returns a buffer that keeps at most max bytes.
func NewCapBuffer(max int) *CapBuffer { return &CapBuffer{Max: max} }

func (b *CapBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	room := b.Max - len(b.buf)
	if room <= 0 {
		if len(p) > 0 {
			b.truncated = true
		}
		return len(p), nil
	}
	if len(p) > room {
		b.buf = append(b.buf, p[:room]...)
		b.truncated = true
		return len(p), nil
	}
	b.buf = append(b.buf, p...)
	return len(p), nil
}

// Bytes returns a copy of the kept bytes.
func (b *CapBuffer) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]byte(nil), b.buf...)
}

// Truncated reports whether any bytes were dropped.
func (b *CapBuffer) Truncated() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.truncated
}
