//go:build integration

package api

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"core/internal/db"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

func TestIOSDNSPostgresPlatformSnapshotsAndDeviceReceipt(t *testing.T) {
	dsn := os.Getenv("VIDI_TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("VIDI_TEST_POSTGRES_URL is required")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	defer admin.Close()
	schema := "ios_dns_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = admin.Exec(ctx, "CREATE SCHEMA "+schema)
	require.NoError(t, err)
	defer func() { _, _ = admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE") }()
	cfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	require.NoError(t, err)
	defer pool.Close()
	previous := db.Pool
	db.Pool = pool
	t.Cleanup(func() { db.Pool = previous })
	resetMdmProfileEnv()
	t.Setenv("MDM_PROFILE_SIGNING_REQUIRED", "false")
	_, err = pool.Exec(ctx, `
        CREATE TABLE users(id uuid PRIMARY KEY, role text, is_active boolean, name text);
        CREATE TABLE devices(id uuid PRIMARY KEY, student_id uuid, udid text, platform text,
            last_management_checkin timestamptz, removed_at timestamptz, dev_portal_blocked boolean NOT NULL DEFAULT false, ios_dns_config jsonb, dns_credential_hash bytea, dns_credential_created_at timestamptz, dns_credential_last_used_at timestamptz);
        CREATE TABLE enrollment_tokens(id uuid PRIMARY KEY DEFAULT gen_random_uuid(), token text UNIQUE,
            student_id uuid, used_at timestamptz, expires_at timestamptz DEFAULT now()+interval '1 hour',
            pre_device_id uuid, identity_p12 bytea, reserved_at timestamptz, target_platform text,
            ios_dns_config jsonb, ios_dns_source text, ios_bootstrap_manifest jsonb, device_id uuid, dns_credential_hash bytea, dns_credential_nonce bytea, dns_credential_created_at timestamptz);
        CREATE TABLE system_settings(key text PRIMARY KEY, value jsonb);
    `)
	require.NoError(t, err)
	developerDDL, err := os.ReadFile("../../../admin/alembic/versions/62c0e91a4d73_developer_controls.sql")
	require.NoError(t, err)
	_, err = pool.Exec(ctx, string(developerDDL))
	require.NoError(t, err)
	require.NoError(t, db.CheckRequiredSchema(ctx))
	_, err = pool.Exec(ctx, "ALTER TABLE enrollment_tokens DROP COLUMN ios_dns_source")
	require.NoError(t, err)
	require.Error(t, db.CheckRequiredSchema(ctx), "Core must not start before the Admin migration")
	_, err = pool.Exec(ctx, "ALTER TABLE enrollment_tokens ADD COLUMN ios_dns_source text")
	require.NoError(t, err)
	student := uuid.New()
	_, err = pool.Exec(ctx, "INSERT INTO users VALUES($1,'student',true,'Student')", student)
	require.NoError(t, err)
	original := legacyIOSDNSConfig()
	raw, err := json.Marshal(original)
	require.NoError(t, err)
	for _, platform := range []string{"ios", "android", "legacy"} {
		var target *string
		var snapshot []byte
		if platform != "legacy" {
			target = &platform
		}
		if platform != "android" {
			snapshot = raw
		}
		_, err = pool.Exec(ctx, `INSERT INTO enrollment_tokens(token,student_id,pre_device_id,identity_p12,target_platform,ios_dns_config)
            VALUES($1,$2,$3,$4,$5,$6)`, platform, student, uuid.New(), []byte("stable-test-identity"), target, snapshot)
		require.NoError(t, err)
	}
	router := chi.NewRouter()
	router.Get("/profile/{token}", HandleMdmProfile)
	download := func(token string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest("GET", "/profile/"+token, nil))
		return response
	}
	// Actual SQL must prevent consuming an iOS token even when an Android client
	// lies about its platform. This rejects before any device insert is possible.
	response := httptest.NewRecorder()
	HandleEnroll(response, httptest.NewRequest("POST", "/enroll", strings.NewReader(`{"token":"ios","platform":"android","udid":"cross-platform"}`)))
	require.Equal(t, http.StatusNotFound, response.Code, response.Body.String())
	require.Equal(t, http.StatusForbidden, download("android").Code)
	first := download("ios")
	require.Equal(t, http.StatusOK, first.Code, first.Body.String())
	firstDNS, _ := dnsPayloadFromProfile(t, first.Body.Bytes())
	changed := original
	changed.ServerAddresses = nil
	changed.OnDemandAction = nil
	revised, err := json.Marshal(changed)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO system_settings VALUES('ios_dns_payload',$1)`, revised)
	require.NoError(t, err)
	second := download("ios")
	require.Equal(t, http.StatusOK, second.Code)
	secondDNS, _ := dnsPayloadFromProfile(t, second.Body.Bytes())
	require.Equal(t, firstDNS, secondDNS)
	require.Equal(t, http.StatusOK, download("legacy").Code)
	// Auto-enrollment also retains a receipt independent of the deletable token.
	var id uuid.UUID
	require.NoError(t, pool.QueryRow(ctx, "SELECT pre_device_id FROM enrollment_tokens WHERE token='ios'").Scan(&id))
	owner, err := tryAutoEnroll(ctx, id)
	require.NoError(t, err)
	require.Equal(t, student, owner)
	_, err = pool.Exec(ctx, "DELETE FROM enrollment_tokens WHERE token='ios'")
	require.NoError(t, err)
	var receipt []byte
	require.NoError(t, pool.QueryRow(ctx, "SELECT ios_dns_config FROM devices WHERE id=$1", id).Scan(&receipt))
	decoded, err := decodeIOSDNSConfig(receipt)
	require.NoError(t, err)
	require.Equal(t, original, decoded)

	// The normal NanoMDM Authenticate path preserves the same receipt. Only the
	// external certificate lookup is mocked; token/device writes use PostgreSQL.
	var legacyID uuid.UUID
	require.NoError(t, pool.QueryRow(ctx, "SELECT pre_device_id FROM enrollment_tokens WHERE token='legacy'").Scan(&legacyID))
	cert := identityCertFor(t, legacyID)
	previousNano := db.NanoMDMPool
	t.Cleanup(func() { db.NanoMDMPool = previousNano })
	db.NanoMDMPool = &MockDB{QueryRowFunc: func(_ context.Context, _ string, _ ...any) pgx.Row {
		return &MockRow{ScanFunc: func(dest ...any) error { *dest[0].(*string) = cert; return nil }}
	}}
	require.NoError(t, handleAuthenticate(ctx, "legacy-ipad"))
	require.Error(t, handleAuthenticate(ctx, "legacy-ipad"), "a consumed token cannot enroll again")
	require.NoError(t, pool.QueryRow(ctx, "SELECT ios_dns_config FROM devices WHERE id=$1", legacyID).Scan(&receipt))
	decoded, err = decodeIOSDNSConfig(receipt)
	require.NoError(t, err)
	require.Equal(t, original, decoded)
	// Concurrent fresh v2 downloads must reserve one identity and one credential.
	caCertPEM, caKeyPEM, err = generateTestCA()
	require.NoError(t, err)
	t.Cleanup(func() { caCertPEM = ""; caKeyPEM = "" })
	t.Setenv("DNS_CREDENTIAL_KEY", strings.Repeat("ab", 32))
	endpoint := "https://dns.example.test/dns-query"
	probe := "http://captive.apple.com/hotspot-detect.html"
	v2 := original
	v2.AuthMode = "url_credential_v2"
	v2.ServerURL = &endpoint
	v2.IncludeIdentity = false
	v2.ServerAddresses = nil
	v2.URLStringProbe = &probe
	snapshot, err := json.Marshal(v2)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO enrollment_tokens(token,student_id,target_platform,ios_dns_config) VALUES('v2',$1,'ios',$2)`, student, snapshot)
	require.NoError(t, err)
	var wg sync.WaitGroup
	responses := make([]*httptest.ResponseRecorder, 8)
	for i := range responses {
		wg.Add(1)
		go func() { defer wg.Done(); responses[i] = download("v2") }()
	}
	wg.Wait()
	var stableURL string
	var stableIdentity any
	for _, response := range responses {
		require.Equal(t, http.StatusOK, response.Code, "profile reservation failed")
		dns, identity := dnsPayloadFromProfile(t, response.Body.Bytes())
		if stableIdentity == nil {
			stableIdentity = identity
		} else {
			require.Equal(t, stableIdentity, identity)
		}
		url := dns["DNSSettings"].(map[string]any)["ServerURL"].(string)
		if stableURL == "" {
			stableURL = url
		} else {
			require.Equal(t, stableURL, url)
		}
		require.NotContains(t, dns["DNSSettings"], "PayloadCertificateUUID")
	}
	var v2ID uuid.UUID
	var hash, nonce []byte
	var storedSnapshot string
	require.NoError(t, pool.QueryRow(ctx, `SELECT pre_device_id,dns_credential_hash,dns_credential_nonce,ios_dns_config::text FROM enrollment_tokens WHERE token='v2'`).Scan(&v2ID, &hash, &nonce, &storedSnapshot))
	secret := stableURL[strings.LastIndex(stableURL, "/")+1:]
	expected := sha256.Sum256([]byte(secret))
	require.Equal(t, expected[:], hash)
	require.Len(t, nonce, 32)
	require.NotContains(t, storedSnapshot, secret)
	_, autoV2Err := tryAutoEnroll(ctx, v2ID)
	require.ErrorIs(t, autoV2Err, pgx.ErrNoRows, "DNS v2 must wait for authoritative MDM enrollment")
	cert = identityCertFor(t, v2ID)
	require.NoError(t, handleAuthenticate(ctx, "v2-ipad"))
	var deviceHash []byte
	require.NoError(t, pool.QueryRow(ctx, `SELECT dns_credential_hash FROM devices WHERE id=$1`, v2ID).Scan(&deviceHash))
	require.Equal(t, hash, deviceHash)
	rotated, err := RotateDNSCredential(ctx, v2ID)
	require.NoError(t, err)
	require.NotEqual(t, secret, rotated)
	require.NoError(t, pool.QueryRow(ctx, `SELECT dns_credential_hash FROM devices WHERE id=$1`, v2ID).Scan(&deviceHash))
	rotatedHash := sha256.Sum256([]byte(rotated))
	require.Equal(t, rotatedHash[:], deviceHash)
	_, err = pool.Exec(ctx, `UPDATE devices SET removed_at=now() WHERE id=$1`, v2ID)
	require.NoError(t, err)
	_, err = RotateDNSCredential(ctx, v2ID)
	require.Error(t, err)

}
