package api

import (
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// ── Vidi Repair Web Clip profile ──────────────────────────────────────────────
//
// The Web Clip is a Vidi-managed extra profile installed through NanoMDM after
// enrollment (never inside the manually installed bootstrap mobileconfig).
// PayloadType com.apple.webClip.managed, full-screen, non-removable label
// "Vidi", and a square PNG icon embedded from go:embed assets. The URL is
// device-scoped via the repair capability token.

// fixIssuePublicBase is the public base URL under which the Fix Issue page is
// served. In production this is https://panel.umitylmz.com; the dev gateway
// exposes http://localhost:8000.
var fixIssuePublicBase = envOr("FIX_ISSUE_PUBLIC_BASE", "https://panel.umitylmz.com")

// buildRepairWebClipProfile renders the com.apple.webClip.managed profile
// plist pointing at the device's Fix Issue URL. The profile carries a stable
// top-level PayloadIdentifier with the device suffix so ProfileList can
// recognize an install for the same device.
func buildRepairWebClipProfile(repairURL string) ([]byte, error) {
	icon, err := webClipIconPNG()
	if err != nil {
		return nil, err
	}
	payloadUUID := uuid.New().String()
	profileUUID := uuid.New().String()
	identifier := "com.vidi.repair.webclip"
	_ = time.Now

	payload := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>PayloadType</key>
	<string>Configuration</string>
	<key>PayloadVersion</key>
	<integer>1</integer>
	<key>PayloadIdentifier</key>
	<string>%s</string>
	<key>PayloadUUID</key>
	<string>%s</string>
	<key>PayloadDisplayName</key>
	<string>Vidi</string>
	<key>PayloadDescription</key>
	<string>Vidi Device Health</string>
	<key>PayloadOrganization</key>
	<string>Vidi</string>
	<key>PayloadRemovalDisallowed</key>
	<false/>
	<key>PayloadContent</key>
	<array>
		<dict>
			<key>PayloadType</key>
			<string>com.apple.webClip.managed</string>
			<key>PayloadVersion</key>
			<integer>1</integer>
			<key>PayloadIdentifier</key>
			<string>%s.webclip</string>
			<key>PayloadUUID</key>
			<string>%s</string>
			<key>PayloadDisplayName</key>
			<string>Vidi</string>
			<key>PayloadDescription</key>
			<string>Vidi Device Health</string>
			<key>Label</key>
			<string>Vidi</string>
			<key>URL</key>
			<string>%s</string>
			<key>FullScreen</key>
			<true/>
			<key>Precomposed</key>
			<true/>
			<key>IsRemovable</key>
			<false/>
			<key>Icon</key>
			<data>%s</data>
		</dict>
	</array>
</dict>
</plist>
`, identifier, profileUUID, identifier, payloadUUID, escapeWebClipURL(repairURL),
		base64.StdEncoding.EncodeToString(icon))
	return []byte(payload), nil
}

// escapeWebClipURL keeps the embedded URL well-formed; the repair token is
// already URL-safe so this is a conservative guard.
func escapeWebClipURL(raw string) string {
	replacer := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\"", "&quot;")
	return replacer.Replace(raw)
}
