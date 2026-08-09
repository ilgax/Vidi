package api

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestBatteryLevelFromFields_UsesAppleFraction(t *testing.T) {
	cases := []struct {
		name  string
		value any
		want  *float64
	}{
		{name: "empty", value: nil, want: nil},
		{name: "zero", value: float64(0), want: float64Ptr(0)},
		{name: "full", value: float64(1), want: float64Ptr(1)},
		{name: "eighty four percent", value: float64(0.84), want: float64Ptr(0.84)},
		{name: "unknown sentinel", value: float64(-1), want: nil},
		{name: "legacy integer percent", value: 84, want: nil},
		{name: "nan", value: math.NaN(), want: nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := batteryLevelFromFields(map[string]any{"BatteryLevel": tc.value})
			if tc.want == nil {
				assert.Nil(t, got)
				return
			}
			if assert.NotNil(t, got) {
				assert.InDelta(t, *tc.want, *got, 0.000001)
			}
		})
	}
}

func float64Ptr(value float64) *float64 {
	return &value
}
