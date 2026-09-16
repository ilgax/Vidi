package api

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

const CommandPurposeIOSAppCompliance = "ios:AppCompliance"
const iosComplianceIncident = "ios_restricted_app_installed"
const complianceGrace = 15 * time.Minute
const complianceMaxApps = 200

// Only the active key encrypts; retained versions decrypt existing enrollments.
type complianceKeys struct {
	active string
	keys   map[string]cipher.AEAD
}

// ValidateIOSComplianceConfiguration shares the worker's cryptographic checks
// without connecting to databases, generating seeds or starting background work.
// Retained enrollment key versions are additionally checked at worker startup.
func ValidateIOSComplianceConfiguration() error {
	_, err := loadComplianceKeys()
	return err
}

func loadComplianceKeys() (complianceKeys, error) {
	var encoded map[string]string
	active := os.Getenv("IOS_COMPLIANCE_ACTIVE_KEY")
	if active == "" || json.Unmarshal([]byte(os.Getenv("IOS_COMPLIANCE_KEYS")), &encoded) != nil {
		return complianceKeys{}, fmt.Errorf("IOS_COMPLIANCE_ACTIVE_KEY and IOS_COMPLIANCE_KEYS are required")
	}
	k := complianceKeys{active: active, keys: map[string]cipher.AEAD{}}
	for version, value := range encoded {
		raw, err := base64.StdEncoding.DecodeString(value)
		if err != nil || len(raw) != 32 || len(version) < 1 || len(version) > 32 {
			return complianceKeys{}, fmt.Errorf("invalid compliance encryption key configuration")
		}
		block, err := aes.NewCipher(raw)
		if err != nil {
			return k, fmt.Errorf("invalid compliance encryption key")
		}
		aead, err := cipher.NewGCM(block)
		if err != nil {
			return k, err
		}
		k.keys[version] = aead
	}
	if k.keys[active] == nil {
		return k, fmt.Errorf("active compliance key version missing")
	}
	return k, nil
}

func complianceAAD(device, generation uuid.UUID) []byte {
	return []byte("vidi/ios-app-compliance/seed/v1:" + device.String() + ":" + generation.String())
}

func (k complianceKeys) seal(device, generation uuid.UUID) ([]byte, string, error) {
	seed := make([]byte, 32)
	if _, err := rand.Read(seed); err != nil {
		return nil, "", err
	}
	aead := k.keys[k.active]
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, "", err
	}
	hash := sha256.Sum256(seed)
	return aead.Seal(nonce, nonce, seed, complianceAAD(device, generation)), hex.EncodeToString(hash[:8]), nil
}

func (k complianceKeys) open(device, generation uuid.UUID, version string, encrypted []byte) ([]byte, error) {
	aead := k.keys[version]
	if aead == nil || len(encrypted) < aead.NonceSize() {
		return nil, fmt.Errorf("compliance seed key unavailable")
	}
	seed, err := aead.Open(nil, encrypted[:aead.NonceSize()], encrypted[aead.NonceSize():], complianceAAD(device, generation))
	if err != nil || len(seed) != 32 {
		return nil, fmt.Errorf("compliance seed authentication failed")
	}
	return seed, nil
}

func complianceSlot(seed []byte, generation uuid.UUID, hour int64) time.Time {
	mac := hmac.New(sha256.New, seed)
	_, _ = mac.Write([]byte("vidi/ios-app-compliance/v1:" + generation.String() + ":" + strconv.FormatInt(hour, 10)))
	digest := mac.Sum(nil)
	return time.Unix(hour*3600+int64(binary.BigEndian.Uint64(digest[:8])%3600), 0).UTC()
}

func complianceOverdue(due *time.Time, now time.Time) bool {
	return due != nil && !now.Before(due.Add(complianceGrace))
}

func complianceCanProveAbsence(visibility, identifier, osVersion string) bool {
	if visibility != "device" {
		return false
	}
	// Apple's app-list command only includes system apps beginning with iOS 26.
	if strings.HasPrefix(strings.ToLower(identifier), "com.apple.") {
		major, err := strconv.Atoi(strings.SplitN(osVersion, ".", 2)[0])
		return err == nil && major >= 26
	}
	return true
}

func compliancePolicy(ctx context.Context, device uuid.UUID, now time.Time) (map[string]string, string, error) {
	policy, err := appBlockPolicyForDevice(ctx, device)
	if err != nil {
		return nil, "", err
	}
	apps := map[string]string{}
	for _, app := range policy.Apps {
		if !app.AlwaysBlock && (app.TemporaryBlockUntil == nil || !app.TemporaryBlockUntil.After(now)) {
			continue
		}
		id, err := appBlockIdentifier(appBlockIOS, app.PackageName)
		if err != nil {
			return nil, "", fmt.Errorf("invalid stored iOS app identifier")
		}
		label := appBlockLimitString(strings.TrimSpace(derefString(app.AppLabel)), 128)
		if label == "" {
			label = id
		}
		apps[id] = label
	}
	if len(apps) > complianceMaxApps {
		return nil, "", fmt.Errorf("compliance policy exceeds identifier limit")
	}
	raw, err := json.Marshal(apps)
	if err != nil {
		return nil, "", err
	}
	hash := sha256.Sum256(raw)
	return apps, hex.EncodeToString(hash[:]), nil
}

func IOSAppComplianceCommandPlist(identifiers []string) ([]byte, error) {
	if len(identifiers) == 0 || len(identifiers) > complianceMaxApps {
		return nil, fmt.Errorf("nonempty bounded compliance scope required")
	}
	ids := append([]string(nil), identifiers...)
	sort.Strings(ids)
	var body strings.Builder
	body.WriteString("<key>Identifiers</key><array>")
	previous := ""
	for _, id := range ids {
		valid, err := appBlockIdentifier(appBlockIOS, id)
		if err != nil || valid != id || id == previous {
			return nil, fmt.Errorf("invalid compliance identifier scope")
		}
		previous = id
		body.WriteString("<string>" + plistEscape(id) + "</string>")
	}
	body.WriteString("</array><key>Items</key><array><string>Identifier</string><string>Name</string><string>Installing</string><string>AppStoreVendable</string><string>DistributorIdentifier</string><string>AdHocCodeSigned</string><string>BetaApp</string></array>")
	return commandPlist("InstalledApplicationList", body.String()), nil
}

type complianceEvidence struct {
	Name        string `json:"name"`
	Observation string `json:"observation"`
}

// Any malformed or unexpected item rejects the snapshot; it can never disappear
// through a permissive decoder and turn into absence.
func complianceReport(report commandReport, requested map[string]string) (map[string]complianceEvidence, error) {
	if !report.InstalledAppsPresent || len(requested) == 0 || len(report.InstalledApps) > len(requested) {
		return nil, fmt.Errorf("invalid compliance response scope")
	}
	result := map[string]complianceEvidence{}
	for _, app := range report.InstalledApps {
		label, ok := requested[app.Identifier]
		if !ok || app.Identifier == "" {
			return nil, fmt.Errorf("unexpected compliance response identifier")
		}
		if _, exists := result[app.Identifier]; exists {
			return nil, fmt.Errorf("duplicate compliance response identifier")
		}
		if strings.TrimSpace(app.Name) != "" {
			label = appBlockLimitString(strings.TrimSpace(app.Name), 128)
		}
		observation := "present"
		if app.Installing {
			observation = "installing"
		}
		result[app.Identifier] = complianceEvidence{Name: label, Observation: observation}
	}
	for id, label := range requested {
		if _, ok := result[id]; !ok {
			result[id] = complianceEvidence{Name: label, Observation: "absent"}
		}
	}
	return result, nil
}
