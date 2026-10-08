package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/jpeg"
	"image/png"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"core/internal/security"
)

func mediaImage(t *testing.T, mime string, width, height int) ([]byte, string) {
	t.Helper()
	var buffer bytes.Buffer
	bitmap := image.NewRGBA(image.Rect(0, 0, width, height))
	var err error
	if mime == "image/png" {
		err = png.Encode(&buffer, bitmap)
	} else {
		err = jpeg.Encode(&buffer, bitmap, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	body := buffer.Bytes()
	hash := sha256.Sum256(body)
	return body, hex.EncodeToString(hash[:])
}

func TestMediaAssetValidation(t *testing.T) {
	for _, mime := range []string{"image/jpeg", "image/png"} {
		t.Run(mime, func(t *testing.T) {
			body, hash := mediaImage(t, mime, 160, 90)
			config, err := validateMediaAsset(body, hash, mime)
			if err != nil || config.Width != 160 || config.Height != 90 {
				t.Fatalf("config=%v err=%v", config, err)
			}
			for _, test := range []struct {
				name, hash, mime string
				body             []byte
			}{
				{"hash mismatch", strings.Repeat("0", 64), mime, body},
				{"uppercase", strings.ToUpper(hash), mime, body},
				{"short hash", "abc", mime, body},
				{"unsupported MIME", hash, "image/webp", body},
				{"MIME parameters", hash, mime + "; charset=utf-8", body},
				{"wrong MIME", hash, map[string]string{"image/png": "image/jpeg", "image/jpeg": "image/png"}[mime], body},
			} {
				t.Run(test.name, func(t *testing.T) {
					if _, err := validateMediaAsset(test.body, test.hash, test.mime); err == nil {
						t.Fatal("accepted invalid asset")
					}
				})
			}
			if wide, id := mediaImage(t, mime, 480, 270); func() bool { _, err := validateMediaAsset(wide, id, mime); return err != nil }() {
				t.Fatal("rejected a 480x270 video thumbnail")
			}
			for _, size := range [][2]int{{481, 1}, {1, 481}} {
				data, id := mediaImage(t, mime, size[0], size[1])
				if _, err := validateMediaAsset(data, id, mime); err == nil {
					t.Fatal("accepted large dimensions")
				}
			}
			// Correct hash of a truncated image must still fail full decoding.
			truncated := body[:len(body)-10]
			digest := sha256.Sum256(truncated)
			if _, err := validateMediaAsset(truncated, hex.EncodeToString(digest[:]), mime); err == nil {
				t.Fatal("accepted malformed image")
			}
		})
	}
}

func TestMediaAssetOversizedBody(t *testing.T) {
	t.Setenv("SECRET_KEY", "asset-test")
	token := security.GenerateDeviceToken(uuid.NewString(), "asset-test")
	request := httptest.NewRequest("PUT", "/assets/"+strings.Repeat("a", 64), bytes.NewReader(make([]byte, mediaAssetBodyLimit+1)))
	request.Header.Set("X-Device-ID", token)
	request.Header.Set("X-Vidi-Enrollment-Generation", uuid.NewString())
	request.Header.Set("Content-Type", "image/png")
	router := chi.NewRouter()
	router.Put("/assets/{sha256}", HandleMediaAssetCheckin)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != 413 {
		t.Fatalf("status=%d", response.Code)
	}
}

func TestMediaActivityHashValidationAndIdentity(t *testing.T) {
	now := time.Now().UTC()
	input := mediaTestInput(now)
	hash := strings.Repeat("a", 64)
	input.ArtworkSHA256, input.AppIconSHA256 = &hash, &hash
	normalized, _, ok := normalizeMediaActivity(input, uuid.New(), now)
	if !ok || normalized.ArtworkSHA256 == nil || *normalized.ArtworkSHA256 != hash {
		t.Fatal("lost hashes")
	}
	if mediaActivityIdentityConflicts(normalized.PackageName, normalized.Title, normalized) {
		t.Fatal("artwork changed identity")
	}
	for _, invalid := range []string{"", " " + hash, strings.ToUpper(hash), "abc"} {
		input.ArtworkSHA256 = &invalid
		if _, _, ok := normalizeMediaActivity(input, uuid.New(), now); ok {
			t.Fatalf("accepted %q", invalid)
		}
	}
}
