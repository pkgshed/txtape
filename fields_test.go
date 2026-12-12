package txtape

import (
	"reflect"
	"strings"
	"testing"
)

// TestParseFields checks how field lists split into positional values and key=value pairs.
func TestParseFields(t *testing.T) {
	tests := []struct {
		input string
		want  []field
	}{
		{"", nil},
		{" \t\r", nil},
		{"name", []field{{value: "name"}}},
		{"a, b", []field{{value: "a"}, {value: "b"}}},
		{"name, key=value", []field{{value: "name"}, {key: "key", value: "value"}}},
		{" key = value ,other=x ", []field{{key: "key", value: "value"}, {key: "other", value: "x"}}},
		{"k-1_x=~~~", []field{{key: "k-1_x", value: "~~~"}}},
		{"pci0000:00/0000:00:1f.2", []field{{value: "pci0000:00/0000:00:1f.2"}}},
		{"it's", []field{{value: "it's"}}},
		{`"a, b", k="x=y"`, []field{{value: "a, b"}, {key: "k", value: "x=y"}}},
		{`"é\t\"\\"`, []field{{value: "é\t\"\\"}}},
		{`""`, []field{{value: ""}}},
	}
	for _, tt := range tests {
		got, err := parseFields(tt.input)
		if err != nil {
			t.Errorf("parseFields(%q): %v", tt.input, err)
			continue
		}
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("parseFields(%q) = %#v, want %#v", tt.input, got, tt.want)
		}
	}
}

// TestParseFieldsErrors checks that malformed field lists are rejected with a reason.
func TestParseFieldsErrors(t *testing.T) {
	tests := []struct {
		input   string
		wantErr string
	}{
		{",", `missing value before ","`},
		{"a,,b", `missing value before ",b"`},
		{"=x", `missing value before "=x"`},
		{"a,", "trailing comma"},
		{"a b", `unexpected "b", want a comma`},
		{`a"b"`, `unexpected "\"b\"", want a comma`},
		{"k=v, a", `positional value "a" follows key=value attributes`},
		{"1k=v", `invalid attribute name "1k"`},
		{"k.x=v", `invalid attribute name "k.x"`},
		{`"k"=v`, `invalid attribute name "k"`},
		{"k=", `attribute "k" has no value`},
		{"k= ,x=y", `attribute "k" has no value`},
		{"k=a=b", `unexpected "=b", want a comma`},
		{`k="open`, `unterminated quoted string "open`},
		{`"open`, `unterminated quoted string "open`},
		{`"trailing\`, `unterminated quoted string`},
		{`"\z"`, `invalid quoted string "\z"`},
		{"a\x00", "invalid character"},
		{"a\xff", "invalid character"},
		{"non\u00a0breaking", "invalid character"},
	}
	for _, tt := range tests {
		got, err := parseFields(tt.input)
		if err == nil {
			t.Errorf("parseFields(%q) = %#v, want error %q", tt.input, got, tt.wantErr)
			continue
		}
		if !strings.Contains(err.Error(), tt.wantErr) {
			t.Errorf("parseFields(%q) error %q does not contain %q", tt.input, err, tt.wantErr)
		}
	}
}

// TestFormatValueRoundTrips checks that every value, quoted or not, reads back unchanged.
func TestFormatValueRoundTrips(t *testing.T) {
	values := []string{
		"plain", "~~~", "0644", "pci0000:00", "a/b.c", "é",
		"", " ", "a b", "a,b", "a=b", `"`, "tab\t", "cr\r", "nul\x00", "bad\xff", "nbsp\u00a0",
	}
	for _, value := range values {
		spelled := formatValue(value)
		got, err := parseFields(spelled)
		if err != nil {
			t.Errorf("parseFields(formatValue(%q) = %s): %v", value, spelled, err)
			continue
		}
		want := []field{{value: value}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("parseFields(formatValue(%q) = %s) = %#v, want %#v", value, spelled, got, want)
		}
	}
}
