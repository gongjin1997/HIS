package ratelimit

import (
	"sync"
	"time"
)

// Decision is the atomic outcome of a GCRA rate-limit check (LiveOps 03.1 & 04.4 Engine 6).
type Decision struct {
	Allowed    bool
	RetryAfter time.Duration
	LimitRPS   int
	Burst      int
}

type bucket struct {
	tatUs    int64 // Theoretical Arrival Time in microseconds
	expireUs int64
}

// GCRALimiter implements the Generic Cell Rate Algorithm (smooth leaky/token bucket with exact Retry-After).
type GCRALimiter struct {
	mu      sync.Mutex
	buckets map[string]bucket
	ops     uint64
}

func NewGCRALimiter() *GCRALimiter {
	return &GCRALimiter{
		buckets: make(map[string]bucket),
	}
}

// Allow checks and atomically advances the TAT for key at now.
func (l *GCRALimiter) Allow(key string, rps, burst int, now time.Time) Decision {
	if rps <= 0 {
		return Decision{Allowed: true, LimitRPS: rps, Burst: burst}
	}
	if burst <= 0 {
		burst = rps
	}
	emissionUs := int64(time.Second/time.Microsecond) / int64(rps)
	if emissionUs <= 0 {
		emissionUs = 1
	}
	burstOffsetUs := emissionUs * int64(burst)
	nowUs := now.UnixMicro()

	l.mu.Lock()
	defer l.mu.Unlock()

	l.ops++
	if l.ops%2048 == 0 {
		for k, b := range l.buckets {
			if nowUs > b.expireUs {
				delete(l.buckets, k)
			}
		}
	}

	b := l.buckets[key]
	tat := b.tatUs
	if tat < nowUs {
		tat = nowUs
	}
	allowAt := tat - burstOffsetUs
	if nowUs < allowAt {
		return Decision{
			Allowed:    false,
			RetryAfter: time.Duration(allowAt-nowUs) * time.Microsecond,
			LimitRPS:   rps,
			Burst:      burst,
		}
	}
	newTAT := tat + emissionUs
	l.buckets[key] = bucket{
		tatUs:    newTAT,
		expireUs: newTAT + int64(time.Second/time.Microsecond),
	}
	return Decision{Allowed: true, LimitRPS: rps, Burst: burst}
}
