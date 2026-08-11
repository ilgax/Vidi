package api

import (
	"encoding/base64"
	"testing"
)

func TestParseMDMRawPayloadAcceptsNanoMDMBase64AndOptionalFields(t *testing.T) {
	raw := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>MessageType</key><string>Authenticate</string>
<key>DeviceName</key><string>Class iPad</string>
<key>OSVersion</key><string>17.5.1</string>
<key>ModelName</key><string>iPad</string>
<key>ProductName</key><string>iPad11,6</string>
<key>Model</key><string>iPad11,6</string>
</dict></plist>`
	fields, err := parseMDMRawPayload(base64.StdEncoding.EncodeToString([]byte(raw)))
	if err != nil {
		t.Fatalf("parseMDMRawPayload failed: %v", err)
	}
	if fields["DeviceName"] != "Class iPad" || fields["OSVersion"] != "17.5.1" {
		t.Fatalf("parsed fields = %#v", fields)
	}
	if got := canonicalIOSInventoryFields(fields); got.Name != "Class iPad" || got.Model != "iPad (8th generation)" {
		t.Fatalf("canonical fields = %#v", got)
	}
}

func TestParseMDMRawPayloadRejectsMalformedPayloadWithoutReturningFields(t *testing.T) {
	fields, err := parseMDMRawPayload("not-a-plist")
	if err == nil || fields != nil {
		t.Fatalf("malformed payload = fields %#v err %v", fields, err)
	}
}
