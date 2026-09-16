package activity

import (
	"sync"
	"testing"
	"time"
)

func TestPeriodicAccountingAndBounds(t *testing.T) {
	tracker := New(2, 10, 1)
	at := time.Date(2026, 1, 1, 0, 0, 30, 0, time.UTC)
	f := tracker.Start(Destination{Device: "device", Transport: "tcp", Decision: "allow"}, at)
	f.Upload(101)
	f.Download(205)
	tracker.Sample(at.Add(time.Minute))
	tracker.Flush(at.Add(time.Minute))
	batch := <-tracker.Queue
	var up, down, duration, connections uint64
	for _, b := range batch.Buckets {
		up += b.Uploaded
		down += b.Downloaded
		duration += b.FlowMilliseconds
		connections += b.Connections
	}
	if up != 101 || down != 205 || duration != 60000 || connections != 1 || len(batch.Buckets) != 2 {
		t.Fatalf("incorrect split: %+v", batch)
	}
	f.Upload(7)
	tracker.Flush(at.Add(2 * time.Minute))
	tracker.Flush(at.Add(3 * time.Minute))
	if tracker.Dropped.Load() == 0 {
		t.Fatal("overload invisible")
	}
	tracker.End(f, at.Add(3*time.Minute))
	tracker.End(f, at.Add(3*time.Minute))
	if len(tracker.flows) != 0 {
		t.Fatal("flow leaked")
	}
}
func TestConcurrentAccounting(t *testing.T) {
	tracker := New(128, 128, 2)
	var group sync.WaitGroup
	for i := 0; i < 32; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			f := tracker.Start(Destination{}, time.Now())
			for j := 0; j < 100; j++ {
				f.Upload(1)
				tracker.Sample(time.Now())
			}
			tracker.End(f, time.Now())
		}()
	}
	group.Wait()
	tracker.Flush(time.Now())
	batch := <-tracker.Queue
	var total uint64
	for _, b := range batch.Buckets {
		total += b.Uploaded
	}
	if total != 3200 {
		t.Fatal(total)
	}
}

func TestLongLivedTrafficReportsCurrentPolicyDegradation(t *testing.T) {
	tracker := New(2, 10, 2)
	tracker.PolicyState = func() string { return "last_known_good" }
	start := time.Now().UTC()
	flow := tracker.Start(Destination{PolicyState: "healthy"}, start)
	flow.Upload(10)
	tracker.Flush(start.Add(time.Second))
	batch := <-tracker.Queue
	found := false
	for _, bucket := range batch.Buckets {
		if bucket.Uploaded == 10 {
			found = true
			if bucket.PolicyState != "last_known_good" {
				t.Fatal("old opening state hid backend outage")
			}
		}
	}
	if !found {
		t.Fatal("missing traffic")
	}
	tracker.End(flow, start.Add(2*time.Second))
}
