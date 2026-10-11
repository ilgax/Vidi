// Package upstream checks that Relay can still resolve public hostnames. A
// broken container resolver lets IP-only traffic through while every named
// destination fails, which listener readiness alone never shows.
package upstream

import (
	"context"
	"log/slog"
	"net/netip"
	"sync/atomic"
	"time"
)

// Hosts are well-known names whose resolution says nothing about any student.
var Hosts = []string{"www.apple.com", "www.google.com", "one.one.one.one"}

const (
	Interval = 30 * time.Second
	Timeout  = 3 * time.Second
)

type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// Checker records whether the latest probe resolved at least one host. It
// starts healthy so a fresh process is judged by its first real probe.
type Checker struct {
	resolver Resolver
	failing  atomic.Bool
	Failures atomic.Uint64
}

func New(resolver Resolver) *Checker { return &Checker{resolver: resolver} }

// Healthy is false only after a probe in which every host failed.
func (c *Checker) Healthy() bool { return c == nil || !c.failing.Load() }

// Probe resolves the hosts in order and stops at the first success.
func (c *Checker) Probe(ctx context.Context) bool {
	ok := false
	for _, host := range Hosts {
		attempt, cancel := context.WithTimeout(ctx, Timeout)
		addresses, err := c.resolver.LookupNetIP(attempt, "ip", host)
		cancel()
		if err == nil && len(addresses) > 0 {
			ok = true
			break
		}
	}
	if ctx.Err() != nil {
		return c.Healthy()
	}
	if !ok {
		c.Failures.Add(1)
	}
	if was := c.failing.Swap(!ok); was != !ok {
		if ok {
			slog.Info("Relay upstream DNS recovered", "service", "relay", "event_type", "relay.upstream_dns_recovered")
		} else {
			slog.Error("Relay cannot resolve public hostnames", "service", "relay", "event_type", "relay.upstream_dns_unavailable")
		}
	}
	return ok
}

// Run probes immediately and then every Interval until ctx ends.
func (c *Checker) Run(ctx context.Context) {
	ticker := time.NewTicker(Interval)
	defer ticker.Stop()
	for {
		c.Probe(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
