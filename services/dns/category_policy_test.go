package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestPolicyQueriesApplyStudentOverridesByStudentAndKeepLegacyAllowsOut(t *testing.T) {
	if !strings.Contains(domainRulesPolicyQuery, "br.student_id = d.student_id") ||
		!strings.Contains(categoryPolicyQuery, "cp.student_id = d.student_id") {
		t.Fatal("student-scoped policy queries depend on creator instead of the selected student")
	}
	if !strings.Contains(domainRulesPolicyQuery, "br.student_id IS NULL AND br.created_by = student.created_by") ||
		!strings.Contains(categoryPolicyQuery, "cp.student_id IS NULL AND cp.created_by = student.created_by") {
		t.Fatal("teacher-wide policy queries are not restricted to the student's teacher")
	}
	if strings.Count(blockRefreshPolicyQuery, "br.action = 'block'") != 2 {
		t.Fatal("legacy block refresh can load an explicit allow rule as a block")
	}
}

func TestQueryPolicySnapshotConsumesRowsSequentially(t *testing.T) {
	rules := &fakePolicyRows{rows: []policyRow{{deviceID: "one", value: "example.com", third: "block", student: false}}}
	categories := &fakePolicyRows{rows: []policyRow{{deviceID: "one", value: "malware", third: true, student: false}}}
	calls := 0
	next, ok := queryPolicySnapshot(context.Background(), func(_ context.Context, query string, _ ...any) (policyRows, error) {
		calls++
		switch calls {
		case 1:
			if query != domainRulesPolicyQuery {
				return nil, errors.New("domain rules were not queried first")
			}
			return rules, nil
		case 2:
			if !rules.closed {
				return nil, errors.New("category query started while domain-rule rows were still open")
			}
			if query != categoryPolicyQuery {
				return nil, errors.New("category policies were not queried second")
			}
			return categories, nil
		default:
			return nil, errors.New("unexpected policy query")
		}
	})
	if !ok || calls != 2 {
		t.Fatalf("sequential snapshot build failed: ok=%v calls=%d", ok, calls)
	}
	if !categories.closed || next.devices["one"].rules["example.com"].action != "block" || !next.devices["one"].categories["malware"] {
		t.Fatal("sequential snapshot did not preserve both policy result sets")
	}
}

type policyRow struct {
	deviceID  string
	value     string
	third     any
	student   bool
	developer bool
}

type fakePolicyRows struct {
	rows   []policyRow
	index  int
	err    error
	closed bool
}

func (rows *fakePolicyRows) Next() bool { return rows.index < len(rows.rows) }
func (rows *fakePolicyRows) Err() error { return rows.err }
func (rows *fakePolicyRows) Close()     { rows.closed = true }
func (rows *fakePolicyRows) Scan(dest ...any) error {
	if len(dest) != 5 || rows.index >= len(rows.rows) {
		return errors.New("invalid scan")
	}
	row := rows.rows[rows.index]
	rows.index++
	*(dest[0].(*string)) = row.deviceID
	*(dest[1].(*string)) = row.value
	switch target := dest[2].(type) {
	case *string:
		*target = row.third.(string)
	case *bool:
		*target = row.third.(bool)
	default:
		return errors.New("invalid third destination")
	}
	*(dest[3].(*bool)) = row.student
	*(dest[4].(*bool)) = row.developer
	return nil
}

func TestDeveloperPolicyOverridesTeacherInEitherRowOrder(t *testing.T) {
	for _, developerFirst := range []bool{false, true} {
		for _, developerBlocks := range []bool{false, true} {
			t.Run(fmt.Sprintf("developer_first=%v/block=%v", developerFirst, developerBlocks), func(t *testing.T) {
				developerAction, teacherAction := "allow", "block"
				if developerBlocks {
					developerAction, teacherAction = "block", "allow"
				}
				rules := []policyRow{
					{deviceID: "student", value: "example.com", third: teacherAction, student: true},
					{deviceID: "student", value: "example.com", third: developerAction, student: true, developer: true},
				}
				categories := []policyRow{
					{deviceID: "student", value: "gambling", third: !developerBlocks, student: true},
					{deviceID: "student", value: "gambling", third: developerBlocks, student: true, developer: true},
				}
				if developerFirst {
					rules[0], rules[1] = rules[1], rules[0]
					categories[0], categories[1] = categories[1], categories[0]
				}
				// An unrelated student's update must still be part of this snapshot.
				rules = append(rules, policyRow{deviceID: "other", value: "example.com", third: "block"})
				categories = append(categories, policyRow{deviceID: "other", value: "gambling", third: true})
				next, ok := queryPolicySnapshot(context.Background(), func(_ context.Context, query string, _ ...any) (policyRows, error) {
					if query == domainRulesPolicyQuery {
						return &fakePolicyRows{rows: rules}, nil
					}
					return &fakePolicyRows{rows: categories}, nil
				})
				if !ok {
					t.Fatal("developer/teacher overlap rejected the fleet snapshot")
				}
				if next.devices["student"].rules["example.com"].action != developerAction || next.devices["student"].categories["gambling"] != developerBlocks {
					t.Fatalf("developer override lost: %+v", next.devices["student"])
				}
				if next.devices["other"].rules["example.com"].action != "block" || !next.devices["other"].categories["gambling"] {
					t.Fatal("another student's policy was lost")
				}
				// Removing the developer rows restores the teacher policy.
				fallback := &policySnapshot{devices: make(map[string]devicePolicy)}
				if !loadDomainRules(fallback, &fakePolicyRows{rows: []policyRow{{deviceID: "student", value: "example.com", third: teacherAction, student: true}}}) ||
					!loadCategoryPolicies(fallback, &fakePolicyRows{rows: []policyRow{{deviceID: "student", value: "gambling", third: !developerBlocks, student: true}}}) {
					t.Fatal("teacher fallback could not load")
				}
				if fallback.devices["student"].rules["example.com"].action != teacherAction || fallback.devices["student"].categories["gambling"] == developerBlocks {
					t.Fatal("removing the developer override did not restore teacher policy")
				}
			})
		}
	}
}

func TestEqualPriorityPolicyRowsKeepNewestRecord(t *testing.T) {
	next := &policySnapshot{devices: make(map[string]devicePolicy)}
	rules := &fakePolicyRows{rows: []policyRow{
		{deviceID: "student", value: "example.com", third: "allow", student: true, developer: true},
		{deviceID: "student", value: "example.com", third: "block", student: true, developer: true},
	}}
	categories := &fakePolicyRows{rows: []policyRow{
		{deviceID: "student", value: "gambling", third: false, student: true, developer: true},
		{deviceID: "student", value: "gambling", third: true, student: true, developer: true},
	}}
	if !loadDomainRules(next, rules) || !loadCategoryPolicies(next, categories) {
		t.Fatal("equal-priority records rejected the snapshot")
	}
	if next.devices["student"].rules["example.com"].action != "allow" || next.devices["student"].categories["gambling"] {
		t.Fatal("equal-priority records did not preserve the first ordered value")
	}
}

func TestPolicyInheritanceScopeAndLastValidReplacement(t *testing.T) {
	rules := &fakePolicyRows{rows: []policyRow{
		{deviceID: "one", value: "example.com", third: "block", student: false},
		{deviceID: "one", value: "example.com", third: "allow", student: true},
	}}
	categories := &fakePolicyRows{rows: []policyRow{
		{deviceID: "one", value: "malware", third: true, student: false},
		{deviceID: "one", value: "malware", third: false, student: true},
		{deviceID: "two", value: "malware", third: true, student: false},
	}}
	if !replacePolicySnapshot(rules, categories) {
		t.Fatal("valid policy rejected")
	}
	policyMu.RLock()
	before := activePolicy
	if before.devices["one"].rules["example.com"].action != "allow" {
		t.Fatal("student rule did not override global rule")
	}
	if before.devices["one"].categories["malware"] {
		t.Fatal("student category off did not override global on")
	}
	if !before.devices["two"].categories["malware"] {
		t.Fatal("global category on was not inherited")
	}
	policyMu.RUnlock()

	badRules := &fakePolicyRows{rows: []policyRow{{deviceID: "one", value: "example.com", third: "invalid", student: false}}}
	if replacePolicySnapshot(badRules, &fakePolicyRows{}) {
		t.Fatal("invalid policy replaced last valid snapshot")
	}
	policyMu.RLock()
	after := activePolicy
	policyMu.RUnlock()
	if before != after {
		t.Fatal("last valid policy was not retained")
	}
}

func TestExplicitPrecedenceAndCategoryReasons(t *testing.T) {
	indexPath, manifestPath := writeCategoryFixture(t, map[string][]string{
		"malware":  {"bad.example"},
		"phishing": {"login.bad.example"},
	})
	index, err := openCategoryIndexWithManifest(indexPath, manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	oldIndex := categoryDB
	categoryDB = index
	t.Cleanup(func() {
		categoryDB = oldIndex
		_ = index.close()
	})

	policyMu.Lock()
	oldPolicy := activePolicy
	activePolicy = &policySnapshot{devices: map[string]devicePolicy{
		"device": {
			rules: map[string]domainRule{
				"bad.example":      {action: "block"},
				"safe.bad.example": {action: "allow", studentScope: true},
			},
			categories: map[string]bool{"malware": true, "phishing": false},
		},
	}}
	policyMu.Unlock()
	t.Cleanup(func() {
		policyMu.Lock()
		activePolicy = oldPolicy
		policyMu.Unlock()
	})

	allowed, err := evaluatePolicy("device", "deep.safe.bad.example")
	if err != nil || allowed.blocked || allowed.reason != "" {
		t.Fatalf("explicit allow decision = %#v err=%v", allowed, err)
	}
	manual, err := evaluatePolicy("device", "login.bad.example")
	if err != nil {
		t.Fatal(err)
	}
	if !manual.blocked || manual.reason != "manual" || fmt.Sprint(manual.categories) != "[malware phishing]" {
		t.Fatalf("manual decision = %#v", manual)
	}

	policyMu.Lock()
	device := activePolicy.devices["device"]
	device.rules = map[string]domainRule{}
	activePolicy.devices["device"] = device
	policyMu.Unlock()
	category, err := evaluatePolicy("device", "login.bad.example")
	if err != nil {
		t.Fatal(err)
	}
	if !category.blocked || category.reason != "category" || fmt.Sprint(category.categories) != "[malware phishing]" {
		t.Fatalf("category decision = %#v", category)
	}
}

func TestPrivateRelayBootstrapPolicyCannotBeOverridden(t *testing.T) {
	indexPath, manifestPath := writeCategoryFixture(t, nil)
	index, err := openCategoryIndexWithManifest(indexPath, manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	oldIndex := categoryDB
	categoryDB = index
	t.Cleanup(func() {
		categoryDB = oldIndex
		_ = index.close()
	})

	policyMu.Lock()
	oldPolicy := activePolicy
	activePolicy = &policySnapshot{devices: map[string]devicePolicy{
		"allowing-device": {
			rules:      map[string]domainRule{"mask.icloud.com": {action: "allow"}},
			categories: map[string]bool{},
		},
	}}
	policyMu.Unlock()
	t.Cleanup(func() {
		policyMu.Lock()
		activePolicy = oldPolicy
		policyMu.Unlock()
	})

	for _, testCase := range []struct {
		device string
		domain string
	}{
		{device: "allowing-device", domain: "mask.icloud.com"},
		{device: "other-device", domain: "MASK-H2.ICLOUD.COM."},
	} {
		decision, err := evaluatePolicy(testCase.device, testCase.domain)
		if err != nil {
			t.Fatalf("evaluate policy for %q: %v", testCase.domain, err)
		}
		if !decision.blocked || decision.reason != privateRelayBlockReason {
			t.Fatalf("decision for %q = %#v, want private relay block", testCase.domain, decision)
		}
		if err := validatePolicyDecision(decision); err != nil {
			t.Fatalf("private relay decision is invalid: %v", err)
		}
		if decision.hasTeacherBlockMetadata() {
			t.Fatalf("private relay decision for %q must not carry teacher-policy metadata", testCase.domain)
		}
	}

	decision, err := evaluatePolicy("other-device", "foo.mask.icloud.com")
	if err != nil {
		t.Fatal(err)
	}
	if decision.blocked {
		t.Fatalf("subdomain was automatically blocked: %#v", decision)
	}
}

func TestStudentExplicitRuleWinsAtEqualSpecificity(t *testing.T) {
	indexPath, manifestPath := writeCategoryFixture(t, map[string][]string{
		"malware": {"bad.example"},
	})
	index, err := openCategoryIndexWithManifest(indexPath, manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	oldIndex := categoryDB
	categoryDB = index
	t.Cleanup(func() {
		categoryDB = oldIndex
		_ = index.close()
	})

	if !replacePolicySnapshot(
		&fakePolicyRows{rows: []policyRow{
			{deviceID: "student", value: "bad.example", third: "block", student: false},
			{deviceID: "student", value: "bad.example", third: "allow", student: true},
		}},
		&fakePolicyRows{rows: []policyRow{{deviceID: "student", value: "malware", third: true, student: false}}},
	) {
		t.Fatal("equal-specificity policy rejected")
	}
	decision, err := evaluatePolicy("student", "deep.bad.example")
	if err != nil {
		t.Fatal(err)
	}
	if decision.blocked || decision.reason != "" || len(decision.categories) != 0 {
		t.Fatalf("student allow did not override teacher-wide block: %#v", decision)
	}
}

func TestCategoryPolicyInheritAndStudentOnOverrideGlobalOff(t *testing.T) {
	indexPath, manifestPath := writeCategoryFixture(t, map[string][]string{
		"malware": {"bad.example"},
	})
	index, err := openCategoryIndexWithManifest(indexPath, manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	oldIndex := categoryDB
	categoryDB = index
	t.Cleanup(func() {
		categoryDB = oldIndex
		_ = index.close()
	})

	rules := &fakePolicyRows{}
	categories := &fakePolicyRows{rows: []policyRow{
		{deviceID: "inherit", value: "malware", third: false, student: false},
		{deviceID: "inherit", value: "malware", third: true, student: true},
		{deviceID: "global-on", value: "malware", third: true, student: false},
	}}
	if !replacePolicySnapshot(rules, categories) {
		t.Fatal("valid category inheritance policy rejected")
	}
	inherited, err := evaluatePolicy("inherit", "bad.example")
	if err != nil {
		t.Fatal(err)
	}
	if !inherited.blocked || inherited.reason != "category" {
		t.Fatalf("student on did not override global off: %#v", inherited)
	}
	global, err := evaluatePolicy("global-on", "bad.example")
	if err != nil {
		t.Fatal(err)
	}
	if !global.blocked || global.reason != "category" {
		t.Fatalf("global on did not apply to inherited student: %#v", global)
	}
	defaultOff, err := evaluatePolicy("default-off", "bad.example")
	if err != nil {
		t.Fatal(err)
	}
	if defaultOff.blocked {
		t.Fatalf("unspecified category policy was not default-off: %#v", defaultOff)
	}
}
