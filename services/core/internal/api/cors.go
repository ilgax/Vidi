package api

import (
	"net/http"
	"os"
	"strings"
)

// corsAllowedOrigins parses exact browser origins from the deployment
// configuration. There is no wildcard support: an unset, empty, or "*" entry
// never matches a real origin, so an unconfigured list fails closed.
func corsAllowedOrigins() map[string]struct{} {
	allowed := map[string]struct{}{}
	for _, origin := range strings.Split(os.Getenv("CORS_ORIGINS"), ",") {
		origin = strings.TrimRight(strings.TrimSpace(origin), "/")
		if origin == "" || origin == "*" {
			continue
		}
		allowed[origin] = struct{}{}
	}
	return allowed
}

// CORS lets approved dashboard origins call Core-owned HTTP APIs
// cross-origin. The canonical Vidi origin and the alternate personalized
// frontend origin are configured explicitly. Unknown origins receive no CORS
// headers and a forbidden preflight, so a browser request fails closed; no
// wildcard or credential reflection is introduced.
func CORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := strings.TrimRight(strings.TrimSpace(r.Header.Get("Origin")), "/")
		if origin == "" {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Add("Vary", "Origin")

		if _, ok := corsAllowedOrigins()[origin]; !ok {
			if isCORSPreflight(r) {
				http.Error(w, "origin not allowed", http.StatusForbidden)
				return
			}
			next.ServeHTTP(w, r)
			return
		}

		w.Header().Set("Access-Control-Allow-Origin", origin)
		if isCORSPreflight(r) {
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			if requested := strings.TrimSpace(r.Header.Get("Access-Control-Request-Headers")); requested != "" {
				w.Header().Set("Access-Control-Allow-Headers", requested)
			}
			w.Header().Set("Access-Control-Max-Age", "600")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isCORSPreflight(r *http.Request) bool {
	return r.Method == http.MethodOptions &&
		r.Header.Get("Access-Control-Request-Method") != ""
}
