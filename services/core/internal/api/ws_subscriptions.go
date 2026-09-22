package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

const (
	wsSubscriptionLimit = 32
	wsSubscriptionBytes = 16 * 1024
	wsReplacementRate   = 5
	wsReplacementBurst  = 10
	wsTelemetryLimit    = 128
	wsTelemetryBytes    = 128 * 1024
	wsControlLimit      = 16
	wsBatchLimit        = 50
	wsBatchBytes        = 64 * 1024
	wsBatchWindow       = 250 * time.Millisecond
)

// Scope has exactly one selector. IDs in the accepted wire descriptors remain
// public references; canonical IDs exist only in resolvedSubscription.
type wsScope struct {
	Authorized bool   `json:"authorized,omitempty"`
	Device     string `json:"device,omitempty"`
	Student    string `json:"student,omitempty"`
}

func (s *wsScope) UnmarshalJSON(body []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil || len(fields) != 1 {
		return fmt.Errorf("exactly one scope is required")
	}
	*s = wsScope{}
	for key, value := range fields {
		switch key {
		case "authorized":
			if json.Unmarshal(value, &s.Authorized) != nil || !s.Authorized {
				return fmt.Errorf("invalid authorized scope")
			}
		case "device":
			if json.Unmarshal(value, &s.Device) != nil || s.Device == "" {
				return fmt.Errorf("invalid device scope")
			}
		case "student":
			if json.Unmarshal(value, &s.Student) != nil || s.Student == "" {
				return fmt.Errorf("invalid student scope")
			}
		default:
			return fmt.Errorf("unknown scope")
		}
	}
	return nil
}

type wsSubscription struct {
	Topic string  `json:"topic"`
	Scope wsScope `json:"scope"`
}
type resolvedSubscription struct {
	wsSubscription
	device  string
	student string
}
type wsReplacement struct {
	Type          string           `json:"type"`
	Generation    uint64           `json:"generation"`
	Subscriptions []wsSubscription `json:"subscriptions"`
}
type wsEvent struct {
	Type string                     `json:"type"`
	Data map[string]json.RawMessage `json:"data"`
}

func (e wsEvent) field(key string) string {
	var s string
	_ = json.Unmarshal(e.Data[key], &s)
	return s
}

type queuedWS struct {
	body       []byte
	generation uint64
	key        string
	control    bool
	mandatory  bool
	version    uint64
	statistics *resolvedSubscription
}
type wsV2 struct {
	delivery       sync.RWMutex // fences replacement against an already authorized write
	mu             sync.Mutex
	subscriptions  []resolvedSubscription
	generation     uint64
	fingerprint    string
	telemetry      []queuedWS
	telemetryBytes int
	state          []queuedWS
	needsResync    bool
	closed         bool
	wake           chan struct{}
	tokens         float64
	refill         time.Time
	statisticsSent map[string]time.Time // at most one key per installed descriptor (32)
}

func newWSV2() *wsV2 {
	return &wsV2{wake: make(chan struct{}, 1), tokens: wsReplacementBurst, refill: time.Now()}
}
func (s *wsV2) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}
func wsTopicAllowed(topic string) bool {
	switch topic {
	case "dns_log", "dns_statistics", "screen_time_result", "device_health", "android_user_switch", "operation_updated", "browsing_activity":
		return true
	}
	return false
}
func wsMandatory(topic string) bool {
	switch topic {
	case "student_transferred", "incident_updated":
		return true
	}
	return false
}
func wsKnownEvent(topic string) bool {
	return wsMandatory(topic) || wsTopicAllowed(topic) || topic == "alert" || topic == "alert_resolved"
}

func parseWSReplacement(body []byte) (wsReplacement, string, error) {
	var r wsReplacement
	if len(body) > wsSubscriptionBytes {
		return r, "", fmt.Errorf("frame too large")
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return r, "", err
	}
	if dec.Decode(new(any)) != io.EOF || r.Type != "subscriptions_set" || r.Generation == 0 || r.Generation > 9007199254740991 || r.Subscriptions == nil || len(r.Subscriptions) > wsSubscriptionLimit {
		return r, "", fmt.Errorf("invalid replacement")
	}
	unique := map[string]wsSubscription{}
	for _, d := range r.Subscriptions {
		n := 0
		if d.Scope.Authorized {
			n++
		}
		if d.Scope.Device != "" {
			n++
		}
		if d.Scope.Student != "" {
			n++
		}
		if n != 1 || !wsTopicAllowed(d.Topic) {
			return r, "", fmt.Errorf("invalid descriptor")
		}
		b, _ := json.Marshal(d)
		unique[string(b)] = d
	}
	keys := make([]string, 0, len(unique))
	for key := range unique {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	r.Subscriptions = make([]wsSubscription, 0, len(keys))
	for _, key := range keys {
		r.Subscriptions = append(r.Subscriptions, unique[key])
	}
	return r, strings.Join(keys, "\n"), nil
}

func (c *Client) replaceSubscriptions(body []byte) {
	s := c.v2
	s.mu.Lock()
	now := time.Now()
	s.tokens = min(wsReplacementBurst, s.tokens+now.Sub(s.refill).Seconds()*wsReplacementRate)
	s.refill = now
	if s.tokens < 1 {
		s.mu.Unlock()
		c.subscriptionAck(0, false, nil)
		return
	}
	s.tokens--
	s.mu.Unlock()
	replacement, fingerprint, err := parseWSReplacement(body)
	if err != nil {
		c.subscriptionAck(replacement.Generation, false, nil)
		return
	}
	s.mu.Lock()
	if replacement.Generation <= s.generation {
		ok := replacement.Generation == s.generation && fingerprint == s.fingerprint
		s.mu.Unlock()
		c.subscriptionAck(replacement.Generation, ok, replacement.Subscriptions)
		return
	}
	s.mu.Unlock()
	// Bounded input and rate limiting precede database work. Resolve each scope
	// using current ownership, never a cached student-to-device expansion.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	teacher, err := uuid.Parse(c.TeacherID)
	if err != nil {
		c.subscriptionAck(replacement.Generation, false, nil)
		return
	}
	resolved := make([]resolvedSubscription, 0, len(replacement.Subscriptions))
	for _, d := range replacement.Subscriptions {
		v := resolvedSubscription{wsSubscription: d}
		if d.Scope.Device != "" {
			var id uuid.UUID
			var query string
			var ref uuid.UUID
			if strings.HasPrefix(d.Scope.Device, "dvc_") && len(d.Scope.Device) == 36 {
				ref, err = uuid.Parse(d.Scope.Device[4:])
				query = `SELECT d.id FROM devices d JOIN users s ON s.id=d.student_id WHERE d.panel_ref=$1 AND ($3 OR s.created_by=$2)`
			} else if c.realDev {
				ref, err = uuid.Parse(d.Scope.Device)
				query = `SELECT d.id FROM devices d JOIN users s ON s.id=d.student_id WHERE d.id=$1 AND ($3 OR s.created_by=$2)`
			} else {
				err = fmt.Errorf("invalid reference")
			}
			if err == nil {
				err = dbForContext(ctx).QueryRow(ctx, query, ref, teacher, c.realDev).Scan(&id)
			}
			v.device = id.String()
		} else if d.Scope.Student != "" {
			var id uuid.UUID
			id, err = uuid.Parse(d.Scope.Student)
			v.student = id.String()
			var allowed bool
			if err == nil {
				err = dbForContext(ctx).QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id=$1 AND role='student' AND ($3 OR created_by=$2))`, id, teacher, c.realDev).Scan(&allowed)
				if !allowed {
					err = fmt.Errorf("unavailable")
				}
			}
		}
		if err != nil {
			c.subscriptionAck(replacement.Generation, false, nil)
			return
		}
		resolved = append(resolved, v)
	}
	s.delivery.Lock()
	s.mu.Lock()
	s.subscriptions = resolved
	s.generation = replacement.Generation
	s.fingerprint = fingerprint
	s.statisticsSent = nil
	// Old generation data must never leak after replacement. Reconciliation is
	// explicit in the client once the latest acknowledgement arrives.
	s.telemetry = nil
	s.telemetryBytes = 0
	kept := s.state[:0]
	for _, q := range s.state {
		if q.control || q.mandatory {
			kept = append(kept, q)
		}
	}
	clear(s.state[len(kept):])
	s.state = kept
	s.mu.Unlock()
	s.delivery.Unlock()
	c.subscriptionAck(replacement.Generation, true, replacement.Subscriptions)
}
func (c *Client) subscriptionAck(generation uint64, accepted bool, descriptors []wsSubscription) {
	data := map[string]any{"generation": generation, "accepted": accepted}
	if accepted {
		data["subscriptions"] = descriptors
	} else {
		data["reason"] = "subscription unavailable"
	}
	c.queueV2(queuedWS{body: MustMarshal(map[string]any{"type": "subscriptions_ack", "data": data}), control: true}, false)
}
func (c *Client) queueV2(q queuedWS, telemetry bool) {
	s := c.v2
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	if !q.control {
		q.generation = s.generation
	}
	if q.statistics != nil {
		installed := false
		for _, current := range s.subscriptions {
			if current == *q.statistics {
				installed = true
				break
			}
		}
		if !installed {
			s.mu.Unlock()
			return
		}
	}
	if telemetry {
		if len(s.telemetry) >= wsTelemetryLimit || s.telemetryBytes+len(q.body) > wsTelemetryBytes || len(q.body) > wsBatchBytes-256 {
			s.needsResync = true
		} else {
			s.telemetry = append(s.telemetry, q)
			s.telemetryBytes += len(q.body)
		}
	} else {
		if q.key != "" {
			for i, old := range s.state {
				if old.key == q.key {
					if old.version > q.version {
						s.mu.Unlock()
						return
					}
					s.state[i] = q
					s.mu.Unlock()
					s.signal()
					return
				}
			}
		}
		if len(s.state) >= wsControlLimit || len(q.body) > wsBatchBytes {
			s.closed = true
			s.mu.Unlock()
			if c.Conn != nil {
				_ = c.Conn.Close()
			}
			return
		}
		s.state = append(s.state, q)
	}
	s.mu.Unlock()
	s.signal()
}
func (c *Client) enqueueV2(message []byte) {
	var event wsEvent
	if json.Unmarshal(message, &event) != nil || !wsKnownEvent(event.Type) {
		return
	}
	if wsMandatory(event.Type) {
		c.queueV2(queuedWS{body: message, key: event.Type + ":" + event.field("id"), mandatory: true}, false)
		return
	}
	s := c.v2
	s.mu.Lock()
	wants := func(topic string) bool {
		for _, d := range s.subscriptions {
			if d.Topic == topic && (d.Scope.Authorized || d.Scope.Student != "" || d.device == event.field("device_id")) {
				return true
			}
		}
		return false
	}
	raw := wants(event.Type)
	var statistics []resolvedSubscription
	if event.Type == "dns_log" {
		for _, descriptor := range s.subscriptions {
			if descriptor.Topic == "dns_statistics" && (descriptor.Scope.Authorized || descriptor.student != "" || descriptor.device == event.field("device_id")) {
				statistics = append(statistics, descriptor)
			}
		}
	}
	s.mu.Unlock()
	if raw {
		var version uint64
		_ = json.Unmarshal(event.Data["version"], &version)
		c.queueV2(queuedWS{body: message, version: version, key: event.Type + ":" + event.field("device_id") + ":" + event.field("operation_id")}, event.Type == "dns_log" || event.Type == "browsing_activity")
	}
	for _, descriptor := range statistics {
		// This is a scope invalidation, with no row/device information. Student
		// hints may conservatively over-invalidate; delivery reauthorizes the
		// current student scope without caching its device membership.
		c.queueV2(queuedWS{body: MustMarshal(map[string]any{"type": "dns_statistics", "data": map[string]any{}}), key: "dns_statistics:" + string(MustMarshal(descriptor.Scope)), statistics: &descriptor}, false)
	}
}

// The ownership gate remains held through WriteMessage. A batch authorizes all
// canonical device IDs with one query, then projects public references in one
// further set-based lookup. No array bypasses the individual-event policy.
func (c *Client) writeV2(items []queuedWS, batch bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	teacher, err := uuid.Parse(c.TeacherID)
	if err != nil {
		return err
	}
	ctx, release, err := acquireTeacherOwnership(ctx, teacher)
	if err != nil {
		return err
	}
	defer release()
	s := c.v2
	s.delivery.RLock()
	defer s.delivery.RUnlock()
	s.mu.Lock()
	generation, subscriptions := s.generation, s.subscriptions
	s.mu.Unlock()
	var deviceIDs []uuid.UUID
	var studentIDs []uuid.UUID
	events := make([]wsEvent, len(items))
	for i, q := range items {
		if q.statistics != nil {
			if id, e := uuid.Parse(q.statistics.device); e == nil {
				deviceIDs = append(deviceIDs, id)
			}
			if id, e := uuid.Parse(q.statistics.student); e == nil {
				studentIDs = append(studentIDs, id)
			}
		}
		_ = json.Unmarshal(q.body, &events[i])
		if id, e := uuid.Parse(events[i].field("device_id")); e == nil {
			deviceIDs = append(deviceIDs, id)
		}
	}
	// Check active account even for device-less protocol frames. Actor revocation
	// is also checked by the existing heartbeat; effective target is checked here.
	var active bool
	if err = dbForContext(ctx).QueryRow(ctx, `SELECT is_active AND role IN ('teacher','dev') FROM users WHERE id=$1`, teacher).Scan(&active); err != nil || !active {
		return fmt.Errorf("account unavailable")
	}
	students := map[string]string{}
	authorizedStudents := map[string]bool{}
	if len(studentIDs) > 0 {
		rows, e := dbForContext(ctx).Query(ctx, `SELECT id FROM users WHERE id=ANY($1::uuid[]) AND role='student' AND ($3 OR created_by=$2)`, studentIDs, teacher, c.realDev)
		if e != nil {
			return e
		}
		for rows.Next() {
			var id uuid.UUID
			if e = rows.Scan(&id); e != nil {
				rows.Close()
				return e
			}
			authorizedStudents[id.String()] = true
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return e
		}
	}
	if len(deviceIDs) > 0 {
		rows, e := dbForContext(ctx).Query(ctx, `SELECT d.id,d.student_id FROM devices d JOIN users s ON s.id=d.student_id WHERE d.id=ANY($1::uuid[]) AND ($3 OR s.created_by=$2)`, deviceIDs, teacher, c.realDev)
		if e != nil {
			return e
		}
		for rows.Next() {
			var d, st uuid.UUID
			if e = rows.Scan(&d, &st); e != nil {
				rows.Close()
				return e
			}
			students[d.String()] = st.String()
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return e
		}
	}
	var data []map[string]json.RawMessage
	var single []byte
	for i, q := range items {
		event := events[i]
		if q.control {
			single = q.body
			continue
		}
		if !q.mandatory && q.generation != generation {
			continue
		}
		if q.statistics != nil {
			d := *q.statistics
			installed := false
			for _, current := range subscriptions {
				if current == d {
					installed = true
					break
				}
			}
			_, ownedDevice := students[d.device]
			if installed && (d.Scope.Authorized || ownedDevice || authorizedStudents[d.student]) {
				single = MustMarshal(map[string]any{"type": "resource_invalidated", "data": map[string]any{"resource": "dns_statistics", "scope": d.Scope}, "generation": generation})
			}
			continue
		}
		if wsMandatory(event.Type) {
			if websocketMessageOwned(ctx, teacher, q.body) {
				single = q.body
			}
			continue
		}
		device := event.field("device_id")
		student, owned := students[device]
		if !owned {
			continue
		}
		matched := false
		for _, d := range subscriptions {
			if d.Topic == event.Type && (d.Scope.Authorized || d.device == device || d.student == student) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		if batch {
			data = append(data, event.Data)
		} else if event.Type == "dns_statistics" || event.Type == "screen_time_result" {
			single = MustMarshal(map[string]any{"type": "resource_invalidated", "data": map[string]any{"resource": event.Type, "device_id": device}, "generation": generation})
		} else {
			single = MustMarshal(map[string]any{"type": event.Type, "data": event.Data, "generation": generation})
		}
	}
	if batch && len(data) > 0 {
		single = MustMarshal(map[string]any{"type": "dns_logs_batch", "data": data, "generation": generation})
	}
	if len(single) == 0 {
		return nil
	}
	if !c.realDev {
		single, err = panelDeviceResponse(ctx, single)
		if err != nil {
			return err
		}
	}
	if len(single) > wsBatchBytes {
		s.mu.Lock()
		s.needsResync = true
		s.mu.Unlock()
		return nil
	}
	_ = c.Conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	// Overflow may occur after dequeue but before the ownership gate is acquired.
	// The marker must still precede this telemetry on the sole ordinary writer.
	s.mu.Lock()
	resync := batch && s.needsResync
	if resync {
		s.needsResync = false
	}
	s.mu.Unlock()
	if resync {
		marker := MustMarshal(map[string]any{"type": "resync_required", "data": map[string]any{"reason": "telemetry_overflow"}})
		if err := c.Conn.WriteMessage(websocket.TextMessage, marker); err != nil {
			return err
		}
	}
	return c.Conn.WriteMessage(websocket.TextMessage, single)
}
func (c *Client) writePumpV2() {
	defer func() { _ = c.Conn.Close() }()
	ticker := time.NewTicker(wsBatchWindow)
	defer ticker.Stop()
	for {
		flush := false
		select {
		case <-c.v2.wake:
		case <-ticker.C:
			flush = true
		case <-c.done:
			return
		}
		for {
			s := c.v2
			s.mu.Lock()
			if s.closed {
				s.mu.Unlock()
				return
			}
			var items []queuedWS
			batch := false
			eligible := -1
			for i, q := range s.state {
				if q.statistics == nil || time.Since(s.statisticsSent[q.key]) >= time.Second {
					eligible = i
					break
				}
			}
			if eligible >= 0 {
				q := s.state[eligible]
				items = []queuedWS{q}
				copy(s.state[eligible:], s.state[eligible+1:])
				s.state[len(s.state)-1] = queuedWS{}
				s.state = s.state[:len(s.state)-1]
				if q.statistics != nil {
					if s.statisticsSent == nil {
						s.statisticsSent = make(map[string]time.Time)
					}
					s.statisticsSent[q.key] = time.Now()
				}
			} else if s.needsResync {
				s.needsResync = false
				items = []queuedWS{{body: MustMarshal(map[string]any{"type": "resync_required", "data": map[string]any{"reason": "telemetry_overflow"}}), control: true}}
			} else if len(s.telemetry) > 0 && (flush || len(s.telemetry) >= wsBatchLimit || s.telemetryBytes >= wsBatchBytes-256) {
				batch = true
				size := 256
				n := 0
				for n < len(s.telemetry) && n < wsBatchLimit {
					q := s.telemetry[n]
					var e wsEvent
					_ = json.Unmarshal(q.body, &e)
					if e.Type != "dns_log" {
						if n == 0 {
							n = 1
							batch = false
						}
						break
					}
					if size+len(q.body) > wsBatchBytes-256 {
						break
					}
					size += len(q.body)
					n++
				}
				if n > 0 {
					// A timer flush covers the rows already queued for this batch.
					// Rows arriving during its protected write start the next window;
					// otherwise a sustained stream degenerates into tiny DB/network
					// writes until the producer happens to leave an empty queue.
					if batch {
						flush = false
					}
					items = append(items, s.telemetry[:n]...)
					for _, q := range items {
						s.telemetryBytes -= len(q.body)
					}
					copy(s.telemetry, s.telemetry[n:])
					clear(s.telemetry[len(s.telemetry)-n:])
					s.telemetry = s.telemetry[:len(s.telemetry)-n]
				}
			}
			s.mu.Unlock()
			if len(items) == 0 {
				break
			}
			if err := c.writeV2(items, batch); err != nil {
				return
			}
		}
	}
}
