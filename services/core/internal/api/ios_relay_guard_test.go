package api

import (
	"testing"
	"time"
)

func TestRelayGuardHysteresis(t *testing.T) {
	g := relayGuard{}
	start := time.Now()
	// A deploy restart or short blip never removes profiles.
	if s, changed := g.step(false, false, start); s || changed {
		t.Fatal("first failure must not suspend")
	}
	if _, changed := g.step(true, false, start.Add(5*time.Minute)); changed {
		t.Fatal("recovery before the trip window must not change state")
	}
	if _, changed := g.step(false, false, start.Add(6*time.Minute)); changed {
		t.Fatal("a fresh failure restarts the trip window")
	}
	if s, changed := g.step(false, false, start.Add(6*time.Minute+relayGuardTrip)); !s || !changed {
		t.Fatal("sustained failure must suspend")
	}
	// Recovery must also be sustained before profiles come back.
	resume := start.Add(time.Hour)
	if s, changed := g.step(true, true, resume); !s || changed {
		t.Fatal("first healthy probe must not resume")
	}
	if _, changed := g.step(false, true, resume.Add(time.Minute)); changed {
		t.Fatal("failure while suspended keeps suspension")
	}
	if _, changed := g.step(true, true, resume.Add(2*time.Minute)); changed {
		t.Fatal("recovery window restarts after a failure")
	}
	if s, changed := g.step(true, true, resume.Add(2*time.Minute+relayGuardRecover)); s || !changed {
		t.Fatal("sustained recovery must resume")
	}
}
