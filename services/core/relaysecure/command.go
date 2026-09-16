package relaysecure

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Prefix is also used for narrowly scoped terminal-result scrubbing in NanoMDM.
const Prefix = "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<!--vidi-relay-sealed-v1-->\n"

var ErrCommand = errors.New("invalid encrypted relay command")

type Command struct {
	UUID       string `json:"uuid"`
	Enrollment string `json:"enrollment"`
	Revision   string `json:"revision"`
	Body       Sealed `json:"body"`
}

func (c Command) aad() string {
	return "vidi/relay/command/v1:" + c.UUID + ":" + c.Enrollment + ":" + c.Revision
}
func SealCommand(k *Keyring, id, enrollment, revision string, raw []byte) ([]byte, error) {
	c := Command{UUID: id, Enrollment: enrollment, Revision: revision}
	if id == "" || enrollment == "" || len(revision) != 64 {
		return nil, ErrCommand
	}
	var err error
	c.Body, err = k.Seal(raw, c.aad())
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(c)
	if err != nil {
		return nil, ErrCommand
	}
	var escaped bytes.Buffer
	if xml.EscapeText(&escaped, []byte(id)) != nil {
		return nil, ErrCommand
	}
	return []byte(Prefix + fmt.Sprintf(`<plist version="1.0"><dict><key>CommandUUID</key><string>%s</string><key>Command</key><dict><key>RequestType</key><string>InstallProfile</string><key>VidiRelaySealedCommand</key><string>%s</string></dict></dict></plist>`, escaped.String(), base64.StdEncoding.EncodeToString(data))), nil
}
func IsCommand(raw []byte) bool { return bytes.HasPrefix(raw, []byte(Prefix)) }

// OpenCommand binds the envelope to both the queued UUID and delivery enrollment.
// The caller additionally validates the decoded Apple command before delivery.
func OpenCommand(k *Keyring, encoded, id, enrollment string) ([]byte, error) {
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(data) > 1024*1024 {
		return nil, ErrCommand
	}
	var c Command
	if json.Unmarshal(data, &c) != nil || c.UUID != id || c.Enrollment != enrollment || len(c.Revision) != 64 {
		return nil, ErrCommand
	}
	return k.Open(c.Body, c.aad())
}

// DecodeEnvelope accepts only the canonical ciphertext-only XML shape. This
// prevents a prefix from disguising a plaintext InstallProfile at Core's gate.
func DecodeEnvelope(raw []byte) (Command, error) {
	const start = `<plist version="1.0"><dict><key>CommandUUID</key><string>`
	const middle = `</string><key>Command</key><dict><key>RequestType</key><string>InstallProfile</string><key>VidiRelaySealedCommand</key><string>`
	const end = `</string></dict></dict></plist>`
	text := string(raw)
	if !strings.HasPrefix(text, Prefix+start) || !strings.HasSuffix(text, end) {
		return Command{}, ErrCommand
	}
	parts := strings.Split(strings.TrimSuffix(strings.TrimPrefix(text, Prefix+start), end), middle)
	if len(parts) != 2 || !regexp.MustCompile(`^[a-zA-Z0-9_-]{1,127}$`).MatchString(parts[0]) {
		return Command{}, ErrCommand
	}
	data, err := base64.StdEncoding.DecodeString(parts[1])
	if err != nil {
		return Command{}, ErrCommand
	}
	var c Command
	if json.Unmarshal(data, &c) != nil || c.UUID != parts[0] || c.Enrollment == "" || len(c.Revision) != 64 {
		return Command{}, ErrCommand
	}
	return c, nil
}
