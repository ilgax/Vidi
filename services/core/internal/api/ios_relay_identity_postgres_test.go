//go:build integration

package api

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
	"software.sslmate.com/src/go-pkcs12"

	"core/internal/relayconfig"
	"core/internal/relayidentity"
	"core/relaysecure"
)

func configureRelayIdentity(t *testing.T) {
	t.Helper()
	directory := t.TempDir()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Vidi Relay Issuing CA"}, IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(365 * 24 * time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, ca, ca, &key.PublicKey, key)
	require.NoError(t, err)
	private, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)
	for name, data := range map[string][]byte{"ca.pem": pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), "key.pem": pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private}), "keys.json": []byte(`{"active":"v1","keys":{"v1":"` + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)) + `"}}`)} {
		require.NoError(t, os.WriteFile(filepath.Join(directory, name), data, 0600))
	}
	t.Setenv("RELAY_CA_CERT_FILE", filepath.Join(directory, "ca.pem"))
	t.Setenv("RELAY_CA_KEY_FILE", filepath.Join(directory, "key.pem"))
	t.Setenv("RELAY_STORAGE_KEYRING_FILE", filepath.Join(directory, "keys.json"))
	t.Setenv("RELAY_PROFILE_DELIVERY_ENABLED", "true")
}
func TestRelayIdentityPostgresConcurrentEncryptionRotation(t *testing.T) {
	f := newRelayFixture(t)
	configureRelayIdentity(t)
	_, err := f.pool.Exec(f.ctx, `INSERT INTO mdm_inventory VALUES($1,'{"OSVersion":"26.0"}',now());`, f.device)
	require.NoError(t, err)
	var mu sync.Mutex
	var identities []relayidentity.Material
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() {
			err := withDBTransaction(f.ctx, func(exec sqlExecutor) error {
				_, e := exec.Exec(f.ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, "relay:"+f.device.String())
				if e != nil {
					return e
				}
				identity, e := ensureRelayIdentity(f.ctx, exec, f.device)
				if e == nil {
					mu.Lock()
					identities = append(identities, identity)
					mu.Unlock()
				}
				return e
			})
			require.NoError(t, err)
		})
	}
	group.Wait()
	require.Len(t, identities, 8)
	original := identities[0]
	for _, identity := range identities {
		require.Equal(t, original.ID, identity.ID)
		require.Equal(t, original.PKCS12, identity.PKCS12)
	}
	var encrypted []byte
	require.NoError(t, f.pool.QueryRow(f.ctx, `SELECT material_ciphertext FROM ios_relay_identities WHERE device_id=$1`, f.device).Scan(&encrypted))
	require.NotContains(t, string(encrypted), original.Password)
	require.NotEqual(t, original.PKCS12, encrypted)
	_, cert, _, err := pkcs12.DecodeChain(original.PKCS12, original.Password)
	require.NoError(t, err)
	require.Equal(t, []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, cert.ExtKeyUsage)
	_, err = uuid.Parse(cert.Subject.CommonName)
	require.Error(t, err, "Relay identity cannot bind an MDM enrollment")
	desired, err := relayconfig.Resolve(relayconfig.Device{ID: f.device, OSVersion: "26.0", HasDeviceInformation: true, Override: relayconfig.Enabled, IdentityRevision: original.Fingerprint}, relayconfig.Config{})
	require.NoError(t, err)
	var command mdmCommandResult
	var sealed []byte
	require.NoError(t, withDBTransaction(f.ctx, func(exec sqlExecutor) error {
		var e error
		command, sealed, e = sealRelayInstall(f.ctx, exec, f.device, f.device.String(), desired, original)
		return e
	}))
	require.True(t, relaysecure.IsCommand(sealed))
	require.NotContains(t, string(sealed), original.Password)
	_, plaintextError := f.pool.Exec(f.ctx, `UPDATE mdm_commands SET plist='private archive must never persist' WHERE command_uuid=$1`, command.CommandUUID)
	require.Error(t, plaintextError)
	require.NotContains(t, plaintextError.Error(), "private archive must never persist")
	envelope, err := relaysecure.DecodeEnvelope(sealed)
	require.NoError(t, err)
	keys, err := relayKeys()
	require.NoError(t, err)
	raw, err := keys.Open(envelope.Body, "vidi/relay/command/v1:"+envelope.UUID+":"+envelope.Enrollment+":"+envelope.Revision)
	require.NoError(t, err)
	var install struct{ Command struct{ Payload []byte } }
	require.NoError(t, plistUnmarshal(raw, &install))
	var profile struct {
		PayloadIdentifier string
		PayloadContent    []map[string]any
	}
	require.NoError(t, plistUnmarshal(install.Command.Payload, &profile))
	require.Equal(t, relayconfig.Identifier, profile.PayloadIdentifier)
	require.Len(t, profile.PayloadContent, 2)
	require.Equal(t, "com.apple.security.pkcs12", profile.PayloadContent[0]["PayloadType"])
	require.NotContains(t, profile.PayloadContent[0], "AllowAllAppsAccess")
	require.NotContains(t, profile.PayloadContent[0], "KeyIsExtractable")
	relay := profile.PayloadContent[1]
	require.Equal(t, original.ID.String(), relay["Relays"].([]any)[0].(map[string]any)["PayloadCertificateUUID"])
	require.Equal(t, false, relay["UIToggleEnabled"])
	require.NotContains(t, relay, "MatchDomains")
	require.NoError(t, updateCommandState(f.ctx, command.CommandUUID, CommandStateNotNow, "busy"))
	var retained string
	require.NoError(t, f.pool.QueryRow(f.ctx, `SELECT plist FROM mdm_commands WHERE command_uuid=$1`, command.CommandUUID).Scan(&retained))
	require.Equal(t, string(sealed), retained)
	require.NoError(t, updateCommandState(f.ctx, command.CommandUUID, CommandStateAcked, ""))
	require.NoError(t, f.pool.QueryRow(f.ctx, `SELECT plist FROM mdm_commands WHERE command_uuid=$1`, command.CommandUUID).Scan(&retained))
	require.Empty(t, retained)
	// Missing retained encryption versions fail safely instead of silently issuing
	// a replacement unrelated identity. Rewrap does not change the certificate.
	oldKeys, err := os.ReadFile(os.Getenv("RELAY_STORAGE_KEYRING_FILE"))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(os.Getenv("RELAY_STORAGE_KEYRING_FILE"), []byte(`{"active":"v2","keys":{"v2":"`+base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{8}, 32))+`"}}`), 0600))
	require.Error(t, withDBTransaction(f.ctx, func(exec sqlExecutor) error { _, e := ensureRelayIdentity(f.ctx, exec, f.device); return e }))
	require.NoError(t, os.WriteFile(os.Getenv("RELAY_STORAGE_KEYRING_FILE"), oldKeys, 0600))
	rotatedKeys := []byte(`{"active":"v2","keys":{"v1":"` + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)) + `","v2":"` + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{8}, 32)) + `"}}`)
	require.NoError(t, os.WriteFile(os.Getenv("RELAY_STORAGE_KEYRING_FILE"), rotatedKeys, 0600))
	var rewrapped relayidentity.Material
	require.NoError(t, withDBTransaction(f.ctx, func(exec sqlExecutor) error {
		var e error
		rewrapped, e = ensureRelayIdentity(f.ctx, exec, f.device)
		return e
	}))
	require.Equal(t, original.ID, rewrapped.ID)
	require.Equal(t, original.PKCS12, rewrapped.PKCS12)
	var keyVersion string
	require.NoError(t, f.pool.QueryRow(f.ctx, `SELECT material_key_version FROM ios_relay_identities WHERE device_id=$1`, f.device).Scan(&keyVersion))
	require.Equal(t, "v2", keyVersion)
	_, err = f.pool.Exec(f.ctx, `UPDATE ios_relay_identities SET not_after=now()+interval '6 days' WHERE device_id=$1`, f.device)
	require.NoError(t, err)
	var rotated relayidentity.Material
	require.NoError(t, withDBTransaction(f.ctx, func(exec sqlExecutor) error {
		var e error
		rotated, e = ensureRelayIdentity(f.ctx, exec, f.device)
		return e
	}))
	require.NotEqual(t, original.ID, rotated.ID)
	var authorized uuid.UUID
	require.NoError(t, f.pool.QueryRow(f.ctx, `SELECT authorized_identity_id FROM ios_relay_identities WHERE device_id=$1`, f.device).Scan(&authorized))
	require.Equal(t, original.ID, authorized)
	desired.IdentityRevision = rotated.Fingerprint
	var renewal mdmCommandResult
	require.NoError(t, withDBTransaction(f.ctx, func(exec sqlExecutor) error {
		var e error
		renewal, _, e = sealRelayInstall(f.ctx, exec, f.device, f.device.String(), desired, rotated)
		return e
	}))
	require.NoError(t, updateCommandState(f.ctx, renewal.CommandUUID, CommandStateAcked, ""))
	require.NoError(t, f.pool.QueryRow(f.ctx, `SELECT authorized_identity_id FROM ios_relay_identities WHERE device_id=$1`, f.device).Scan(&authorized))
	require.Equal(t, rotated.ID, authorized)
	_, err = f.pool.Exec(f.ctx, `UPDATE devices SET ios_enrollment_generation=gen_random_uuid() WHERE id=$1`, f.device)
	require.NoError(t, err)
	revision, err := relayDesiredIdentity(f.ctx, f.pool, f.device)
	require.NoError(t, err)
	require.Empty(t, revision)
	_, err = f.pool.Exec(f.ctx, `DELETE FROM devices WHERE id=$1`, f.device)
	require.NoError(t, err)
	require.Equal(t, 0, f.count(t, "SELECT count(*) FROM ios_relay_identities"))
}
func TestRelayNanoPostgresScrubNotNowAndIsolation(t *testing.T) {
	nano := newNanoComplianceFixture(t, false)
	var schema, reader string
	require.NoError(t, nano.writer.QueryRow(t.Context(), `SELECT current_schema()`).Scan(&schema))
	require.NoError(t, nano.reader.QueryRow(t.Context(), `SELECT current_user`).Scan(&reader))
	ddl, err := os.ReadFile("../../../mdm/relay-storage.sql")
	require.NoError(t, err)
	migration := strings.ReplaceAll(string(ddl), "search_path=public,pg_temp", "search_path="+schema+",pg_temp")
	for range 2 {
		_, err = nano.writer.Exec(t.Context(), migration)
		require.NoError(t, err)
	}
	_, err = nano.writer.Exec(t.Context(), `GRANT SELECT ON vidi_relay_queue TO `+pgx.Identifier{reader}.Sanitize()+`; GRANT EXECUTE ON FUNCTION vidi_cancel_relay_command(text,text) TO `+pgx.Identifier{reader}.Sanitize())
	require.NoError(t, err)
	id := uuid.New()
	cmd := mdmCommandRow{EnrollmentID: "relay-test-enrollment", CommandUUID: id, Plist: relaysecure.Prefix + "ciphertext"}
	nano.queue(t, cmd)
	_, err = nano.writer.Exec(t.Context(), `UPDATE commands SET request_type='InstallProfile' WHERE command_uuid=$1`, id.String())
	require.NoError(t, err)
	// NotNow preserves the encrypted body, so retries have identical identity.
	_, err = nano.writer.Exec(t.Context(), `INSERT INTO command_results(id,command_uuid,status,result) VALUES($1,$2,'NotNow','<?xml version="1.0"?><plist/>')`, cmd.EnrollmentID, id.String())
	require.NoError(t, err)
	var body string
	require.NoError(t, nano.writer.QueryRow(t.Context(), `SELECT command FROM commands WHERE command_uuid=$1`, id.String()).Scan(&body))
	require.Equal(t, cmd.Plist, body)
	_, err = nano.writer.Exec(t.Context(), `UPDATE command_results SET status='Acknowledged' WHERE command_uuid=$1`, id.String())
	require.NoError(t, err)
	require.NoError(t, nano.writer.QueryRow(t.Context(), `SELECT command FROM commands WHERE command_uuid=$1`, id.String()).Scan(&body))
	require.Contains(t, body, "VidiRelayScrubbed")
	require.NotContains(t, body, "ciphertext")
	var status string
	require.NoError(t, nano.reader.QueryRow(t.Context(), `SELECT status FROM vidi_relay_queue WHERE command_uuid=$1`, id.String()).Scan(&status))
	require.Equal(t, "Acknowledged", status)
	unrelated := mdmCommandRow{EnrollmentID: cmd.EnrollmentID, CommandUUID: uuid.New(), Plist: `<?xml version="1.0"?><plist/>`}
	nano.queue(t, unrelated)
	var canceled bool
	require.NoError(t, nano.reader.QueryRow(t.Context(), `SELECT vidi_cancel_relay_command($1,$2)`, unrelated.EnrollmentID, unrelated.CommandUUID.String()).Scan(&canceled))
	require.False(t, canceled)
	require.NoError(t, nano.writer.QueryRow(t.Context(), `SELECT command FROM commands WHERE command_uuid=$1`, unrelated.CommandUUID.String()).Scan(&body))
	require.Equal(t, unrelated.Plist, body)
	_, err = nano.reader.Exec(t.Context(), `SELECT command FROM commands`)
	require.Error(t, err, "reader cannot inspect command storage")
}

func TestRelayDeliveryPostgresInstallUpgradeAndPendingDisable(t *testing.T) {
	f := newRelayFixture(t)
	configureRelayIdentity(t)
	nano := newNanoComplianceFixture(t, false)
	var schema, reader string
	require.NoError(t, nano.writer.QueryRow(f.ctx, `SELECT current_schema()`).Scan(&schema))
	require.NoError(t, nano.reader.QueryRow(f.ctx, `SELECT current_user`).Scan(&reader))
	ddl, err := os.ReadFile("../../../mdm/relay-storage.sql")
	require.NoError(t, err)
	_, err = nano.writer.Exec(f.ctx, strings.ReplaceAll(string(ddl), "search_path=public,pg_temp", "search_path="+schema+",pg_temp"))
	require.NoError(t, err)
	_, err = nano.writer.Exec(f.ctx, `GRANT SELECT ON vidi_relay_queue TO `+pgx.Identifier{reader}.Sanitize()+`; GRANT EXECUTE ON FUNCTION vidi_cancel_relay_command(text,text) TO `+pgx.Identifier{reader}.Sanitize())
	require.NoError(t, err)
	_, err = f.pool.Exec(f.ctx, `INSERT INTO mdm_inventory VALUES($1,'{"OSVersion":"18.6"}',now());`, f.device)
	require.NoError(t, err)
	_, err = f.pool.Exec(f.ctx, `INSERT INTO mdm_profile_list_inventory(device_id,captured_at) VALUES($1,now());INSERT INTO ios_relay_devices(device_id,runtime_override) VALUES($1,'enabled')`, pgx.QueryExecModeSimpleProtocol, f.device)
	require.NoError(t, err)
	_, err = nano.writer.Exec(f.ctx, `INSERT INTO devices(id,authenticate,authenticate_at) VALUES($1,'test',now());INSERT INTO enrollments(id,device_id,type,topic,push_magic,token_hex,last_seen_at) VALUES($1,$1,'Device','test','test','00',now())`, pgx.QueryExecModeSimpleProtocol, f.device.String())
	require.NoError(t, err)
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{}`))
			return
		}
		raw, e := io.ReadAll(r.Body)
		if e != nil {
			w.WriteHeader(500)
			return
		}
		var command struct {
			CommandUUID string
			Command     struct{ RequestType string }
		}
		if plistUnmarshal(raw, &command) != nil {
			w.WriteHeader(400)
			return
		}
		_, e = nano.writer.Exec(r.Context(), `INSERT INTO commands(command_uuid,request_type,command) VALUES($1,$2,$3);INSERT INTO enrollment_queue(id,command_uuid) VALUES($4,$1)`, pgx.QueryExecModeSimpleProtocol, command.CommandUUID, command.Command.RequestType, string(raw), f.device.String())
		if e != nil {
			w.WriteHeader(500)
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer endpoint.Close()
	oldURL := nanomdmApiUrl
	nanomdmApiUrl = endpoint.URL
	t.Cleanup(func() { nanomdmApiUrl = oldURL })
	_, err = f.pool.Exec(f.ctx, `INSERT INTO repair_jobs(id,device_id,status) VALUES(gen_random_uuid(),$1,'repairing')`, f.device)
	require.NoError(t, err)
	_, err = f.pool.Exec(f.ctx, `INSERT INTO ios_profile_repair_devices VALUES($1,'enabled');INSERT INTO ios_profile_integrity(device_id,generation,identifier,ownership,state,observed_at,first_drift_at) SELECT id,ios_enrollment_generation,'com.vidi.ios.relay','managed','missing',now(),now() FROM devices WHERE id=$1`, pgx.QueryExecModeSimpleProtocol, f.device)
	require.NoError(t, err)
	require.NoError(t, reconcileRepairJob(f.ctx, f.device))
	var group sync.WaitGroup
	for range 6 {
		group.Go(func() { require.NoError(t, reconcileRelayDevice(f.ctx, f.device)) })
	}
	group.Wait()
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM mdm_commands WHERE request_type='InstallProfile'"))
	var command uuid.UUID
	var body string
	require.NoError(t, f.pool.QueryRow(f.ctx, `SELECT command_uuid,plist FROM mdm_commands WHERE request_type='InstallProfile'`).Scan(&command, &body))
	require.True(t, relaysecure.IsCommand([]byte(body)))
	var nanoBody string
	require.NoError(t, nano.writer.QueryRow(f.ctx, `SELECT command FROM commands WHERE command_uuid=$1`, command.String()).Scan(&nanoBody))
	require.Equal(t, body, nanoBody)
	s, err := loadRelayStatus(f.ctx, f.pool, f.device)
	require.NoError(t, err)
	require.Equal(t, relayconfig.Weaker, s.Desired.Mode)
	oldIdentity := s.Desired.IdentityRevision
	_, err = nano.writer.Exec(f.ctx, `INSERT INTO command_results(id,command_uuid,status,result) VALUES($1,$2,'Acknowledged','<?xml version="1.0"?><plist/>')`, f.device.String(), command.String())
	require.NoError(t, err)
	// A late ACK still activates/reconciles correctly even beyond dispatch expiry.
	_, err = f.pool.Exec(f.ctx, `UPDATE mdm_commands SET created_at=now()-interval '2 days' WHERE command_uuid=$1`, command)
	require.NoError(t, err)
	// Lost webhook recovery reads metadata only, after Nano has scrubbed its body.
	require.NoError(t, dispatchRelayDevice(f.ctx, f.device))
	require.NoError(t, f.pool.QueryRow(f.ctx, `SELECT plist FROM mdm_commands WHERE command_uuid=$1`, command).Scan(&body))
	require.Empty(t, body)
	_, err = f.pool.Exec(f.ctx, `INSERT INTO mdm_profiles(device_id,identifier,installed,observed_payload_identifier,observed_payload_uuid,installed_at) VALUES($1,$2,true,$2,$3,now()); UPDATE mdm_inventory SET payload='{"OSVersion":"26.0"}' WHERE device_id=$1;UPDATE mdm_profile_list_inventory SET captured_at=now() WHERE device_id=$1`, pgx.QueryExecModeSimpleProtocol, f.device, relayconfig.Identifier, s.Desired.PayloadUUID())
	require.NoError(t, err)
	_, err = f.pool.Exec(f.ctx, `UPDATE ios_profile_integrity SET state='outdated',observed_at=now() WHERE device_id=$1`, f.device)
	require.NoError(t, err)
	require.NoError(t, reconcileRelayDevice(f.ctx, f.device))
	require.Equal(t, 2, f.count(t, "SELECT count(*) FROM mdm_commands WHERE request_type='InstallProfile'"))
	upgraded, err := loadRelayStatus(f.ctx, f.pool, f.device)
	require.NoError(t, err)
	require.Equal(t, relayconfig.Strict, upgraded.Desired.Mode)
	require.Equal(t, oldIdentity, upgraded.Desired.IdentityRevision)
	require.NotEqual(t, s.Revision, upgraded.Revision)
	_, err = f.pool.Exec(f.ctx, `UPDATE ios_relay_devices SET runtime_override='disabled' WHERE device_id=$1`, f.device)
	require.NoError(t, err)
	require.NoError(t, reconcileRelayDevice(f.ctx, f.device))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM mdm_commands WHERE request_type='RemoveProfile'"))
	require.Equal(t, 0, f.count(t, "SELECT count(*) FROM mdm_commands WHERE request_type='InstallProfile' AND state IN ('pending','not_now','queued')"))
	var pending int
	require.NoError(t, nano.writer.QueryRow(f.ctx, `SELECT count(*) FROM vidi_relay_queue WHERE active AND status IS NULL`).Scan(&pending))
	require.Zero(t, pending)
}
