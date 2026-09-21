package api

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"time"

	"core/internal/relayconfig"
	"core/internal/relayidentity"
	"core/relaysecure"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func relayKeys() (*relaysecure.Keyring, error) {
	return relaysecure.Load(os.Getenv("RELAY_STORAGE_KEYRING_FILE"))
}
func relayIssuer() (*relayidentity.Issuer, error) {
	return relayidentity.Load(os.Getenv("RELAY_CA_CERT_FILE"), os.Getenv("RELAY_CA_KEY_FILE"))
}

// relayAuthenticationState reports which dedicated Relay infrastructure is
// usable. It is not a rollout control: desired state is policy, and a missing
// keyring or issuing identity fails visibly as infrastructure/authentication
// state instead of silently disabling Relay delivery.
func relayAuthenticationState() (string, bool) {
	if _, err := relayKeys(); err != nil {
		return "storage_key_unavailable", false
	}
	if _, err := relayIssuer(); err != nil {
		return "issuing_identity_unavailable", false
	}
	return "dedicated_pkcs12", true
}

// relayInfrastructureReady reports whether the real Relay storage keyring and
// issuing certificate/key are usable for the encrypted dedicated-identity path.
// The worker still validates the actual NanoMDM storage contract before enqueue.
func relayInfrastructureReady() bool {
	_, ready := relayAuthenticationState()
	return ready
}
func relayIdentityAAD(device, generation, identity uuid.UUID) string {
	return "vidi/relay/identity/v1:" + device.String() + ":" + generation.String() + ":" + identity.String()
}

// Caller holds the device Relay advisory lock and a transaction. The devices
// row lock also serializes enrollment generation changes against issuance.
func ensureRelayIdentity(ctx context.Context, exec sqlExecutor, id uuid.UUID) (relayidentity.Material, error) {
	config, err := relayRuntime(ctx, exec)
	if err != nil {
		return relayidentity.Material{}, err
	}
	days, renew, err := config.Lifetime()
	if err != nil {
		return relayidentity.Material{}, err
	}
	var generation uuid.UUID
	if err := exec.QueryRow(ctx, `SELECT ios_enrollment_generation FROM devices WHERE id=$1 AND removed_at IS NULL FOR UPDATE`, id).Scan(&generation); err != nil {
		return relayidentity.Material{}, err
	}
	keys, err := relayKeys()
	if err != nil {
		return relayidentity.Material{}, err
	}
	var oldGeneration, identity uuid.UUID
	var ciphertext []byte
	var version string
	var expires time.Time
	err = exec.QueryRow(ctx, `SELECT generation,identity_id,material_ciphertext,material_key_version,not_after FROM ios_relay_identities WHERE device_id=$1`, id).Scan(&oldGeneration, &identity, &ciphertext, &version, &expires)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return relayidentity.Material{}, err
	}
	if err == nil && oldGeneration == generation && !keys.HasVersion(version) {
		return relayidentity.Material{}, relaysecure.ErrOpen
	}
	if err == nil && oldGeneration == generation && expires.After(time.Now().Add(time.Duration(renew)*24*time.Hour)) {
		raw, e := keys.Open(relaysecure.Sealed{Version: version, Ciphertext: ciphertext}, relayIdentityAAD(id, generation, identity))
		if e != nil {
			return relayidentity.Material{}, e
		}
		var material relayidentity.Material
		if json.Unmarshal(raw, &material) != nil || material.ID != identity {
			return material, relayidentity.ErrIdentity
		}
		// Lazy rewrap retains identity/revision while rotating the storage keyring.
		if version != keys.Active() {
			sealed, e := keys.Seal(raw, relayIdentityAAD(id, generation, identity))
			if e != nil {
				return material, e
			}
			_, e = exec.Exec(ctx, `UPDATE ios_relay_identities SET material_ciphertext=$2,material_key_version=$3 WHERE device_id=$1`, id, sealed.Ciphertext, sealed.Version)
			if e != nil {
				return material, e
			}
		}
		return material, nil
	}
	issuer, err := relayIssuer()
	if err != nil {
		return relayidentity.Material{}, err
	}
	material, err := issuer.Issue(id, generation, time.Now().UTC(), time.Duration(days)*24*time.Hour)
	if err != nil {
		return material, err
	}
	raw, err := json.Marshal(material)
	if err != nil {
		return material, relayidentity.ErrIdentity
	}
	sealed, err := keys.Seal(raw, relayIdentityAAD(id, generation, material.ID))
	if err != nil {
		return material, err
	}
	_, err = exec.Exec(ctx, `INSERT INTO ios_relay_identities(device_id,generation,identity_id,fingerprint,certificate,material_ciphertext,material_key_version,not_after,authorized_identity_id,authorized_fingerprint,authorized_generation,authorized_not_after) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$3,$4,$2,$8) ON CONFLICT(device_id) DO UPDATE SET
 authorized_identity_id=CASE WHEN ios_relay_identities.generation=EXCLUDED.generation THEN ios_relay_identities.authorized_identity_id ELSE EXCLUDED.identity_id END,
 authorized_fingerprint=CASE WHEN ios_relay_identities.generation=EXCLUDED.generation THEN ios_relay_identities.authorized_fingerprint ELSE EXCLUDED.fingerprint END,
 authorized_generation=EXCLUDED.generation,
 authorized_not_after=CASE WHEN ios_relay_identities.generation=EXCLUDED.generation THEN ios_relay_identities.authorized_not_after ELSE EXCLUDED.not_after END,
 generation=EXCLUDED.generation,identity_id=EXCLUDED.identity_id,fingerprint=EXCLUDED.fingerprint,certificate=EXCLUDED.certificate,material_ciphertext=EXCLUDED.material_ciphertext,material_key_version=EXCLUDED.material_key_version,not_after=EXCLUDED.not_after,created_at=now()`, id, generation, material.ID, material.Fingerprint, material.Certificate, sealed.Ciphertext, sealed.Version, material.NotAfter)
	return material, err
}
func relayDesiredIdentity(ctx context.Context, exec sqlExecutor, id uuid.UUID) (string, error) {
	var revision string
	err := exec.QueryRow(ctx, `SELECT i.fingerprint FROM ios_relay_identities i JOIN devices d ON d.id=i.device_id AND d.ios_enrollment_generation=i.generation WHERE i.device_id=$1`, id).Scan(&revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return revision, err
}

func sealRelayInstall(ctx context.Context, exec sqlExecutor, id uuid.UUID, enrollment string, d relayconfig.Desired, material relayidentity.Material) (mdmCommandResult, []byte, error) {
	profile, err := relayconfig.BuildProfile(d, material.PKCS12, material.Password, material.ID)
	if err != nil {
		return mdmCommandResult{}, nil, err
	}
	commandID := uuid.New()
	raw := replaceCommandUUID(InstallProfileCommandPlist(profile), commandID.String())
	keys, err := relayKeys()
	if err != nil {
		return mdmCommandResult{}, nil, err
	}
	sealed, err := relaysecure.SealCommand(keys, commandID.String(), enrollment, d.Revision(), raw)
	if err != nil {
		return mdmCommandResult{}, nil, err
	}
	_, err = exec.Exec(ctx, `INSERT INTO mdm_commands(id,device_id,enrollment_id,command_uuid,request_type,purpose,profile_identifier,desired_revision,plist,state,created_at,relay_desired_hash,relay_identity_id) VALUES($1,$2,$3,$4,'InstallProfile',$5,$6,0,$7,'pending',now(),$8,$9)`, uuid.New(), id, enrollment, commandID, relayPurpose, relayconfig.Identifier, string(sealed), d.Revision(), material.ID)
	return mdmCommandResult{CommandUUID: commandID, RequestType: "InstallProfile"}, sealed, err
}
