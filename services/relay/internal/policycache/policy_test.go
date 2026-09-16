package policycache

import (
	"dns/policy"
	"sync"
	"testing"
	"time"
)

type categories struct{}

func (categories) Match(string) ([]string, error) { return []string{"facebook"}, nil }
func TestCanonicalDecisionsAndLastKnownGood(t *testing.T) {
	cache := New(categories{})
	if d := cache.Decide("device", "blocked.example"); !d.Allowed || d.State != "fail_open" {
		t.Fatal(d)
	}
	snapshot := Snapshot{"device": {Rules: map[string]Rule{"blocked.example": {Action: "block"}, "allowed.blocked.example": {Action: "allow"}}, Categories: map[string]bool{"facebook": true}}}
	cache.Install(snapshot, time.Now())
	snapshot["device"].Rules["blocked.example"] = Rule{Action: "allow"}
	for _, host := range []string{"blocked.example", "sub.blocked.example", "allowed.blocked.example", "category.example", "mask.icloud.com"} {
		d := cache.Decide("device", host)
		canonical := policy.Evaluate(host, func(s string) (string, bool) {
			switch s {
			case "blocked.example":
				return "block", true
			case "allowed.blocked.example":
				return "allow", true
			}
			return "", false
		}, func(string) bool { return true }, []string{"facebook"}, false)
		if d.Allowed == canonical.Blocked {
			t.Fatalf("DNS divergence %s: %+v", host, d)
		}
	}
	cache.Failed()
	if d := cache.Decide("device", "blocked.example"); d.Allowed || d.State != "last_known_good" {
		t.Fatal(d)
	}
	for _, ip := range []string{"203.0.113.1", "2001:db8::1"} {
		if d := cache.Decide("device", ip); !d.Allowed || d.Reason != "ip_only" {
			t.Fatal(d)
		}
	}
	if policy.Priority(true, true) <= policy.Priority(true, false) || policy.Priority(true, false) <= policy.Priority(false, true) {
		t.Fatal("canonical priority changed")
	}
}
func TestConcurrentPublication(t *testing.T) {
	c := New(categories{})
	var g sync.WaitGroup
	for i := 0; i < 8; i++ {
		g.Go(func() {
			for j := 0; j < 100; j++ {
				c.Install(Snapshot{}, time.Now())
				c.Decide("device", "example.com")
				c.Failed()
			}
		})
	}
	g.Wait()
}

func TestUnusableIndexAndOversizedPublicationKeepPolicy(t *testing.T) {
	cache := New(nil)
	cache.Install(Snapshot{"device": {Rules: map[string]Rule{"blocked.example": {Action: "block"}, "allowed.example": {Action: "allow"}}}}, time.Now())
	if cache.State() != "fail_open" {
		t.Fatal("missing index hidden")
	}
	if cache.Decide("device", "blocked.example").Allowed {
		t.Fatal("explicit block lost")
	}
	if !cache.Decide("device", "allowed.example").Allowed {
		t.Fatal("explicit allow lost")
	}
	cache.Install(nil, time.Now())
	if cache.Decide("device", "blocked.example").Allowed {
		t.Fatal("nil snapshot replaced last-known-good")
	}
}
