package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"log/slog"
	"sync"
	"time"
)

const credentialAuthTTL = 20 * time.Second
const credentialUseInterval = 5 * time.Minute
const credentialUseRetryInterval = 10 * time.Second
const credentialStateLimit = 8192

type credentialCacheKey struct {
	id     string
	digest [sha256.Size]byte
}

type credentialUseSample struct {
	next     time.Time
	inFlight bool
}

type credentialState struct {
	mu sync.Mutex
	// Stripes coalesce concurrent misses without retaining unbounded in-flight keys.
	stripes  [64]sync.Mutex
	positive map[credentialCacheKey]time.Time
	used     map[credentialCacheKey]credentialUseSample
	now      func() time.Time
}

func newCredentialState() *credentialState {
	return &credentialState{positive: make(map[credentialCacheKey]time.Time), used: make(map[credentialCacheKey]credentialUseSample), now: time.Now}
}

var urlCredentialState = newCredentialState()

func (s *credentialState) authenticate(ctx context.Context, key credentialCacheKey) error {
	if s.cached(key) {
		return nil
	}
	stripe := &s.stripes[int(key.digest[0])%len(s.stripes)]
	stripe.Lock()
	defer stripe.Unlock()
	if s.cached(key) {
		return nil
	}
	started := s.now()
	hash, active, err := lookupURLCredential(ctx, key.id)
	if err != nil {
		return errAuthBackend
	}
	if !active {
		return errAuthDeviceRejected
	}
	if len(hash) != sha256.Size || subtle.ConstantTimeCompare(hash, key.digest[:]) != 1 {
		return errAuthInvalidToken
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	for k, expires := range s.positive {
		if !now.Before(expires) {
			delete(s.positive, k)
		}
	}
	if len(s.positive) >= credentialStateLimit {
		for k := range s.positive {
			delete(s.positive, k)
			break
		}
	}
	// Expiry starts BEFORE the DB read: a slow lookup cannot extend revocation.
	if now.Before(started.Add(credentialAuthTTL)) {
		s.positive[key] = started.Add(credentialAuthTTL)
	}
	return nil
}

func (s *credentialState) cached(key credentialCacheKey) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	expiry, ok := s.positive[key]
	return ok && s.now().Before(expiry)
}

func (s *credentialState) observe(ctx context.Context, key credentialCacheKey) {
	now := s.now()
	s.mu.Lock()
	if sample, ok := s.used[key]; ok && (sample.inFlight || now.Before(sample.next)) {
		s.mu.Unlock()
		return
	}
	for generation, sample := range s.used {
		if !sample.inFlight && !now.Before(sample.next) {
			delete(s.used, generation)
		}
	}
	if len(s.used) >= credentialStateLimit {
		s.mu.Unlock()
		return
	}
	// An in-flight write cannot be pruned, even if PostgreSQL is slow.
	s.used[key] = credentialUseSample{inFlight: true}
	s.mu.Unlock()
	persisted, err := persistURLCredentialUse(ctx, key.id, key.digest[:])
	s.mu.Lock()
	delay := credentialUseInterval
	if err != nil || !persisted {
		// A stale cached credential must not claim a successful sample or
		// generate a write storm during its remaining auth-cache grace period.
		delay = credentialUseRetryInterval
	}
	s.used[key] = credentialUseSample{next: s.now().Add(delay)}
	s.mu.Unlock()
	if err != nil {
		slog.Warn("DNS credential observation unavailable", "event_type", "dns.credential_observation_failed", "device_id", key.id)
	}
}

// Only one affected active/verifier-matching row is evidence of current use.
var persistURLCredentialUse = func(ctx context.Context, id string, hash []byte) (bool, error) {
	if dbPool == nil {
		return false, nil
	}
	result, err := dbPool.Exec(ctx, `UPDATE devices SET dns_credential_last_used_at=now() WHERE id=$1 AND removed_at IS NULL AND dns_credential_hash=$2`, id, hash)
	return err == nil && result.RowsAffected() == 1, err
}
