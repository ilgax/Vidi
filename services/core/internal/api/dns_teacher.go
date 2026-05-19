package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"time"

	"core/internal/db"
)

var teacherApiKey = os.Getenv("TEACHER_API_KEY")

func requireTeacherKey(w http.ResponseWriter, r *http.Request) bool {
	if teacherApiKey != "" && r.Header.Get("X-Teacher-Key") != teacherApiKey {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return false
	}
	return true
}

// ── DNS Logs (cursor-paginated) ───────────────────────────────────────────────

type DnsLogEntry struct {
	ID        int       `json:"id"`
	DeviceID  string    `json:"device_id"`
	Domain    string    `json:"domain"`
	QueriedAt time.Time `json:"queried_at"`
	Blocked   bool      `json:"blocked"`
}

type DnsLogPage struct {
	Items      []DnsLogEntry `json:"items"`
	NextCursor *int          `json:"next_cursor"`
}

func HandleTeacherDnsLogs(w http.ResponseWriter, r *http.Request) {
	if !requireTeacherKey(w, r) {
		return
	}

	teacherID := r.URL.Query().Get("teacher_id")
	if teacherID == "" {
		http.Error(w, "missing teacher_id", http.StatusBadRequest)
		return
	}

	q := r.URL.Query()
	deviceID := q.Get("device_id")
	domain := q.Get("domain")
	since := q.Get("since")
	until := q.Get("until")
	limitStr := q.Get("limit")
	beforeStr := q.Get("before")
	studentID := q.Get("student_id")

	limit := 100
	if limitStr != "" {
		if v, err := strconv.Atoi(limitStr); err == nil && v >= 1 && v <= 500 {
			limit = v
		}
	}

	// Build query dynamically
	args := []interface{}{teacherID}
	argIdx := 2
	query := `SELECT dl.id, dl.device_id::text, dl.domain, dl.queried_at, dl.blocked
		FROM dns_logs dl
		JOIN devices d ON d.id = dl.device_id
		JOIN users u ON u.id = d.student_id
		WHERE u.created_by = $1`

	if studentID != "" {
		query += ` AND d.student_id = $` + strconv.Itoa(argIdx)
		args = append(args, studentID)
		argIdx++
	}
	if deviceID != "" {
		query += ` AND dl.device_id = $` + strconv.Itoa(argIdx)
		args = append(args, deviceID)
		argIdx++
	}
	if domain != "" {
		query += ` AND dl.domain ILIKE '%' || $` + strconv.Itoa(argIdx) + ` || '%'`
		args = append(args, domain)
		argIdx++
	}
	if since != "" {
		query += ` AND dl.queried_at >= $` + strconv.Itoa(argIdx)
		args = append(args, since)
		argIdx++
	}
	if until != "" {
		query += ` AND dl.queried_at <= $` + strconv.Itoa(argIdx)
		args = append(args, until)
		argIdx++
	}
	if beforeStr != "" {
		query += ` AND dl.id < $` + strconv.Itoa(argIdx)
		args = append(args, beforeStr)
		argIdx++
	}

	query += ` ORDER BY dl.id DESC LIMIT $` + strconv.Itoa(argIdx)
	args = append(args, limit)

	rows, err := db.Pool.Query(r.Context(), query, args...)
	if err != nil {
		slog.Error("dns-logs query failed", "err", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	var items []DnsLogEntry
	for rows.Next() {
		var e DnsLogEntry
		if err := rows.Scan(&e.ID, &e.DeviceID, &e.Domain, &e.QueriedAt, &e.Blocked); err != nil {
			continue
		}
		items = append(items, e)
	}

	var nextCursor *int
	if len(items) == limit && len(items) > 0 {
		lastID := items[len(items)-1].ID
		nextCursor = &lastID
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"data": DnsLogPage{Items: items, NextCursor: nextCursor},
	})
}

// ── DNS Stats ─────────────────────────────────────────────────────────────────

type DomainStat struct {
	Domain       string `json:"domain"`
	Count        int    `json:"count"`
	BlockedCount int    `json:"blocked_count"`
}

type DnsStats struct {
	Total      int          `json:"total"`
	Blocked    int          `json:"blocked"`
	TopDomains []DomainStat `json:"top_domains"`
}

func HandleTeacherDnsStats(w http.ResponseWriter, r *http.Request) {
	if !requireTeacherKey(w, r) {
		return
	}

	teacherID := r.URL.Query().Get("teacher_id")
	if teacherID == "" {
		http.Error(w, "missing teacher_id", http.StatusBadRequest)
		return
	}

	q := r.URL.Query()
	deviceID := q.Get("device_id")
	studentID := q.Get("student_id")
	since := q.Get("since")
	until := q.Get("until")
	topNStr := q.Get("top_n")

	topN := 10
	if topNStr != "" {
		if v, err := strconv.Atoi(topNStr); err == nil && v >= 1 && v <= 50 {
			topN = v
		}
	}

	// Build base WHERE clause
	baseWhere := ` WHERE u.created_by = $1`
	args := []interface{}{teacherID}
	argIdx := 2

	if studentID != "" {
		baseWhere += ` AND d.student_id = $` + strconv.Itoa(argIdx)
		args = append(args, studentID)
		argIdx++
	}
	if deviceID != "" {
		baseWhere += ` AND dl.device_id = $` + strconv.Itoa(argIdx)
		args = append(args, deviceID)
		argIdx++
	}
	if since != "" {
		baseWhere += ` AND dl.queried_at >= $` + strconv.Itoa(argIdx)
		args = append(args, since)
		argIdx++
	}
	if until != "" {
		baseWhere += ` AND dl.queried_at <= $` + strconv.Itoa(argIdx)
		args = append(args, until)
		argIdx++
	}

	fromJoin := ` FROM dns_logs dl
		JOIN devices d ON d.id = dl.device_id
		JOIN users u ON u.id = d.student_id`

	// Total + blocked counts
	var total, blocked int
	countQuery := `SELECT COUNT(*), COUNT(*) FILTER (WHERE dl.blocked)` + fromJoin + baseWhere
	err := db.Pool.QueryRow(r.Context(), countQuery, args...).Scan(&total, &blocked)
	if err != nil {
		slog.Error("dns-stats count query failed", "err", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	// Top N domains
	topQuery := `SELECT dl.domain, COUNT(*) AS cnt, COUNT(*) FILTER (WHERE dl.blocked) AS blocked_cnt` +
		fromJoin + baseWhere +
		` GROUP BY dl.domain ORDER BY cnt DESC LIMIT $` + strconv.Itoa(argIdx)

	topArgs := append(append([]interface{}{}, args...), topN)
	topRows, err := db.Pool.Query(r.Context(), topQuery, topArgs...)
	if err != nil {
		slog.Error("dns-stats top query failed", "err", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	defer topRows.Close()

	var topDomains []DomainStat
	for topRows.Next() {
		var s DomainStat
		if err := topRows.Scan(&s.Domain, &s.Count, &s.BlockedCount); err != nil {
			continue
		}
		topDomains = append(topDomains, s)
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"data": DnsStats{Total: total, Blocked: blocked, TopDomains: topDomains},
	})
}
