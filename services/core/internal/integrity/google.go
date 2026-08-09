package integrity

import (
	"context"
	"encoding/base64"
	"log/slog"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
	"google.golang.org/api/option"
	"google.golang.org/api/playintegrity/v1"
)

// oauth2TokenSource is the narrow authentication surface the live decoder
// needs; tests inject a fake service instead.
type oauth2TokenSource interface {
	Token() (*oauth2.Token, error)
}

// playintegrityService is the live Google API client surface (minimal,
// testable without network).
type playintegrityService interface {
	decode(ctx context.Context, packageName, token string) (*Payload, error)
}

// newPlayIntegrityService builds the live Play Integrity API client from a
// Google service-account JSON payload. The credentials never leave the server.
func newPlayIntegrityService(credBytes []byte) (playintegrityService, error) {
	cfg, err := google.JWTConfigFromJSON(credBytes, "https://www.googleapis.com/auth/playintegrity")
	if err != nil {
		return nil, err
	}
	svc, err := playintegrity.NewService(
		context.Background(),
		option.WithTokenSource(cfg.TokenSource(context.Background())),
	)
	if err != nil {
		return nil, err
	}
	return &liveService{svc: svc}, nil
}

// liveService adapts google.golang.org/api/playintegrity/v1 to the local
// Decoder surface.
type liveService struct {
	svc *playintegrity.Service
}

func (l *liveService) decode(ctx context.Context, packageName, token string) (*Payload, error) {
	req := &playintegrity.DecodeIntegrityTokenRequest{
		IntegrityToken: token,
	}
	resp, err := l.svc.V1.DecodeIntegrityToken(packageName, req).Context(ctx).Do()
	if err != nil {
		return nil, err
	}
	if resp == nil || resp.TokenPayloadExternal == nil {
		return nil, nil // defensive; Do returns errors instead
	}
	return convertPlayPayload(resp.TokenPayloadExternal), nil
}

func convertPlayPayload(p *playintegrity.TokenPayloadExternal) *Payload {
	out := &Payload{}
	if p == nil {
		return out
	}
	if r := p.RequestDetails; r != nil {
		out.PackageName = r.RequestPackageName
		out.RequestHash = r.RequestHash
		out.TimestampMillis = r.TimestampMillis
	}
	if a := p.AppIntegrity; a != nil {
		out.AppRecognition = a.AppRecognitionVerdict
		for _, d := range a.CertificateSha256Digest {
			// Google returns base64 (web-safe) digests; decode to canonical
			// raw bytes and re-encode as standard base64 so the value is
			// predictable to compare against the APK signature.
			if raw, err := base64.RawURLEncoding.DecodeString(d); err == nil {
				out.CertificateDigests = append(out.CertificateDigests, base64.StdEncoding.EncodeToString(raw))
			} else {
				out.CertificateDigests = append(out.CertificateDigests, d)
			}
		}
		out.VersionCode = a.VersionCode
	}
	if d := p.DeviceIntegrity; d != nil {
		out.DeviceRecognition = append([]string(nil), d.DeviceRecognitionVerdict...)
	}
	return out
}

var _ = slog.Debug // keep slog available for diagnostics in this boundary
