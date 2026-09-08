package api

import (
	_ "embed"
	"encoding/json"
	"net/http"
)

//go:embed incident_push_messages.json
var incidentPushMessages []byte

func incidentPushText(locale, audience string) (string, string) {
	var messages map[string]map[string]struct{ Title, Body string }
	if err := json.Unmarshal(incidentPushMessages, &messages); err != nil {
		return "Vidi", ""
	}
	if messages[locale] == nil {
		locale = "en"
	}
	m := messages[locale][audience]
	return m.Title, m.Body
}

func HandleIncidentLocale(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Locale string `json:"locale"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 256)
	if decodeSingleJSON(r, &body) != nil || !oneOf(body.Locale, "en", "tr") {
		http.Error(w, "invalid locale", 400)
		return
	}
	_, err := dbForContext(r.Context()).Exec(r.Context(), `INSERT INTO incident_user_locales(user_id,locale) VALUES($1,$2) ON CONFLICT(user_id) DO UPDATE SET locale=excluded.locale`, teacherFromCtx(r.Context()).ID, body.Locale)
	if err != nil {
		http.Error(w, "locale unavailable", 500)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}
