package upstream

import (
	"context"
	"errors"
	"net/netip"
	"testing"
)

type fakeResolver map[string]bool

func (f fakeResolver) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	if f[host] {
		return []netip.Addr{netip.MustParseAddr("192.0.2.1")}, nil
	}
	return nil, errors.New("no such host")
}

func TestCheckerNeedsOneResolvableHost(t *testing.T) {
	resolver := fakeResolver{}
	checker := New(resolver)
	if !checker.Healthy() {
		t.Fatal("a fresh checker must start healthy")
	}
	if checker.Probe(context.Background()) || checker.Healthy() || checker.Failures.Load() != 1 {
		t.Fatal("all hosts failing must report unhealthy")
	}
	resolver[Hosts[len(Hosts)-1]] = true
	if !checker.Probe(context.Background()) || !checker.Healthy() {
		t.Fatal("one resolvable host must report healthy")
	}
}

func TestCanceledProbeKeepsState(t *testing.T) {
	checker := New(fakeResolver{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	checker.Probe(ctx)
	if !checker.Healthy() || checker.Failures.Load() != 0 {
		t.Fatal("shutdown must not count as an upstream failure")
	}
}

func TestNilCheckerIsHealthy(t *testing.T) {
	var checker *Checker
	if !checker.Healthy() {
		t.Fatal("nil checker must not fail monitors")
	}
}
