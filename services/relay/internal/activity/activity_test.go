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
	for _, tc := range []struct {
		name           string
		second         int
		trafficBuckets int
	}{
		{"within_minute", 30, 1},
		{"across_minute_boundary", 59, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tracker := New(2, 10, 2)
			policyState := "healthy"
			tracker.PolicyState = func() string { return policyState }
			start := time.Date(2026, 1, 1, 0, 0, tc.second, 500000000, time.UTC)
			flow := tracker.Start(Destination{PolicyState: policyState}, start)
			policyState = "last_known_good"
			flow.Upload(10)
			flow.Download(20)
			tracker.Flush(start.Add(time.Second))
			batch := <-tracker.Queue
			var uploaded, downloaded uint64
			trafficBuckets := 0
			for _, bucket := range batch.Buckets {
				uploaded += bucket.Uploaded
				downloaded += bucket.Downloaded
				if bucket.Uploaded > 0 || bucket.Downloaded > 0 {
					trafficBuckets++
					if bucket.PolicyState != "last_known_good" {
						t.Fatal("old opening state hid backend outage")
					}
				}
			}
			if uploaded != 10 || downloaded != 20 || trafficBuckets != tc.trafficBuckets {
				t.Fatalf("incorrect traffic accounting: %+v", batch)
			}
			tracker.End(flow, start.Add(2*time.Second))
		})
	}
}
