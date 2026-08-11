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
		{name: "realistic iPhone inventory", productName: "iPhone13,2", modelName: "iPhone", hardware: "MGJ53LL/A", want: "iPhone 12"},
		{name: "realistic iPad inventory", productName: "iPad11,6", modelName: "iPad", hardware: "MYL92LL/A", want: "iPad (8th generation)"},
		{name: "unknown future product name wins", productName: "iPhone99,9", modelName: "iPhone 99 Pro", hardware: "PART-1", want: "iPhone99,9"},
		{name: "generic product uses useful model name", productName: "iPhone", modelName: "iPhone 12 Pro", hardware: "MGJ53LL/A", want: "iPhone 12 Pro"},
		{name: "generic product fallback", productName: "iPhone", modelName: "iPhone", hardware: "MGJ53LL/A", want: "iPhone"},
		{name: "last resort retail model", productName: "", modelName: "", hardware: "MGJ53LL/A", want: "MGJ53LL/A"},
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
		"ProductName": "iPad11,6",
		"ModelName":   "iPad",
		"Model":       "MYL92LL/A",
	})
	if fields.Name != "School iPad" || fields.OSVersion != "17.5.1" || fields.Model != "iPad (8th generation)" {
		t.Fatalf("canonical fields = %#v", fields)
	}

	generic := canonicalIOSInventoryFields(map[string]any{"DeviceName": "iPhone", "ModelName": "iPhone"})
	if generic.Name != "" || generic.Model != "iPhone" {
		t.Fatalf("generic fields should not become a useful device name: %#v", generic)
	}
}
