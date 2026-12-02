package codec

import (
	"testing"

	"oss.nandlabs.io/golly/ioutils"
)

// Regression tests for https://github.com/nandlabs/golly/issues/226.

type validatedMsg struct {
	Name string `json:"name" xml:"name" yaml:"name" constraints:"min-length=5"`
	Time int64  `json:"time" xml:"time" yaml:"time" constraints:"min=10"`
}

var validateDocs = map[string][2]string{ // content type -> {valid, invalid}
	ioutils.MimeApplicationJSON: {`{"name":"TestUser","time":123}`, `{"name":"abc","time":123}`},
	ioutils.MimeTextXML:         {`<m><name>TestUser</name><time>123</time></m>`, `<m><name>abc</name><time>123</time></m>`},
	ioutils.MimeTextYAML:        {"name: TestUser\ntime: 123\n", "name: abc\ntime: 123\n"},
}

func TestValidateOnRead(t *testing.T) {
	for ct, docs := range validateDocs {
		t.Run(ct, func(t *testing.T) {
			c, err := Get(ct, map[string]interface{}{ValidateOnRead: true})
			if err != nil {
				t.Fatal(err)
			}
			var good validatedMsg
			if err := c.DecodeString(docs[0], &good); err != nil {
				t.Errorf("valid document: %v", err)
			}
			if good.Name != "TestUser" || good.Time != 123 {
				t.Errorf("decoded %+v", good)
			}
			var bad validatedMsg
			if err := c.DecodeString(docs[1], &bad); err == nil || err.Error() != "min-length validation failed for field Name" {
				t.Errorf("invalid document: got %v", err)
			}
			// A pointer to a pointer is followed to the struct. (goccy/go-yaml
			// leaves a nil *T untouched, so there is nothing to validate there.)
			if ct != ioutils.MimeTextYAML {
				var pp *validatedMsg
				if err := c.DecodeString(docs[1], &pp); err == nil {
					t.Error("invalid document through **T: expected validation error")
				}
			}
		})
	}
	// Targets without constraints are not validated.
	c, _ := Get(ioutils.MimeApplicationJSON, map[string]interface{}{ValidateOnRead: true})
	var m map[string]interface{}
	if err := c.DecodeString(`{"a":1}`, &m); err != nil || m["a"] != float64(1) {
		t.Errorf("map target: %v %v", m, err)
	}
	var s []int
	if err := c.DecodeString(`[1,2]`, &s); err != nil || len(s) != 2 {
		t.Errorf("slice target: %v %v", s, err)
	}
}

func TestValidateBefWrite(t *testing.T) {
	c, _ := Get(ioutils.MimeApplicationJSON, map[string]interface{}{ValidateBefWrite: true})
	bad := validatedMsg{"abc", 123}
	good := validatedMsg{"TestUser", 123}
	for name, v := range map[string]interface{}{"value": bad, "pointer": &bad} {
		if _, err := c.EncodeToString(v); err == nil || err.Error() != "min-length validation failed for field Name" {
			t.Errorf("%s: got %v", name, err)
		}
	}
	for name, v := range map[string]interface{}{"value": good, "pointer": &good} {
		if _, err := c.EncodeToString(v); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	var nilPtr *validatedMsg
	cases := map[string]struct {
		v    interface{}
		want string
	}{
		"map":         {map[string]int{"a": 1}, "{\"a\":1}\n"},
		"slice":       {[]int{1}, "[1]\n"},
		"scalar":      {"x", "\"x\"\n"},
		"nil":         {nil, "null\n"},
		"nil pointer": {nilPtr, "null\n"},
	}
	for name, tc := range cases {
		got, err := c.EncodeToString(tc.v)
		if err != nil || got != tc.want {
			t.Errorf("%s: got %q, %v", name, got, err)
		}
	}
}

func TestNonBoolOptionsAreFalse(t *testing.T) {
	msg := validatedMsg{"abc", 1}
	for _, ct := range []string{ioutils.MimeApplicationJSON, ioutils.MimeTextXML, ioutils.MimeTextYAML} {
		c, _ := Get(ct, map[string]interface{}{
			ValidateOnRead:   "true",
			ValidateBefWrite: 1,
			PrettyPrint:      "yes",
			JsonEscapeHTML:   "no",
		})
		s, err := c.EncodeToString(msg)
		if err != nil {
			t.Fatalf("%s encode: %v", ct, err)
		}
		plain, _ := Get(ct, nil)
		want, _ := plain.EncodeToString(msg)
		if s != want {
			t.Errorf("%s: non-bool options changed the output: %q vs %q", ct, s, want)
		}
		var back validatedMsg
		if err := c.DecodeString(s, &back); err != nil {
			t.Errorf("%s decode: %v", ct, err)
		}
	}
}
