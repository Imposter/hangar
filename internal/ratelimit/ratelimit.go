// SPDX-License-Identifier: MIT

// Package ratelimit keeps a token bucket per key (a client IP, an install), forgetting
// keys that have been idle for a while.
package ratelimit

import (
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// Limiter is a set of token buckets.
type Limiter struct {
	rate  rate.Limit
	burst int

	mu      sync.Mutex
	buckets map[string]*bucket
	swept   time.Time
}

type bucket struct {
	l    *rate.Limiter
	seen time.Time
}

// New makes a limiter allowing perSecond events per key, in bursts of burst. perSecond <= 0:
// no limit (nil, whose methods allow everything).
func New(perSecond float64, burst int) *Limiter {
	if perSecond <= 0 {
		return nil
	}
	if burst < 1 {
		burst = 1
	}
	return &Limiter{rate: rate.Limit(perSecond), burst: burst, buckets: map[string]*bucket{}, swept: time.Now()}
}

func (l *Limiter) get(key string) *rate.Limiter {
	now := time.Now()
	if now.Sub(l.swept) > time.Minute {
		for k, b := range l.buckets {
			// Idle long enough to have refilled: forgetting it changes nothing.
			if now.Sub(b.seen) > time.Duration(float64(l.burst)/float64(l.rate)*float64(time.Second))+time.Minute {
				delete(l.buckets, k)
			}
		}
		l.swept = now
	}
	b := l.buckets[key]
	if b == nil {
		b = &bucket{l: rate.NewLimiter(l.rate, l.burst)}
		l.buckets[key] = b
	}
	b.seen = now
	return b.l
}

// Allow takes a token for key and reports whether there was one.
func (l *Limiter) Allow(key string) bool {
	if l == nil {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.get(key).Allow()
}

// Exhausted reports whether key has no token left, without taking one. With Allow called
// only on failures, it limits failures rather than requests.
func (l *Limiter) Exhausted(key string) bool {
	if l == nil {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.get(key).Tokens() < 1
}
