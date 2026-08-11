package api

import "testing"

func TestResolveIOSModel(t *testing.T) {
	tests := []struct {
		name        string
		productName string
		modelName   string
		hardware    string
		want        string
	}{
		{name: "known hardware", productName: "iPhone", modelName: "iPhone", hardware: "iPhone13,2", want: "iPhone 12"},
		{name: "unknown hardware uses marketing name", productName: "iPhone 12 Pro", modelName: "iPhone", hardware: "iPhone99,9", want: "iPhone 12 Pro"},
		{name: "model fallback", productName: "iPad", modelName: "iPad Air", hardware: "iPad99,9", want: "iPad Air"},
		{name: "generic fallback", productName: "iPhone", modelName: "iPhone", hardware: "iPhone99,9", want: "iPhone"},
		{name: "missing", want: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolveIOSModel(tc.productName, tc.modelName, tc.hardware); got != tc.want {
				t.Fatalf("resolveIOSModel() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCanonicalIOSInventoryFieldsPreserveUsefulSemantics(t *testing.T) {
	fields := canonicalIOSInventoryFields(map[string]any{
		"DeviceName":  "  School iPad  ",
		"OSVersion":   "17.5.1",
		"ProductName": "iPad",
		"ModelName":   "iPad",
		"Model":       "iPad11,6",
	})
	if fields.Name != "School iPad" || fields.OSVersion != "17.5.1" || fields.Model != "iPad (8th generation)" {
		t.Fatalf("canonical fields = %#v", fields)
	}

	generic := canonicalIOSInventoryFields(map[string]any{"DeviceName": "iPhone", "ModelName": "iPhone"})
	if generic.Name != "" || generic.Model != "iPhone" {
		t.Fatalf("generic fields should not become a useful device name: %#v", generic)
	}
}
