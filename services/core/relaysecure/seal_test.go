package relaysecure

import (
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
)

func testKeys(t *testing.T, active string, retain bool) *Keyring {
	t.Helper()
	entries := fmt.Sprintf(`"%s":"%s"`, active, base64.StdEncoding.EncodeToString([]byte(strings.Repeat(active[:1], 32))))
	if retain && active != "a" {
		entries += `,"a":"` + base64.StdEncoding.EncodeToString([]byte(strings.Repeat("a", 32))) + `"`
	}
	k, err := Parse([]byte(`{"active":"` + active + `","keys":{` + entries + `}}`))
	if err != nil {
		t.Fatal(err)
	}
	return k
}
func TestStorageKeyRotationAndBinding(t *testing.T) {
	first := testKeys(t, "a", false)
	sealed, err := first.Seal([]byte("private relay material"), "device:enrollment:identity")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(sealed.Ciphertext), "private relay material") {
		t.Fatal("plaintext stored")
	}
	retained := testKeys(t, "b", true)
	got, err := retained.Open(sealed, "device:enrollment:identity")
	if err != nil || string(got) != "private relay material" {
		t.Fatal("rotation lost retained key")
	}
	for _, context := range []string{"different-device", "different-purpose"} {
		if _, err = retained.Open(sealed, context); err == nil {
			t.Fatal("AAD not bound")
		}
	}
	if _, err = testKeys(t, "b", false).Open(sealed, "device:enrollment:identity"); err == nil {
		t.Fatal("missing version accepted")
	}
	sealed.Ciphertext[len(sealed.Ciphertext)-1] ^= 1
	if _, err = first.Open(sealed, "device:enrollment:identity"); err == nil {
		t.Fatal("tampering accepted")
	}
}
func TestCommandEnvelopeNoPlaintext(t *testing.T) {
	key := testKeys(t, "a", false)
	body, err := SealCommand(key, "command", "enrollment", strings.Repeat("1", 64), []byte("secret-key"))
	if err != nil {
		t.Fatal(err)
	}
	if !IsCommand(body) || strings.Contains(string(body), "secret-key") {
		t.Fatal("invalid storage envelope")
	}
	marker := "<key>VidiRelaySealedCommand</key><string>"
	encoded := strings.Split(strings.Split(string(body), marker)[1], "</string>")[0]
	plain, err := OpenCommand(key, encoded, "command", "enrollment")
	if err != nil || string(plain) != "secret-key" {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{{"other", "enrollment"}, {"command", "other"}} {
		if _, err = OpenCommand(key, encoded, pair[0], pair[1]); err == nil {
			t.Fatal("binding accepted")
		}
	}
}
