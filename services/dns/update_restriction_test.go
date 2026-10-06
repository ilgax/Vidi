package main

import (
	"context"
	"testing"
)

func TestUpdateRestrictionAllowsOnlyUpdatePath(t *testing.T) {
	t.Setenv("VIDI_DOMAIN", "vidi.example.com")
	t.Setenv("PANEL_DOMAIN", "")
	old := activePolicy
	defer installPolicySnapshot(old)
	installPolicySnapshot(&policySnapshot{
		devices:          map[string]devicePolicy{},
		updateRestricted: map[string]bool{"old-phone": true},
	})

	for _, domain := range []string{"play.google.com", "play.googleapis.com", "r3---sn-abc.gvt1.com", "accounts.google.com", "clients3.google.com", "vidi.example.com", "dns.vidi.example.com"} {
		decision, err := evaluatePolicy("old-phone", domain)
		if err != nil || decision.blocked {
			t.Fatalf("%s must stay reachable while restricted: %+v %v", domain, decision, err)
		}
	}
	for _, domain := range []string{"youtube.com", "www.google.com", "instagram.com", "evilgoogleapis.com"} {
		decision, err := evaluatePolicy("old-phone", domain)
		if err != nil || !decision.blocked || decision.reason != updateRequiredBlockReason {
			t.Fatalf("%s must be refused while restricted: %+v %v", domain, decision, err)
		}
		if validatePolicyDecision(decision) != nil || decision.hasTeacherBlockMetadata() {
			t.Fatalf("update restriction must be a valid system decision: %+v", decision)
		}
	}
	if decision, _ := evaluatePolicy("other-phone", "youtube.com"); decision.blocked {
		t.Fatal("an unrestricted device must not be affected")
	}
}

func TestLoadUpdateRestrictions(t *testing.T) {
	rows := &deviceIDRows{ids: []string{"old-phone"}}
	restricted, ok := loadUpdateRestrictions(context.Background(), func(_ context.Context, query string, _ ...any) (policyRows, error) {
		if query != updateRestrictedDevicesQuery {
			t.Fatalf("unexpected query %q", query)
		}
		return rows, nil
	})
	if !ok || !restricted["old-phone"] || !rows.closed {
		t.Fatalf("restricted devices not loaded: %v %v", restricted, ok)
	}
}

type deviceIDRows struct {
	ids    []string
	index  int
	closed bool
}

func (rows *deviceIDRows) Next() bool { return rows.index < len(rows.ids) }
func (rows *deviceIDRows) Scan(dest ...any) error {
	*(dest[0].(*string)) = rows.ids[rows.index]
	rows.index++
	return nil
}
func (rows *deviceIDRows) Err() error { return nil }
func (rows *deviceIDRows) Close()     { rows.closed = true }
