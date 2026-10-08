package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"regexp"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

const mediaAssetBodyLimit = 256 * 1024

// Artwork is at most 480x480 (480x270 for a 16:9 video thumbnail); app icons
// and older app versions send at most 160x160.
const mediaAssetMaxSide = 480

var mediaAssetHashPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
var errMediaAssetUnreferenced = errors.New("media asset not yet referenced")

func validMediaAssetHash(hash string) bool { return mediaAssetHashPattern.MatchString(hash) }

// Bounds are inspected before decoding, so hostile dimensions cannot allocate
// a full image. Decode still runs to reject truncated or otherwise invalid data.
func validateMediaAsset(body []byte, hash, mime string) (image.Config, error) {
	invalid := errors.New("invalid media asset")
	if !validMediaAssetHash(hash) || len(body) == 0 || len(body) > mediaAssetBodyLimit {
		return image.Config{}, invalid
	}
	digest := sha256.Sum256(body)
	if hex.EncodeToString(digest[:]) != hash {
		return image.Config{}, invalid
	}
	decodeConfig, decode := jpeg.DecodeConfig, jpeg.Decode
	switch mime {
	case "image/jpeg":
	case "image/png":
		decodeConfig, decode = png.DecodeConfig, png.Decode
	default:
		return image.Config{}, invalid
	}
	config, err := decodeConfig(bytes.NewReader(body))
	if err != nil || config.Width < 1 || config.Height < 1 || config.Width > mediaAssetMaxSide || config.Height > mediaAssetMaxSide {
		return image.Config{}, invalid
	}
	if _, err = decode(bytes.NewReader(body)); err != nil {
		return image.Config{}, invalid
	}
	return config, nil
}

func HandleMediaAssetCheckin(w http.ResponseWriter, r *http.Request) {
	deviceID, ok := deviceIDFromCheckin(w, r)
	if !ok {
		return
	}
	generation, err := uuid.Parse(r.Header.Get("X-Vidi-Enrollment-Generation"))
	if err != nil || generation == uuid.Nil {
		http.Error(w, "invalid enrollment generation", http.StatusBadRequest)
		return
	}
	hash := chi.URLParam(r, "sha256")
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, mediaAssetBodyLimit))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "asset too large", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "invalid body", http.StatusBadRequest)
		}
		return
	}
	mime := r.Header.Get("Content-Type")
	config, err := validateMediaAsset(body, hash, mime)
	if err != nil {
		http.Error(w, "invalid media asset", http.StatusBadRequest)
		return
	}
	created := false
	err = withDBTransaction(r.Context(), func(executor sqlExecutor) error {
		if err := lockAndVerifyMediaDevice(r.Context(), executor, deviceID, generation); err != nil {
			return err
		}
		// Lock a retained reference against concurrent retention deletion.
		var reference uuid.UUID
		err := executor.QueryRow(r.Context(), `SELECT id FROM media_activities
            WHERE device_id = $1 AND last_ended_at >= $3
              AND (artwork_sha256 = $2 OR app_icon_sha256 = $2)
            LIMIT 1 FOR SHARE`, deviceID, hash, time.Now().UTC().Add(-mediaActivityRetention)).Scan(&reference)
		if isNoRows(err) {
			return errMediaAssetUnreferenced
		}
		if err != nil {
			return err
		}
		tag, err := executor.Exec(r.Context(), `INSERT INTO media_activity_assets
            (device_id, sha256, mime_type, width, height, byte_size, body)
            VALUES ($1, $2, $3, $4, $5, $6, $7)
            ON CONFLICT (device_id, sha256) DO NOTHING`, deviceID, hash, mime, config.Width, config.Height, len(body), body)
		if err == nil {
			created = tag.RowsAffected() > 0
		}
		return err
	})
	switch {
	case errors.Is(err, errMediaActivityStaleGeneration):
		http.Error(w, "stale enrollment generation", http.StatusConflict)
	case errors.Is(err, errMediaActivityDeviceNotFound):
		http.Error(w, "device not found", http.StatusNotFound)
	case errors.Is(err, errMediaAssetUnreferenced):
		http.Error(w, "asset not yet referenced", http.StatusTooEarly)
	case err != nil:
		http.Error(w, "asset persistence unavailable", http.StatusServiceUnavailable)
	case created:
		w.WriteHeader(http.StatusCreated)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
