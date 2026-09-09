package api

import (
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

// ── Apple MDM command plist builders ──────────────────────────────────────────
//
// NanoMDM v0.9.0 (pinned commit 54b9eaf) accepts raw Apple MDM command plists
// as the body of PUT /v1/enqueue/{enrollmentID}. The envelope is the standard
// Command/CommandUUID/RequestType plist; NanoMDM decodes it through
// mdm.DecodeCommand which requires a non-empty CommandUUID and RequestType.
// SignMessage stays absent from the enrollment profile (cert-header auth), so
// no command carries a signature either.

// commandPlist renders the standard MDM command envelope for requestType with
// a freshly generated CommandUUID. extra is rendered verbatim inside the
// Command dict as additional plist content.
func commandPlist(requestType string, extra string) []byte {
	return []byte(fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Command</key>
	<dict>
		<key>RequestType</key>
		<string>%s</string>%s
	</dict>
	<key>CommandUUID</key>
	<string>%s</string>
</dict>
</plist>
`, requestType, indentExtra(extra), uuid.New().String()))
}

// indentExtra indents an already dict-layout snippet (key on its own line,
// value on the next) to sit inside the Command dict body.
func indentExtra(extra string) string {
	if extra == "" {
		return ""
	}
	var b strings.Builder
	for _, line := range strings.Split(strings.TrimRight(extra, "\n"), "\n") {
		b.WriteString("\n\t\t")
		b.WriteString(line)
	}
	return b.String()
}

// DeviceLockCommandPlist renders a DeviceLock command plist using only the
// Apple-documented Message and PhoneNumber fields that Vidi currently needs.
func DeviceLockCommandPlist(message, phoneNumber string) []byte {
	var extra strings.Builder
	if message != "" {
		extra.WriteString("<key>Message</key>\n<string>" + plistEscape(message) + "</string>\n")
	}
	if phoneNumber != "" {
		extra.WriteString("<key>PhoneNumber</key>\n<string>" + plistEscape(phoneNumber) + "</string>\n")
	}
	return commandPlist("DeviceLock", extra.String())
}

// ProfileListCommandPlist renders a ProfileList command plist.
func ProfileListCommandPlist() []byte {
	return commandPlist("ProfileList", "")
}

// DeviceInformationCommandPlist renders a DeviceInformation command plist
// requesting only the Vidi-relevant fields. Identifiers and cellular fields a
// student-owned unsupervised device does not need are deliberately omitted.
func DeviceInformationCommandPlist() []byte {
	return commandPlist("DeviceInformation", `
		<key>Queries</key>
		<array>
			<string>DeviceName</string>
			<string>OSVersion</string>
			<string>BuildVersion</string>
			<string>ModelName</string>
			<string>Model</string>
			<string>ProductName</string>
			<string>BatteryLevel</string>
			<string>DeviceCapacity</string>
			<string>AvailableDeviceCapacity</string>
		</array>`)
}

// InstalledApplicationListCommandPlist renders an InstalledApplicationList
// command plist requesting only the inexpensive identifying fields.
func InstalledApplicationListCommandPlist() []byte {
	return commandPlist("InstalledApplicationList", `
		<key>Items</key>
		<array>
			<string>Identifier</string>
			<string>Name</string>
			<string>ShortVersion</string>
			<string>Version</string>
		</array>`)
}

// InstallProfileCommandPlist wraps a profile plist in an InstallProfile
// command. The payload must come from a trusted Vidi builder — the NanoMDM
// enqueue API is never exposed with arbitrary profile content.
func InstallProfileCommandPlist(profilePlist []byte) []byte {
	return commandPlist("InstallProfile", "\n\t\t<key>Payload</key>\n\t\t<data>\n\t\t"+
		base64Lines(string(profilePlist))+"\n\t\t</data>")
}

// RemoveProfileCommandPlist renders the documented RemoveProfile command for
// the profile's PayloadIdentifier. Apple does not define PayloadUUID in this
// command; the identifier is the only profile selector Vidi needs.
func RemoveProfileCommandPlist(identifier string) []byte {
	extra := "<key>Identifier</key>\n<string>" + plistEscape(identifier) + "</string>\n"
	return commandPlist("RemoveProfile", extra)
}

// validIOSBundleID enforces Apple's documented bundle identifier syntax:
// a reverse-DNS string of dot-separated components, where each component is a
// non-empty run of the documented alphanumeric-plus-hyphen character set.
// Apple's rule permits alphanumerics (A–Z, a–z, 0–9), hyphens, and periods; it
// does not require a leading letter, so a numeric-leading component such as
// "com.vendor.3dapp" is legitimate. Whitespace, slashes, empty components, and
// other punctuation are rejected.
func validIOSBundleID(value string) error {
	value = strings.TrimSpace(value)
	if len(value) == 0 || len(value) > 255 || strings.ContainsAny(value, " \t\r\n/") || !strings.Contains(value, ".") {
		return fmt.Errorf("invalid iOS bundle identifier")
	}
	for _, part := range strings.Split(value, ".") {
		if part == "" {
			return fmt.Errorf("invalid iOS bundle identifier")
		}
		for _, r := range part {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' {
				continue
			}
			return fmt.Errorf("invalid iOS bundle identifier")
		}
	}
	return nil
}

// base64Lines renders base64 data wrapped in 64-character lines, matching the
// Apple plist convention for embedded data payloads.
func base64Lines(raw string) string {
	const width = 64
	enc := base64.StdEncoding.EncodeToString([]byte(raw))
	var b strings.Builder
	for len(enc) > 0 {
		n := width
		if len(enc) < n {
			n = len(enc)
		}
		b.WriteString(enc[:n])
		b.WriteString("\n")
		enc = enc[n:]
	}
	return strings.TrimRight(b.String(), "\n")
}

// plistEscape escapes a string for inclusion in an Apple plist. The command
// layer only ever embeds Vidi-owned short strings (device names and lock
// messages come through the authenticated teacher endpoint), but escaping
// keeps any future user-controlled value well-formed.
func plistEscape(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '"':
			b.WriteString("&quot;")
		case '\'':
			b.WriteString("&apos;")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
