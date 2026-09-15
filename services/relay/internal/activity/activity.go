// Package activity accounts for flow lifetimes and byte deltas without retaining
// packet data. A full queue or bucket map drops telemetry, never forwarding work.
package activity

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
)

type Destination struct {
	Device      string `json:"device"`
	Hostname    string `json:"hostname"`
	IP          string `json:"ip"`
	Transport   string `json:"transport"`
	Decision    string `json:"decision"`
	Reason      string `json:"reason"`
	PolicyState string `json:"policy_state"`
}

type Bucket struct {
	Destination
	Start            time.Time `json:"start"`
	First            time.Time `json:"first"`
	Last             time.Time `json:"last"`
	EvidenceAt       time.Time `json:"evidence_at"`
	Connections      uint64    `json:"connections"`
	Blocked          uint64    `json:"blocked"`
	Uploaded         uint64    `json:"uploaded"`
	Downloaded       uint64    `json:"downloaded"`
	FlowMilliseconds uint64    `json:"flow_milliseconds"`
}
type Batch struct {
	ID      string    `json:"id"`
	Created time.Time `json:"created"`
	Buckets []Bucket  `json:"buckets"`
}
type bucketKey struct {
	Destination
	minute int64
}
type Flow struct {
	Destination
	uploaded, downloaded atomic.Uint64
	lastTraffic          atomic.Int64
	lastSample           time.Time // Tracker.mu
}

func (f *Flow) Upload(n int) {
	if n > 0 {
		f.uploaded.Add(uint64(n))
		f.lastTraffic.Store(time.Now().UnixNano())
	}
}
func (f *Flow) Download(n int) {
	if n > 0 {
		f.downloaded.Add(uint64(n))
		f.lastTraffic.Store(time.Now().UnixNano())
	}
}
func (f *Flow) LastTraffic() time.Time { return time.Unix(0, f.lastTraffic.Load()).UTC() }

type Tracker struct {
	// PolicyState is configured before sampling starts; it never performs I/O.
	PolicyState          func() string
	mu                   sync.Mutex
	flows                map[*Flow]struct{}
	buckets              map[bucketKey]*Bucket
	maxFlows, maxBuckets int
	Queue                chan Batch
	Dropped              atomic.Uint64
}

func New(maxFlows, maxBuckets, queueSize int) *Tracker {
	if maxFlows < 1 || maxBuckets < 1 || queueSize < 1 {
		panic("invalid accounting bounds")
	}
	return &Tracker{flows: make(map[*Flow]struct{}), buckets: make(map[bucketKey]*Bucket), maxFlows: maxFlows, maxBuckets: maxBuckets, Queue: make(chan Batch, queueSize)}
}
func (t *Tracker) Start(d Destination, at time.Time) *Flow {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.flows) >= t.maxFlows {
		t.Dropped.Add(1)
		return nil
	}
	f := &Flow{Destination: d, lastSample: at}
	f.lastTraffic.Store(at.UnixNano())
	t.flows[f] = struct{}{}
	if b := t.bucket(d, at, at, at); b != nil {
		b.Connections++
		if at.After(b.EvidenceAt) {
			b.EvidenceAt = at
		}
		if d.Decision == "deny" {
			b.Blocked++
		}
	}
	return f
}
func (t *Tracker) bucket(d Destination, at, first, last time.Time) *Bucket {
	start := at.UTC().Truncate(time.Minute)
	key := bucketKey{d, start.Unix()}
	b := t.buckets[key]
	if b == nil {
		if len(t.buckets) >= t.maxBuckets {
			t.Dropped.Add(1)
			return nil
		}
		b = &Bucket{Destination: d, Start: start, First: first, Last: last}
		t.buckets[key] = b
	}
	if first.Before(b.First) {
		b.First = first
	}
	if last.After(b.Last) {
		b.Last = last
	}
	return b
}

// Sample splits elapsed flow lifetime exactly at minute boundaries. Byte deltas
// are apportioned by elapsed interval (normally 1 second); it does not claim
// packet timestamps. Integer remainders go to the final interval, preserving sums.
func (t *Tracker) sample(f *Flow, now time.Time) {
	if !now.After(f.lastSample) {
		return
	}
	upload, download := f.uploaded.Swap(0), f.downloaded.Swap(0)
	destination := f.Destination
	if t.PolicyState != nil && (upload > 0 || download > 0) {
		destination.PolicyState = t.PolicyState()
	}
	from := f.lastSample
	total := now.Sub(from)
	f.lastSample = now
	// Pauses exceeding a day are deliberately dropped to bound recovery work.
	if total > 24*time.Hour {
		t.Dropped.Add(1)
		return
	}
	for from.Before(now) {
		end := from.UTC().Truncate(time.Minute).Add(time.Minute)
		if end.After(now) {
			end = now
		}
		duration := end.Sub(from)
		remaining := now.Sub(from)
		u, d := upload, download
		if end.Before(now) {
			u = uint64(float64(upload) * float64(duration) / float64(remaining))
			d = uint64(float64(download) * float64(duration) / float64(remaining))
		}
		if b := t.bucket(destination, from, from, end); b != nil {
			b.Uploaded += u
			b.Downloaded += d
			b.FlowMilliseconds += uint64(duration / time.Millisecond)
			if evidence := f.LastTraffic(); evidence.After(b.EvidenceAt) {
				b.EvidenceAt = evidence
			}
		}
		upload -= u
		download -= d
		from = end
	}
}
func (t *Tracker) End(f *Flow, now time.Time) {
	if f == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, ok := t.flows[f]; ok {
		t.sample(f, now)
		delete(t.flows, f)
	}
}
func (t *Tracker) Sample(now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for f := range t.flows {
		t.sample(f, now)
	}
}
func (t *Tracker) Flush(now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for f := range t.flows {
		t.sample(f, now)
	}
	batch := Batch{ID: uuid.NewString(), Created: now.UTC()}
	send := func() {
		if len(batch.Buckets) == 0 {
			return
		}
		select {
		case t.Queue <- batch:
		default:
			t.Dropped.Add(uint64(len(batch.Buckets)))
		}
		batch = Batch{ID: uuid.NewString(), Created: now.UTC()}
	}
	for key, b := range t.buckets {
		batch.Buckets = append(batch.Buckets, *b)
		delete(t.buckets, key)
		if len(batch.Buckets) == 256 {
			send()
		}
	}
	send()
}
