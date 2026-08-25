package api

import (
	"net/http"
	"net/url"
	"testing"
)

func TestIsTeacherMutation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		method string
		path   string
		want   bool
	}{
		{"post teacher route", http.MethodPost, "/api/teacher/devices/abc/lock", true},
		{"put teacher route", http.MethodPut, "/api/teacher/categories/ads", true},
		{"patch teacher route", http.MethodPatch, "/api/teacher/future-setting", true},
		{"delete teacher route", http.MethodDelete, "/api/teacher/blocks/abc", true},
		{"read is not activity", http.MethodGet, "/api/teacher/devices", false},
		{"head is not activity", http.MethodHead, "/api/teacher/devices", false},
		{"non teacher mutation", http.MethodPost, "/api/mdm/checkin", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := &http.Request{Method: tt.method, URL: &url.URL{Path: tt.path}}
			if got := isTeacherMutation(r); got != tt.want {
				t.Fatalf("isTeacherMutation(%s %s) = %v, want %v", tt.method, tt.path, got, tt.want)
			}
		})
	}
}
