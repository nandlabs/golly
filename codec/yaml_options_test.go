package codec

import (
	"errors"
	"strings"
	"testing"
)

func TestYamlOutputOptions(t *testing.T) {
	v := map[string]any{"l": []string{"#1", "b"}, "m": map[string]int{"a": 1}}
	for _, tc := range []struct {
		name    string
		options map[string]any
		want    string
	}{
		{"default", nil, "l:\n- \"#1\"\n- b\nm:\n  a: 1\n"},
		{"all", map[string]any{YamlIndent: 4, YamlIndentSequences: true, YamlDocumentStart: true, YamlQuoteSingle: true},
			"---\nl:\n    - '#1'\n    - b\nm:\n    a: 1\n"},
		{"wrong types are ignored", map[string]any{YamlIndent: "4", YamlDocumentStart: "true"}, "l:\n- \"#1\"\n- b\nm:\n  a: 1\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := Get("text/yaml", tc.options)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := c.EncodeToString(v); err != nil || got != tc.want {
				t.Errorf("got (%v)\n%s\nwant\n%s", err, got, tc.want)
			}
		})
	}
	for _, options := range []map[string]any{{YamlIndent: 1}, {YamlIndent: 2, YamlCanonical: true}} {
		c, err := Get("text/yaml", options)
		if err != nil {
			t.Fatal(err)
		}
		if out, err := c.EncodeToString(v); err == nil {
			t.Errorf("%v: no error, got\n%s", options, out)
		}
	}
}

func TestYamlLimitOptions(t *testing.T) {
	c := YamlCodec()
	c.SetOption(YamlMaxDepth, 2)
	c.SetOption(YamlMaxExpansion, 1)
	var v any
	var e *YamlError
	if err := c.DecodeString("a: [1]", &v); !errors.As(err, &e) || !strings.Contains(err.Error(), "nested more than 2 levels deep") {
		t.Errorf("got %v", err)
	}
	c.SetOption(YamlMaxDepth, 10)
	if err := c.DecodeString("a: &a {x: 1, y: 2}\nb: {<<: *a}\n", &v); !errors.As(err, &e) || !strings.Contains(err.Error(), "expand to too many values") {
		t.Errorf("got %v", err)
	}
}
