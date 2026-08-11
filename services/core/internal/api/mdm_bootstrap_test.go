package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"core/internal/db"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestBootstrapCommandSeen_DurableInventoryOrInflightState(t *testing.T) {
	requests := []struct {
		requestType string
		purpose     string
		persisted   string
	}{
		{requestType: "DeviceInformation", purpose: CommandPurposeDeviceInformation, persisted: "mdm_inventory"},
		{requestType: "ProfileList", purpose: CommandPurposeProfileList, persisted: "mdm_profile_list_inventory"},
	}
	cases := []struct {
		name string
		seen bool
	}{
		{name: "acknowledged without durable report retries", seen: false},
		{name: "pending command suppresses duplicate", seen: true},
		{name: "durable report suppresses duplicate", seen: true},
	}

	for _, request := range requests {
		for _, tc := range cases {
			t.Run(request.requestType+"/"+tc.name, func(t *testing.T) {
				var query string
				var states []string
				old := db.Pool
				db.Pool = &MockDB{
					QueryRowFunc: func(_ context.Context, sql string, args ...any) pgx.Row {
						query = sql
						if len(args) >= 4 {
							states, _ = args[3].([]string)
						}
						return &MockRow{ScanFunc: func(dest ...any) error {
							*dest[0].(*bool) = tc.seen
							return nil
						}}
					},
				}
				defer func() { db.Pool = old }()

				seen, err := bootstrapCommandSeen(context.Background(), uuid.New(), request.requestType, request.purpose)
				if err != nil {
					t.Fatalf("bootstrapCommandSeen returned an error: %v", err)
				}
				if seen != tc.seen {
					t.Fatalf("bootstrapCommandSeen = %v, want %v", seen, tc.seen)
				}
				if !strings.Contains(query, request.persisted) {
					t.Fatalf("query omitted durable %s check: %s", request.persisted, query)
				}
				for _, state := range states {
					if state == CommandStateAcked {
						t.Fatal("acknowledged state must not suppress missing inventory")
					}
				}
				if len(states) != 3 {
					t.Fatalf("bootstrap in-flight states = %v, want queued/pending/not_now", states)
				}
				for _, wantState := range []string{CommandStateQueued, CommandStatePending, CommandStateNotNow} {
					found := false
					for _, state := range states {
						if state == wantState {
							found = true
							break
						}
					}
					if !found {
						t.Fatalf("bootstrap state %q missing from %v", wantState, states)
					}
				}
			})
		}
	}
}

func TestEnsureIOSBootstrap_RetriesWithoutDurableReportOrInflightCommand(t *testing.T) {
	var enqueueCount int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			t.Errorf("expected PUT, got %s", r.Method)
		}
		if !strings.HasPrefix(r.URL.Path, "/v1/enqueue/") {
			t.Errorf("unexpected enqueue path: %s", r.URL.Path)
		}
		enqueueCount++
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	oldURL := nanomdmApiUrl
	nanomdmApiUrl = srv.URL
	defer func() { nanomdmApiUrl = oldURL }()

	old := db.Pool
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if strings.Contains(sql, "SELECT EXISTS") {
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*bool) = false
					return nil
				}}
			}
			return &MockRow{}
		},
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			return pgconn.NewCommandTag("OK"), nil
		},
	}
	defer func() { db.Pool = old }()

	if err := ensureIOSBootstrap(context.Background(), uuid.New(), "enrollment/opaque"); err != nil {
		t.Fatalf("ensureIOSBootstrap returned an error: %v", err)
	}
	if enqueueCount != 2 {
		t.Fatalf("ensureIOSBootstrap enqueued %d reports, want 2", enqueueCount)
	}
}
