package api

import (
	"embed"
	"fmt"
	"net/http"

	"github.com/go-chi/chi/v5"
)

//go:embed assets/webclip_icon.png
var webclipIconPNGBytes []byte

//go:embed assets/vidi.css assets/vidi.js
var webClipStaticAssets embed.FS

// webClipIconPNG returns the embedded Vidi Web Clip square PNG (180x180)
// derived from the product launcher artwork.
func webClipIconPNG() ([]byte, error) {
	if len(webclipIconPNGBytes) == 0 {
		return nil, fmt.Errorf("embedded web clip icon missing")
	}
	return webclipIconPNGBytes, nil
}

// HandleFixIssueStatic serves the fixed same-origin assets used by the Repair
// Web Clip page. The assets contain no device or repair credentials.
func HandleFixIssueStatic(w http.ResponseWriter, r *http.Request) {
	asset := chi.URLParam(r, "asset")
	contentType := ""
	switch asset {
	case "vidi.css":
		contentType = "text/css; charset=utf-8"
	case "vidi.js":
		contentType = "text/javascript; charset=utf-8"
	default:
		http.NotFound(w, r)
		return
	}
	data, err := webClipStaticAssets.ReadFile("assets/" + asset)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	_, _ = w.Write(data)
}
