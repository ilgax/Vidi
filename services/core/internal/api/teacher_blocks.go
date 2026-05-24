package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"core/internal/db"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type blockResponse struct {
	ID        string    `json:"id"`
	Domain    string    `json:"domain"`
	StudentID *string   `json:"student_id"`
	CreatedBy string    `json:"created_by"`
	Active    bool      `json:"active"`
	CreatedAt time.Time `json:"created_at"`
}

type blockCreateRequest struct {
	Domain    string     `json:"domain"`
	StudentID *uuid.UUID `json:"student_id"`
}

// ── GET /api/teacher/blocks ───────────────────────────────────────────────────

func HandleTeacherListBlocks(w http.ResponseWriter, r *http.Request) {
	t := teacherFromCtx(r.Context())

	var rows pgxRows
	var err error
	if t.Role == "dev" {
		rows, err = db.Pool.Query(r.Context(),
			`SELECT id, domain, student_id, created_by, active, created_at
			 FROM   block_rules
			 WHERE  active = true`)
	} else {
		rows, err = db.Pool.Query(r.Context(),
			`SELECT id, domain, student_id, created_by, active, created_at
			 FROM   block_rules
			 WHERE  active = true AND created_by = $1`,
			t.ID)
	}
	if err != nil {
		slog.Error("list blocks: query failed", "err", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	blocks := make([]blockResponse, 0)
	for rows.Next() {
		var b blockResponse
		var id, createdBy uuid.UUID
		var studentID *uuid.UUID
		if err := rows.Scan(&id, &b.Domain, &studentID, &createdBy, &b.Active, &b.CreatedAt); err != nil {
			slog.Error("list blocks: scan failed", "err", err)
			http.Error(w, "internal server error", http.StatusInternalServerError)
			return
		}
		b.ID = id.String()
		b.CreatedBy = createdBy.String()
		if studentID != nil {
			s := studentID.String()
			b.StudentID = &s
		}
		blocks = append(blocks, b)
	}
	writeJSON(w, http.StatusOK, blocks)
}

// ── POST /api/teacher/blocks ──────────────────────────────────────────────────

func HandleTeacherCreateBlock(w http.ResponseWriter, r *http.Request) {
	t := teacherFromCtx(r.Context())

	var body blockCreateRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Domain == "" {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}

	// If scoped to a specific student, verify ownership.
	if body.StudentID != nil {
		owned, err := studentOwned(r.Context(), db.Pool, *body.StudentID, t)
		if err != nil || !owned {
			http.Error(w, "student not found or forbidden", http.StatusForbidden)
			return
		}
	}

	blockID := uuid.New()
	now := time.Now().UTC()
	if _, err := db.Pool.Exec(r.Context(),
		`INSERT INTO block_rules (id, domain, student_id, created_by, active, created_at)
		 VALUES ($1, $2, $3, $4, true, $5)`,
		blockID, body.Domain, body.StudentID, t.ID, now,
	); err != nil {
		slog.Error("create block: insert failed", "err", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	resp := blockResponse{
		ID:        blockID.String(),
		Domain:    body.Domain,
		CreatedBy: t.ID.String(),
		Active:    true,
		CreatedAt: now,
	}
	if body.StudentID != nil {
		s := body.StudentID.String()
		resp.StudentID = &s
	}
	writeJSON(w, http.StatusCreated, resp)
}

// ── DELETE /api/teacher/blocks/{id} ──────────────────────────────────────────

func HandleTeacherDeleteBlock(w http.ResponseWriter, r *http.Request) {
	t := teacherFromCtx(r.Context())
	blockID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "invalid block id", http.StatusBadRequest)
		return
	}

	var createdBy uuid.UUID
	if err := db.Pool.QueryRow(r.Context(),
		`SELECT created_by FROM block_rules WHERE id = $1 AND active = true`, blockID,
	).Scan(&createdBy); err != nil {
		http.Error(w, "block rule not found", http.StatusNotFound)
		return
	}

	if t.Role != "dev" && createdBy != t.ID {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	if _, err := db.Pool.Exec(r.Context(),
		`DELETE FROM block_rules WHERE id = $1`, blockID,
	); err != nil {
		slog.Error("delete block: exec failed", "block_id", blockID, "err", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{})
}

// ── studentOwned ──────────────────────────────────────────────────────────────

// pgxRows is a local alias so the blocks and alerts files can reference
// pgx.Rows without importing the package in every handler file.
type pgxRows = pgx.Rows

// studentOwned returns true when the teacher (or dev) owns the student account.
func studentOwned(ctx context.Context, pool db.DB, studentID uuid.UUID, t teacherCtx) (bool, error) {
	if t.Role == "dev" {
		return true, nil
	}
	var createdBy uuid.UUID
	err := pool.QueryRow(ctx,
		`SELECT created_by FROM users WHERE id = $1 AND role = 'student' AND is_active = true`,
		studentID,
	).Scan(&createdBy)
	if err != nil {
		return false, err
	}
	return createdBy == t.ID, nil
}
