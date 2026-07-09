package main

import (
	"testing"
)

func TestValidateRequiredSecret(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name  string
		value string
		want  bool
	}{
		{name: "valid", value: "safe-secret", want: true},
		{name: "blank", value: "   "},
		{name: "short", value: "short"},
		{name: "known default", value: "ChangeThisInProduction"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := validateRequiredSecret("TEST_SECRET", tt.value)
			if (err == nil) != tt.want {
				t.Fatalf("validateRequiredSecret() error = %v, want success %v", err, tt.want)
			}
		})
	}
}
