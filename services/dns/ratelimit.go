package main

import (
	"sync"
	"time"
)

const (
	dnsLimiterMaxBuckets = 4096
	dnsLimiterIdleTTL    = 10 * time.Minute
)

// tokenBucketLimiter is a simple in-memory token-bucket rate limiter.
type tokenBucketLimiter struct {
	mu         sync.Mutex
	buckets    map[string]*tokenBucket
	rate       float64
	burst      float64
	maxBuckets int
}

type tokenBucket struct {
	tokens float64
	last   time.Time
}

func newTokenBucketLimiter(rate, burst float64) *tokenBucketLimiter {
	return &tokenBucketLimiter{
		buckets:    make(map[string]*tokenBucket),
		rate:       rate,
		burst:      burst,
		maxBuckets: dnsLimiterMaxBuckets,
	}
}

// allow consumes one token for key; reports false when the bucket is empty.
func (l *tokenBucketLimiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := time.Now()
	b, ok := l.buckets[key]
	if !ok {
		l.evictOldestIfFull()
		b = &tokenBucket{tokens: l.burst, last: now}
		l.buckets[key] = b
	}

	elapsed := now.Sub(b.last).Seconds()
	if elapsed > 0 {
		b.tokens += elapsed * l.rate
		if b.tokens > l.burst {
			b.tokens = l.burst
		}
	}
	// Every request counts as activity for idle eviction.
	b.last = now

	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// prune evicts idle buckets so a firehose of distinct keys cannot grow memory.
func (l *tokenBucketLimiter) prune() {
	l.mu.Lock()
	defer l.mu.Unlock()

	cutoff := time.Now().Add(-dnsLimiterIdleTTL)
	for key, b := range l.buckets {
		if b.last.Before(cutoff) {
			delete(l.buckets, key)
		}
	}
}

func (l *tokenBucketLimiter) evictOldestIfFull() {
	if l.maxBuckets <= 0 || len(l.buckets) < l.maxBuckets {
		return
	}
	var oldestKey string
	var oldest time.Time
	for key, bucket := range l.buckets {
		if oldestKey == "" || bucket.last.Before(oldest) ||
			(bucket.last.Equal(oldest) && key < oldestKey) {
			oldestKey = key
			oldest = bucket.last
		}
	}
	if oldestKey != "" {
		delete(l.buckets, oldestKey)
	}
}

func (l *tokenBucketLimiter) size() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.buckets)
}

// setLimits changes the refill rate and burst for every key. Existing buckets
// keep their tokens, capped at the new burst.
func (l *tokenBucketLimiter) setLimits(rate, burst float64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.rate == rate && l.burst == burst {
		return
	}
	l.rate, l.burst = rate, burst
	for _, b := range l.buckets {
		if b.tokens > burst {
			b.tokens = burst
		}
	}
}
