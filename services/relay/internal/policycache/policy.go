package policycache

import (
	"context"
	"errors"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"dns/categorydata"
	"dns/policy"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Rule struct {
	Action   string
	Priority int
}
type Device struct {
	Rules      map[string]Rule
	Categories map[string]bool
}
type Snapshot map[string]Device
type Classifier interface {
	Match(string) ([]string, error)
}
type Decision struct {
	Allowed bool
	Reason  string
	State   string
}
type Cache struct {
	mu                   sync.RWMutex
	snapshot             Snapshot
	loaded               time.Time
	degraded             bool
	classifier           Classifier
	classificationFailed atomic.Bool
}

func New(classifier Classifier) *Cache { return &Cache{classifier: classifier} }
func (c *Cache) Install(snapshot Snapshot, at time.Time) {
	// Copy before publication; callers cannot mutate a live policy map.
	if snapshot == nil || len(snapshot) > MaxDevices {
		c.Failed()
		return
	}
	count := 0
	for _, d := range snapshot {
		count += len(d.Rules) + len(d.Categories)
		if count > MaxRules {
			c.Failed()
			return
		}
	}
	next := make(Snapshot, len(snapshot))
	for id, d := range snapshot {
		n := Device{Rules: map[string]Rule{}, Categories: map[string]bool{}}
		for k, v := range d.Rules {
			n.Rules[k] = v
		}
		for k, v := range d.Categories {
			n.Categories[k] = v
		}
		next[id] = n
	}
	c.mu.Lock()
	c.snapshot = next
	c.loaded = at
	c.degraded = false
	c.mu.Unlock()
}
func (c *Cache) Failed() { c.mu.Lock(); c.degraded = true; c.mu.Unlock() }
func (c *Cache) State() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.snapshot == nil || c.classifier == nil || c.classificationFailed.Load() {
		return "fail_open"
	}
	if c.degraded {
		return "last_known_good"
	}
	return "healthy"
}
func (c *Cache) Decide(device, hostname string) Decision {
	c.mu.RLock()
	snapshot := c.snapshot
	degraded := c.degraded
	c.mu.RUnlock()
	state := "healthy"
	if degraded {
		state = "last_known_good"
	}
	if snapshot == nil {
		return Decision{true, "policy_unavailable", "fail_open"}
	}
	// IP-only targets never acquire a hostname from reverse DNS or correlations.
	if _, err := netip.ParseAddr(hostname); err == nil || hostname == "" {
		return Decision{true, "ip_only", state}
	}
	normalized, err := categorydata.NormalizeDomain(hostname)
	if err != nil {
		return Decision{true, "unclassified", state}
	}
	d := snapshot[device]
	var classified []string
	if c.classifier != nil {
		classified, err = c.classifier.Match(normalized)
	} else {
		err = errors.New("category index unavailable")
	}
	c.classificationFailed.Store(err != nil)
	if err != nil {
		state = "fail_open"
	}
	decision := policy.Evaluate(normalized, func(suffix string) (string, bool) { r, ok := d.Rules[suffix]; return r.Action, ok }, func(category string) bool { return d.Categories[category] }, classified, false)
	if decision.Blocked {
		return Decision{false, decision.Reason, state}
	}
	// Explicit allows and blocks still work if enrichment/index lookup fails.
	if err != nil && !decision.Explicit {
		c.classificationFailed.Store(true)
		return Decision{true, "category_unavailable", "fail_open"}
	}
	return Decision{true, "allow", state}
}

const MaxDevices = 50000
const MaxRules = 500000

// Load reads the same authoritative ownership/priority queries as DNS inside a
// repeatable-read transaction. No database call occurs on the forwarding path.
func Load(ctx context.Context, pool *pgxpool.Pool) (Snapshot, error) {
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	next := Snapshot{}
	count := 0
	ensure := func(id string) Device {
		d, ok := next[id]
		if !ok {
			d = Device{Rules: map[string]Rule{}, Categories: map[string]bool{}}
			next[id] = d
		}
		return d
	}
	rows, err := tx.Query(ctx, policy.DomainRulesQuery)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id, domain, action string
		var student, dev bool
		if err = rows.Scan(&id, &domain, &action, &student, &dev); err != nil {
			rows.Close()
			return nil, err
		}
		count++
		if count > MaxRules || (len(next) >= MaxDevices && next[id].Rules == nil) {
			rows.Close()
			return nil, errors.New("policy bound exceeded")
		}
		domain, err = categorydata.NormalizeQName(domain)
		if err != nil || action != "allow" && action != "block" {
			rows.Close()
			return nil, errors.New("invalid policy")
		}
		d := ensure(id)
		priority := policy.Priority(student, dev)
		old, exists := d.Rules[domain]
		if !exists || priority > old.Priority {
			d.Rules[domain] = Rule{action, priority}
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	rows, err = tx.Query(ctx, policy.CategoryQuery)
	if err != nil {
		return nil, err
	}
	priorities := map[string]map[string]int{}
	for rows.Next() {
		var id, category string
		var enabled, student, dev bool
		if err = rows.Scan(&id, &category, &enabled, &student, &dev); err != nil {
			rows.Close()
			return nil, err
		}
		count++
		if count > MaxRules || (len(next) >= MaxDevices && next[id].Rules == nil) || !categorydata.KnownCategory(category) {
			rows.Close()
			return nil, errors.New("invalid or oversized policy")
		}
		d := ensure(id)
		if priorities[id] == nil {
			priorities[id] = map[string]int{}
		}
		priority := policy.Priority(student, dev)
		old, exists := priorities[id][category]
		if !exists || priority > old {
			d.Categories[category] = enabled
			priorities[id][category] = priority
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return next, nil
}
