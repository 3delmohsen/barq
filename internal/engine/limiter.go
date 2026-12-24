package engine

import (
	"context"
	"sync"
	"time"
)

// Limiter is a token bucket that lets callers go into debt and then sleep it
// off. A rate of 0 means unlimited. Safe for concurrent use; the rate can be
// changed while downloads are running.
type Limiter struct {
	mu     sync.Mutex
	rate   float64 // bytes per second
	tokens float64
	last   time.Time
}

func NewLimiter(bytesPerSec int64) *Limiter {
	l := &Limiter{last: time.Now()}
	l.SetRate(bytesPerSec)
	return l
}

func (l *Limiter) SetRate(bytesPerSec int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if bytesPerSec < 0 {
		bytesPerSec = 0
	}
	l.rate = float64(bytesPerSec)
	l.tokens = 0
	l.last = time.Now()
}

func (l *Limiter) Rate() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return int64(l.rate)
}

func (l *Limiter) reserve(n int) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.rate <= 0 {
		return 0
	}
	now := time.Now()
	l.tokens += now.Sub(l.last).Seconds() * l.rate
	l.last = now
	if burst := l.rate / 5; l.tokens > burst { // at most 200 ms of burst
		l.tokens = burst
	}
	l.tokens -= float64(n)
	if l.tokens >= 0 {
		return 0
	}
	return time.Duration(-l.tokens / l.rate * float64(time.Second))
}

// Wait charges n bytes and sleeps as long as the rate requires.
func (l *Limiter) Wait(ctx context.Context, n int) {
	d := l.reserve(n)
	for d > 0 && ctx.Err() == nil {
		// Sleep in slices so that raising the limit takes effect quickly.
		step := min(d, 500*time.Millisecond)
		sleep(ctx, step)
		d -= step
		if l.Rate() == 0 {
			return
		}
	}
}

func sleep(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}
