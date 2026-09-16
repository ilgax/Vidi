// Package policy is the canonical Vidi domain/category decision evaluator shared
// by DNS and Relay. Ownership/precedence are fixed by the shared snapshot queries.
package policy

import "strings"

const DomainRulesQuery = `
	SELECT d.id::text, br.domain, br.action, (br.student_id IS NOT NULL) AS student_scope,
	       COALESCE(creator.role = 'dev', false) AS developer
	FROM devices d
	JOIN users student ON student.id = d.student_id
	JOIN block_rules br
	  ON br.student_id = d.student_id
	  OR (br.student_id IS NULL AND br.created_by = student.created_by)
	LEFT JOIN users creator ON creator.id = br.created_by
	WHERE br.active = true AND d.removed_at IS NULL
	ORDER BY br.created_at DESC, br.id DESC`

const CategoryQuery = `
	SELECT d.id::text, cp.category, cp.enabled, (cp.student_id IS NOT NULL) AS student_scope,
	       COALESCE(creator.role = 'dev', false) AS developer
	FROM devices d
	JOIN users student ON student.id = d.student_id
	JOIN category_policies cp
	  ON cp.student_id = d.student_id
	  OR (cp.student_id IS NULL AND cp.created_by = student.created_by)
	LEFT JOIN users creator ON creator.id = cp.created_by
	WHERE d.removed_at IS NULL
	ORDER BY cp.updated_at DESC, cp.id DESC`

func Priority(studentScope, developer bool) int {
	if !studentScope {
		return 0
	}
	if developer {
		return 2
	}
	return 1
}

type Decision struct {
	Explicit   bool
	Blocked    bool
	Reason     string
	Categories []string
}

// Evaluate expects an authoritative normalized hostname, never a PTR-inferred name.
// Callers retain their validated immutable snapshot for the duration of the call.
func Evaluate(domain string, rule func(string) (string, bool), categoryEnabled func(string) bool, classified []string, fallbackBlocked bool) Decision {
	if domain == "mask.icloud.com" || domain == "mask-h2.icloud.com" {
		return Decision{Blocked: true, Reason: "private_relay"}
	}
	for suffix := domain; suffix != ""; {
		if action, ok := rule(suffix); ok {
			if action == "allow" {
				return Decision{Explicit: true}
			}
			return Decision{Explicit: true, Blocked: true, Reason: "manual", Categories: classified}
		}
		_, tail, found := strings.Cut(suffix, ".")
		if !found {
			break
		}
		suffix = tail
	}
	for _, category := range classified {
		if categoryEnabled(category) {
			return Decision{Blocked: true, Reason: "category", Categories: classified}
		}
	}
	if fallbackBlocked {
		return Decision{Blocked: true, Reason: "manual"}
	}
	return Decision{}
}
