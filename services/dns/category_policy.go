package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const dnsPolicyNotifyChannel = "vidi_dns_policy_changed"

const privateRelayBlockReason = "private_relay"

type domainRule struct {
	action       string
	studentScope bool
	developer    bool
}

type devicePolicy struct {
	rules      map[string]domainRule
	categories map[string]bool
}

type policySnapshot struct {
	devices map[string]devicePolicy
}

type policyDecision struct {
	blocked    bool
	reason     string
	categories []string
}

// hasTeacherBlockMetadata reports whether Core may persist this decision as a
// teacher-policy reason. Private Relay bootstrap blocks are system safeguards:
// their DNS events are still logged for attempt detection, but never as manual
// or category policy metadata.
func (decision policyDecision) hasTeacherBlockMetadata() bool {
	return decision.reason != privateRelayBlockReason
}

var (
	policyMu     sync.RWMutex
	activePolicy = &policySnapshot{devices: make(map[string]devicePolicy)}
	categoryDB   *categoryIndex
)

type policyRows interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
	Close()
}

type policyQuery func(context.Context, string, ...any) (policyRows, error)

const domainRulesPolicyQuery = `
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

const categoryPolicyQuery = `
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

// Direct developer overrides win over teacher overrides for the same student
// and policy key. Teacher-wide defaults retain their existing ownership scope.
// Queries put the newest row first, with the row ID as a stable tie-breaker,
// so equal-priority records never prevent a complete policy refresh.
func studentPolicyPriority(studentScope, developer bool) int {
	if !studentScope {
		return 0
	}
	if developer {
		return 2
	}
	return 1
}

func refreshPolicy() bool {
	if dbPool == nil {
		slog.Error("policy: no database pool")
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	tx, err := dbPool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		slog.Error("policy: transaction start failed", "err", err)
		return false
	}
	defer func() { _ = tx.Rollback(ctx) }()
	next, ok := queryPolicySnapshot(ctx, func(ctx context.Context, sql string, args ...any) (policyRows, error) {
		return tx.Query(ctx, sql, args...)
	})
	if !ok {
		return false
	}
	if err := tx.Commit(ctx); err != nil {
		slog.Error("policy: transaction commit failed", "err", err)
		return false
	}
	installPolicySnapshot(next)
	return true
}

func replacePolicySnapshot(ruleRows, categoryRows policyRows) bool {
	next := &policySnapshot{devices: make(map[string]devicePolicy)}
	if !loadDomainRules(next, ruleRows) {
		categoryRows.Close()
		return false
	}
	if !loadCategoryPolicies(next, categoryRows) {
		return false
	}
	installPolicySnapshot(next)
	return true
}

func queryPolicySnapshot(ctx context.Context, query policyQuery) (*policySnapshot, bool) {
	next := &policySnapshot{devices: make(map[string]devicePolicy)}
	rules, err := query(ctx, domainRulesPolicyQuery)
	if err != nil {
		slog.Error("policy: domain-rule query failed", "err", err)
		return nil, false
	}
	if !loadDomainRules(next, rules) {
		return nil, false
	}
	categories, err := query(ctx, categoryPolicyQuery)
	if err != nil {
		slog.Error("policy: category query failed", "err", err)
		return nil, false
	}
	if !loadCategoryPolicies(next, categories) {
		return nil, false
	}
	return next, true
}

func loadDomainRules(next *policySnapshot, ruleRows policyRows) bool {
	for ruleRows.Next() {
		var deviceID, domain, action string
		var studentScope, developer bool
		if err := ruleRows.Scan(&deviceID, &domain, &action, &studentScope, &developer); err != nil {
			ruleRows.Close()
			return false
		}
		normalized, ok := normalizeDNSName(domain)
		if !ok || (action != "allow" && action != "block") {
			ruleRows.Close()
			return false
		}
		policy := ensureDevicePolicy(next, deviceID)
		current, exists := policy.rules[normalized]
		if exists && studentPolicyPriority(current.studentScope, current.developer) >= studentPolicyPriority(studentScope, developer) {
			continue
		}
		policy.rules[normalized] = domainRule{action: action, studentScope: studentScope, developer: developer}
		next.devices[deviceID] = policy
	}
	ruleErr := ruleRows.Err()
	ruleRows.Close()
	return ruleErr == nil
}

func loadCategoryPolicies(next *policySnapshot, categoryRows policyRows) bool {
	type categoryValue struct {
		enabled      bool
		studentScope bool
		developer    bool
	}
	categoryValues := make(map[string]map[string]categoryValue)
	validCategories := make(map[string]struct{}, len(stableCategoryIDs))
	for _, category := range stableCategoryIDs {
		validCategories[category] = struct{}{}
	}
	for categoryRows.Next() {
		var deviceID, category string
		var enabled, studentScope, developer bool
		if err := categoryRows.Scan(&deviceID, &category, &enabled, &studentScope, &developer); err != nil {
			categoryRows.Close()
			return false
		}
		if _, ok := validCategories[category]; !ok {
			categoryRows.Close()
			return false
		}
		if categoryValues[deviceID] == nil {
			categoryValues[deviceID] = make(map[string]categoryValue)
		}
		current, exists := categoryValues[deviceID][category]
		if exists && studentPolicyPriority(current.studentScope, current.developer) >= studentPolicyPriority(studentScope, developer) {
			continue
		}
		categoryValues[deviceID][category] = categoryValue{enabled: enabled, studentScope: studentScope, developer: developer}
	}
	categoryErr := categoryRows.Err()
	categoryRows.Close()
	if categoryErr != nil {
		return false
	}
	for deviceID, values := range categoryValues {
		policy := ensureDevicePolicy(next, deviceID)
		for category, value := range values {
			policy.categories[category] = value.enabled
		}
		next.devices[deviceID] = policy
	}

	return true
}

func installPolicySnapshot(next *policySnapshot) {
	policyMu.Lock()
	activePolicy = next
	policyMu.Unlock()
	slog.Info("DNS policy refreshed", "devices", len(next.devices))
}

func ensureDevicePolicy(snapshot *policySnapshot, deviceID string) devicePolicy {
	policy, ok := snapshot.devices[deviceID]
	if !ok {
		policy = devicePolicy{rules: make(map[string]domainRule), categories: make(map[string]bool)}
	}
	return policy
}

func evaluatePolicy(deviceID, domain string) (policyDecision, error) {
	normalized, ok := normalizeDNSName(domain)
	if !ok {
		return policyDecision{}, nil
	}
	if isPrivateRelayBootstrapDomain(normalized) {
		return policyDecision{blocked: true, reason: privateRelayBlockReason}, nil
	}
	if categoryDB == nil {
		if isBlocked(deviceID, normalized) {
			return policyDecision{blocked: true, reason: "manual"}, nil
		}
		return policyDecision{}, nil
	}
	classified, err := categoryDB.matches(normalized)
	if err != nil {
		return policyDecision{}, err
	}

	policyMu.RLock()
	device := activePolicy.devices[deviceID]
	policyMu.RUnlock()
	for _, suffix := range domainSuffixes(normalized) {
		if rule, exists := device.rules[suffix]; exists {
			if rule.action == "allow" {
				return policyDecision{}, nil
			}
			return policyDecision{blocked: true, reason: "manual", categories: classified}, nil
		}
	}

	effective := make([]string, 0, len(classified))
	for _, category := range classified {
		if device.categories[category] {
			effective = append(effective, category)
		}
	}
	if len(effective) > 0 {
		sort.Strings(effective)
		return policyDecision{blocked: true, reason: "category", categories: classified}, nil
	}
	if isBlocked(deviceID, normalized) {
		return policyDecision{blocked: true, reason: "manual"}, nil
	}
	return policyDecision{}, nil
}

func isPrivateRelayBootstrapDomain(domain string) bool {
	switch domain {
	case "mask.icloud.com", "mask-h2.icloud.com":
		return true
	default:
		return false
	}
}

func startPolicyListener(ctx context.Context) {
	go runPolicyListener(ctx, openPolicyNotification, refreshPolicy, time.Second)
}

func waitPolicyRetry(ctx context.Context, delay time.Duration) {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

type policyNotificationConnection interface {
	Listen(context.Context) error
	Wait(context.Context) error
	Close()
}

type pgPolicyNotificationConnection struct {
	connection *pgxpool.Conn
}

func (connection *pgPolicyNotificationConnection) Listen(ctx context.Context) error {
	_, err := connection.connection.Exec(ctx, "LISTEN "+dnsPolicyNotifyChannel)
	return err
}

func (connection *pgPolicyNotificationConnection) Wait(ctx context.Context) error {
	_, err := connection.connection.Conn().WaitForNotification(ctx)
	return err
}

func (connection *pgPolicyNotificationConnection) Close() {
	connection.connection.Release()
}

func openPolicyNotification(ctx context.Context) (policyNotificationConnection, error) {
	if dbPool == nil {
		return nil, errors.New("policy database pool is unavailable")
	}
	connection, err := dbPool.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	return &pgPolicyNotificationConnection{connection: connection}, nil
}

func runPolicyListener(
	ctx context.Context,
	open func(context.Context) (policyNotificationConnection, error),
	refresh func() bool,
	retryDelay time.Duration,
) {
	backoff := retryDelay
	for ctx.Err() == nil {
		connection, err := open(ctx)
		if err != nil {
			waitPolicyRetry(ctx, backoff)
			backoff = min(backoff*2, time.Minute)
			continue
		}
		if err := connection.Listen(ctx); err != nil {
			connection.Close()
			waitPolicyRetry(ctx, backoff)
			backoff = min(backoff*2, time.Minute)
			continue
		}
		backoff = retryDelay
		for ctx.Err() == nil {
			waitCtx, cancel := context.WithTimeout(ctx, time.Minute)
			err := connection.Wait(waitCtx)
			cancel()
			if err != nil {
				if errors.Is(err, context.DeadlineExceeded) {
					if !refresh() {
						slog.Error("policy: periodic notification recovery refresh failed; retaining last valid snapshot")
					}
					continue
				}
				break
			}
			if !refresh() {
				slog.Error("policy: notification refresh failed; retaining last valid snapshot")
			}
		}
		connection.Close()
	}
}

func validatePolicyDecision(decision policyDecision) error {
	if !decision.blocked && (decision.reason != "" || len(decision.categories) > 0) {
		return errors.New("unblocked decisions cannot carry block metadata")
	}
	if decision.reason != "" && decision.reason != "manual" && decision.reason != "category" && decision.reason != privateRelayBlockReason {
		return fmt.Errorf("invalid block reason %q", decision.reason)
	}
	if decision.reason == "category" && len(decision.categories) == 0 {
		return errors.New("category decisions require categories")
	}
	if decision.reason == privateRelayBlockReason && len(decision.categories) > 0 {
		return errors.New("private relay decisions cannot carry categories")
	}
	for _, category := range decision.categories {
		if !containsCategory(stableCategoryIDs, category) {
			return fmt.Errorf("invalid category %q", category)
		}
	}
	return nil
}

func containsCategory(categories []string, value string) bool {
	for _, category := range categories {
		if strings.EqualFold(category, value) {
			return true
		}
	}
	return false
}
