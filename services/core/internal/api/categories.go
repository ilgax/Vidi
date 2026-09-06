package api

import (
	"net/http"
	"strings"

	"core/internal/db"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

type categoryDefinition struct {
	ID    string `json:"id"`
	Group string `json:"group"`
}

type categoryDataset struct {
	Version     string `json:"version"`
	Revision    string `json:"revision"`
	URL         string `json:"url"`
	SHA256      string `json:"sha256"`
	DomainCount int    `json:"domain_count"`
	License     string `json:"license"`
}

type categoryResponse struct {
	ID            string          `json:"id"`
	Group         string          `json:"group"`
	GlobalMode    string          `json:"global_mode"`
	StudentMode   string          `json:"student_mode"`
	EffectiveMode string          `json:"effective_mode"`
	DeveloperMode string          `json:"developer_mode,omitempty"`
	Dataset       categoryDataset `json:"dataset"`
}

type categoryPolicyRequest struct {
	StudentID *uuid.UUID `json:"student_id"`
	Mode      string     `json:"mode"`
}

var categoryCatalog = []categoryDefinition{
	{ID: "abuse", Group: "Security"},
	{ID: "crypto", Group: "Security"},
	{ID: "fraud", Group: "Security"},
	{ID: "malware", Group: "Security"},
	{ID: "phishing", Group: "Security"},
	{ID: "ransomware", Group: "Security"},
	{ID: "redirect", Group: "Security"},
	{ID: "scam", Group: "Security"},
	{ID: "drugs", Group: "Content"},
	{ID: "gambling", Group: "Content"},
	{ID: "piracy", Group: "Content"},
	{ID: "porn", Group: "Content"},
	{ID: "torrent", Group: "Content"},
	{ID: "facebook", Group: "Social"},
	{ID: "tiktok", Group: "Social"},
	{ID: "twitter", Group: "Social"},
	{ID: "ads", Group: "Privacy"},
	{ID: "tracking", Group: "Privacy"},
}

// categoryDatasetMetadata is the compile-time integration point for the
// pinned DNS manifest produced by the later feed/image work. Core never reads
// mutable runtime policy data to manufacture this metadata.
func categoryDatasetMetadata(id string) categoryDataset {
	return pinnedCategoryDatasetMetadata(id)
}

func categoryExists(id string) (categoryDefinition, bool) {
	for _, definition := range categoryCatalog {
		if definition.ID == id {
			return definition, true
		}
	}
	return categoryDefinition{}, false
}

func HandleTeacherListCategories(w http.ResponseWriter, r *http.Request) {
	t := teacherFromCtx(r.Context())
	studentID, err := parseOptionalStudentID(r.URL.Query().Get("student_id"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if studentID != nil {
		owned, ownershipErr := studentOwned(r.Context(), db.Pool, *studentID, t)
		if ownershipErr != nil {
			http.Error(w, "student not found", http.StatusNotFound)
			return
		}
		if !owned {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
	}

	query := `SELECT cp.category, cp.student_id, cp.enabled,
		(cp.created_by = $1) AS own_rule, COALESCE(creator.role = 'dev', false) AS developer
		FROM category_policies cp
		LEFT JOIN users creator ON creator.id = cp.created_by`
	args := []any{t.ID}
	if studentID != nil {
		// A student's inherited defaults belong to their owner, even when a dev
		// views them. Keep the caller's editable rule separate from enforcement.
		query += ` WHERE cp.student_id = $2 OR (cp.student_id IS NULL AND
			cp.created_by = (SELECT created_by FROM users WHERE id = $2))`
		args = append(args, *studentID)
	} else {
		query += " WHERE cp.created_by = $1 AND cp.student_id IS NULL"
	}
	query += " ORDER BY cp.updated_at DESC, cp.id DESC"
	rows, err := db.Pool.Query(r.Context(), query, args...)
	if err != nil {
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	global := make(map[string]bool)
	student := make(map[string]bool)
	teacherOverrides := make(map[string]bool)
	developerOverrides := make(map[string]bool)
	for rows.Next() {
		var category string
		var scope *uuid.UUID
		var enabled, ownRule, developer bool
		if err := rows.Scan(&category, &scope, &enabled, &ownRule, &developer); err != nil {
			http.Error(w, "internal server error", http.StatusInternalServerError)
			return
		}
		if scope == nil {
			global[category] = enabled
		} else if studentID != nil && *scope == *studentID {
			if ownRule {
				student[category] = enabled
			}
			overrides := teacherOverrides
			if developer {
				overrides = developerOverrides
			}
			// Match DNS: developer beats teacher, then newest update and row ID
			// decide among records at the same authority level.
			if _, exists := overrides[category]; !exists {
				overrides[category] = enabled
			}
		}
	}
	if err := rows.Err(); err != nil {
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	response := make([]categoryResponse, 0, len(categoryCatalog))
	for _, definition := range categoryCatalog {
		globalMode := categoryMode(global[definition.ID])
		studentMode := "inherit"
		effectiveMode := globalMode
		developerMode := ""
		if studentID != nil {
			if enabled, ok := student[definition.ID]; ok {
				studentMode = categoryMode(enabled)
			}
			if enabled, ok := teacherOverrides[definition.ID]; ok {
				effectiveMode = categoryMode(enabled)
			}
			if enabled, ok := developerOverrides[definition.ID]; ok {
				developerMode = categoryMode(enabled)
				effectiveMode = developerMode
			}
		}
		response = append(response, categoryResponse{
			ID:            definition.ID,
			Group:         definition.Group,
			GlobalMode:    globalMode,
			StudentMode:   studentMode,
			EffectiveMode: effectiveMode,
			DeveloperMode: developerMode,
			Dataset:       categoryDatasetMetadata(definition.ID),
		})
	}
	writeJSON(w, http.StatusOK, response)
}

func categoryMode(enabled bool) string {
	if enabled {
		return "on"
	}
	return "off"
}

func HandleTeacherUpdateCategory(w http.ResponseWriter, r *http.Request) {
	t := teacherFromCtx(r.Context())
	limitBody(w, r, policyBodyLimit)
	category := strings.ToLower(strings.TrimSpace(chi.URLParam(r, "category")))
	if _, ok := categoryExists(category); !ok {
		http.Error(w, "unknown category", http.StatusBadRequest)
		return
	}
	var body categoryPolicyRequest
	if err := decodeSingleJSON(r, &body); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	body.Mode = strings.ToLower(strings.TrimSpace(body.Mode))
	if body.StudentID == nil {
		if body.Mode != "on" && body.Mode != "off" {
			http.Error(w, "global mode must be on or off", http.StatusBadRequest)
			return
		}
	} else {
		owned, err := studentOwned(r.Context(), db.Pool, *body.StudentID, t)
		if err != nil {
			http.Error(w, "student not found", http.StatusNotFound)
			return
		}
		if !owned {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if body.Mode != "inherit" && body.Mode != "on" && body.Mode != "off" {
			http.Error(w, "student mode must be inherit, on, or off", http.StatusBadRequest)
			return
		}
	}

	err := withDBTransaction(r.Context(), func(executor sqlExecutor) error {
		if body.Mode == "inherit" {
			_, err := executor.Exec(r.Context(),
				`DELETE FROM category_policies
				 WHERE created_by = $1 AND category = $2 AND student_id = $3`,
				t.ID, category, *body.StudentID,
			)
			return err
		}
		query := `INSERT INTO category_policies
			(category, created_by, student_id, enabled, created_at, updated_at)
			VALUES ($1, $2, $3, $4, now(), now())`
		if body.StudentID == nil {
			query += ` ON CONFLICT (created_by, category) WHERE student_id IS NULL
				DO UPDATE SET enabled = EXCLUDED.enabled, updated_at = now()`
		} else {
			query += ` ON CONFLICT (created_by, student_id, category) WHERE student_id IS NOT NULL
				DO UPDATE SET enabled = EXCLUDED.enabled, updated_at = now()`
		}
		_, err := executor.Exec(r.Context(), query,
			category, t.ID, body.StudentID, body.Mode == "on")
		return err
	})
	if err != nil {
		http.Error(w, "policy update unavailable", http.StatusInternalServerError)
		return
	}
	notifyDNSPolicyChanged(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"category":   category,
		"student_id": body.StudentID,
		"mode":       body.Mode,
	})
}
