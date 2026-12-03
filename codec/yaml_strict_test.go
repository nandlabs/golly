package codec

import (
	"errors"
	"io"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"oss.nandlabs.io/golly/codec/yaml"
	"oss.nandlabs.io/golly/ioutils"
)

type strictItem struct {
	Name  string `yaml:"name"`
	Count int    `yaml:"count"`
}

type strictSpec struct {
	Code    string            `yaml:"code"`
	Version string            `yaml:"version"`
	Enabled string            `yaml:"enabled"`
	Ratio   float64           `yaml:"ratio"`
	Ptr     *string           `yaml:"ptr"`
	Items   []strictItem      `yaml:"items"`
	Labels  map[string]string `yaml:"labels"`
	Any     interface{}       `yaml:"any"`
}

func strictCodec(opts ...string) Codec {
	c, _ := Get(ioutils.MimeTextYAML, nil)
	for _, o := range opts {
		c.SetOption(o, true)
	}
	return c
}

func TestYamlDefaultUnchanged(t *testing.T) {
	var s strictSpec
	err := YamlCodec().DecodeString("code: 007\nversion: 1.0\nunknown: x\n", &s)
	if err != nil {
		t.Fatal(err)
	}
	if s.Code != "7" || s.Version != "1" {
		t.Errorf("default decoding changed: %+v", s)
	}
}

func TestYamlStrictPreservesScalarText(t *testing.T) {
	in := `code: 007
version: 1.0
enabled: yes
ratio: 1.5
ptr: 0x1F
items:
  - name: 010
    count: 3
labels:
  build: 1e3
  on: true
any: 007
`
	var s strictSpec
	if err := strictCodec(YamlStrict).DecodeString(in, &s); err != nil {
		t.Fatal(err)
	}
	if s.Code != "007" || s.Version != "1.0" || s.Enabled != "yes" {
		t.Errorf("scalars not preserved: %+v", s)
	}
	if s.Ratio != 1.5 {
		t.Errorf("ratio = %v", s.Ratio)
	}
	if s.Ptr == nil || *s.Ptr != "0x1F" {
		t.Errorf("ptr = %v", s.Ptr)
	}
	if len(s.Items) != 1 || s.Items[0].Name != "010" || s.Items[0].Count != 3 {
		t.Errorf("items = %+v", s.Items)
	}
	if s.Labels["build"] != "1e3" || s.Labels["on"] != "true" {
		t.Errorf("labels = %v", s.Labels)
	}
	// interface{} targets carry no type: usual resolution applies.
	if s.Any != uint64(7) {
		t.Errorf("any = %#v", s.Any)
	}
}

func TestYamlStrictNullAndQuoted(t *testing.T) {
	var s strictSpec
	if err := strictCodec(YamlStrict).DecodeString("code: ~\nversion: \"1.0\"\nptr: null\n", &s); err != nil {
		t.Fatal(err)
	}
	if s.Code != "" || s.Version != "1.0" || s.Ptr != nil {
		t.Errorf("got %+v", s)
	}
}

func TestYamlStrictMapKeys(t *testing.T) {
	var m map[string]int
	if err := strictCodec(YamlStrict).DecodeString("007: 1\n1.0: 2\n", &m); err != nil {
		t.Fatal(err)
	}
	if m["007"] != 1 || m["1.0"] != 2 {
		t.Errorf("got %v", m)
	}
}

func TestYamlStrictUnknownFields(t *testing.T) {
	in := "code: a\nitems:\n  - name: x\n    cuont: 1\ntypo: 2\n"
	var s strictSpec
	err := strictCodec(YamlStrict).DecodeString(in, &s)
	if err == nil {
		t.Fatal("expected error")
	}
	var ye *YamlError
	if !errors.As(err, &ye) {
		t.Fatalf("not a YamlError: %T %v", err, err)
	}
	if ye.Path != "$.items[0].cuont" || ye.Line != 4 || ye.Column != 5 {
		t.Errorf("first error = %+v", ye)
	}
	msg := err.Error()
	for _, want := range []string{"line 4, column 5: $.items[0].cuont: unknown field \"cuont\"", "line 5, column 1: $.typo"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q does not contain %q", msg, want)
		}
	}
}

func TestYamlStrictUnknownKeyPathQuoting(t *testing.T) {
	var s strictItem
	err := strictCodec(YamlStrict).DecodeString("\"a.b\": 1\n", &s)
	var ye *YamlError
	if !errors.As(err, &ye) || ye.Path != `$["a.b"]` {
		t.Fatalf("got %v", err)
	}
}

type StrictBase struct {
	ID string `yaml:"id"`
}

type strictInline struct {
	StrictBase `yaml:",inline"`
	Name       string `yaml:"name"`
}

type strictCatchAll struct {
	Name  string            `yaml:"name"`
	Extra map[string]string `yaml:",inline"`
}

func TestYamlStrictInline(t *testing.T) {
	var s strictInline
	if err := strictCodec(YamlStrict).DecodeString("id: 0012\nname: n\n", &s); err != nil {
		t.Fatal(err)
	}
	if s.ID != "0012" || s.Name != "n" {
		t.Errorf("got %+v", s)
	}
	if err := strictCodec(YamlStrict).DecodeString("id: 1\nnope: 1\n", &s); err == nil {
		t.Error("expected unknown field error")
	}

	var c strictCatchAll
	if err := strictCodec(YamlStrict).DecodeString("name: a\nother: 1.0\n", &c); err != nil {
		t.Fatal(err)
	}
	if c.Extra["other"] != "1.0" {
		t.Errorf("got %+v", c)
	}
}

type strictTimes struct {
	At  time.Time     `yaml:"at"`
	Dur time.Duration `yaml:"dur"`
}

func TestYamlStrictSelfDecodingTypes(t *testing.T) {
	var s strictTimes
	if err := strictCodec(YamlStrict).DecodeString("at: 2024-01-02T03:04:05Z\ndur: 1m30s\n", &s); err != nil {
		t.Fatal(err)
	}
	if !s.At.Equal(time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)) || s.Dur != 90*time.Second {
		t.Errorf("got %+v", s)
	}
}

func TestYamlStrictTypeErrorHasPosition(t *testing.T) {
	var s strictItem
	err := strictCodec(YamlStrict).DecodeString("name: a\ncount: [1]\n", &s)
	var ye *YamlError
	if !errors.As(err, &ye) || ye.Line != 2 {
		t.Fatalf("got %#v", err)
	}
}

func TestYamlStrictSyntax(t *testing.T) {
	cases := map[string]string{
		"anchor":   "a: &x 1\n",
		"alias":    "a: &x 1\nb: *x\n",
		"merge":    "base: &b\n  a: 1\nc:\n  <<: *b\n",
		"tag":      "a: !!str 1\n",
		"multidoc": "a: 1\n---\nb: 2\n",
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			var v map[string]interface{}
			err := strictCodec(YamlStrictSyntax).DecodeString(in, &v)
			var ye *YamlError
			if !errors.As(err, &ye) || ye.Line == 0 {
				t.Fatalf("got %v", err)
			}
			// Without the option the same input is accepted.
			if err := strictCodec(YamlStrict).DecodeString(in, &v); err != nil {
				t.Errorf("YamlStrict alone rejected %s: %v", name, err)
			}
		})
	}
	var v map[string]interface{}
	if err := strictCodec(YamlStrictSyntax).DecodeString("---\na: 1\n", &v); err != nil {
		t.Errorf("single document with header rejected: %v", err)
	}
}

func TestYamlStrictEmpty(t *testing.T) {
	var v map[string]interface{}
	if err := strictCodec(YamlStrict).DecodeString("# nothing\n", &v); err != io.EOF {
		t.Errorf("got %v, want io.EOF", err)
	}
}

func TestYamlStrictSyntaxError(t *testing.T) {
	var v map[string]interface{}
	err := strictCodec(YamlStrict).DecodeString("a: [1\n", &v)
	var ye *YamlError
	if !errors.As(err, &ye) || ye.Line == 0 {
		t.Fatalf("got %#v", err)
	}
}

func TestYamlOptionsViaGetMap(t *testing.T) {
	c, err := Get(ioutils.MimeTextYAML, map[string]interface{}{YamlStrict: true})
	if err != nil {
		t.Fatal(err)
	}
	var s strictItem
	if err := c.DecodeString("name: 007\n", &s); err != nil || s.Name != "007" {
		t.Errorf("got %+v, %v", s, err)
	}
	// A wrongly typed option value is ignored rather than panicking.
	c.SetOption(YamlStrict, "yes")
	if err := c.DecodeString("name: 007\n", &s); err != nil || s.Name != "7" {
		t.Errorf("got %+v, %v", s, err)
	}
}

// ---- canonical encoder ----

type canonInner struct {
	B string `yaml:"b"`
	A int    `yaml:"a"`
}

type canonDoc struct {
	Name     string            `yaml:"name"`
	Code     string            `yaml:"code"`
	Version  string            `yaml:"version"`
	Flag     bool              `yaml:"flag"`
	Ratio    float64           `yaml:"ratio"`
	Whole    float64           `yaml:"whole"`
	Note     string            `yaml:"note,omitempty"`
	Tags     []string          `yaml:"tags"`
	Empty    []string          `yaml:"empty"`
	Inner    canonInner        `yaml:"inner"`
	Items    []canonInner      `yaml:"items"`
	Matrix   [][]int           `yaml:"matrix"`
	Labels   map[string]string `yaml:"labels"`
	Nums     map[int]string    `yaml:"nums"`
	Nothing  *canonInner       `yaml:"nothing"`
	Dur      time.Duration     `yaml:"dur"`
	At       time.Time         `yaml:"at"`
	Unicode  string            `yaml:"unicode"`
	Multline string            `yaml:"multiline"`
}

func sampleCanonDoc() canonDoc {
	return canonDoc{
		Name:     "service-a",
		Code:     "007",
		Version:  "1.0",
		Flag:     true,
		Ratio:    0.25,
		Whole:    3,
		Tags:     []string{"yes", "plain text", "a: b", ""},
		Empty:    []string{},
		Inner:    canonInner{B: "x", A: 1},
		Items:    []canonInner{{B: "p", A: 1}, {B: "q", A: 2}},
		Matrix:   [][]int{{1, 2}, {3}},
		Labels:   map[string]string{"zeta": "1", "alpha": "z", "Mid": "m"},
		Nums:     map[int]string{10: "ten", 9: "nine"},
		Dur:      90 * time.Second,
		At:       time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC),
		Unicode:  "héllo \x01",
		Multline: "line1\nline2 \"q\"\\",
	}
}

const canonWant = `name: service-a
code: "007"
version: "1.0"
flag: true
ratio: 0.25
whole: 3.0
tags:
  - "yes"
  - plain text
  - "a: b"
  - ""
empty: []
inner:
  b: x
  a: 1
items:
  - b: p
    a: 1
  - b: q
    a: 2
matrix:
  - - 1
    - 2
  - - 3
labels:
  Mid: m
  alpha: z
  zeta: "1"
nums:
  9: nine
  10: ten
nothing: null
dur: "1m30s"
at: "2024-01-02T03:04:05Z"
unicode: "héllo\u2028\x01"
multiline: |-
  line1
  line2 "q"\
`

func TestYamlCanonicalEncode(t *testing.T) {
	c := strictCodec(YamlCanonical)
	got, err := c.EncodeToString(sampleCanonDoc())
	if err != nil {
		t.Fatal(err)
	}
	if got != canonWant {
		t.Errorf("got:\n%s\nwant:\n%s", got, canonWant)
	}
}

func TestYamlCanonicalRoundTrip(t *testing.T) {
	c := strictCodec(YamlCanonical, YamlStrict, YamlStrictSyntax)
	want := sampleCanonDoc()
	var got canonDoc
	if err := c.DecodeString(canonWant, &got); err != nil {
		t.Fatal(err)
	}
	if got.Empty == nil {
		got.Empty = []string{} // [] decodes to an empty slice either way
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("round trip:\n got %+v\nwant %+v", got, want)
	}
	again, err := c.EncodeToString(got)
	if err != nil {
		t.Fatal(err)
	}
	if again != canonWant {
		t.Errorf("re-encoding is not byte-stable:\n%s", again)
	}
}

func TestYamlCanonicalScalars(t *testing.T) {
	c := strictCodec(YamlCanonical)
	cases := []struct {
		v    interface{}
		want string
	}{
		{nil, "null\n"},
		{"", "\"\"\n"},
		{"Null", "\"Null\"\n"},
		{"trailing ", "\"trailing \"\n"},
		{"/path/to.x", "/path/to.x\n"},
		{"-dash", "\"-dash\"\n"},
		{".inf", "\".inf\"\n"},
		{math.Inf(1), ".inf\n"},
		{math.Inf(-1), "-.inf\n"},
		{math.NaN(), ".nan\n"},
		{1e21, "1e+21\n"},
		{float32(0.1), "0.1\n"},
		{uint8(7), "7\n"},
		{map[string]int{}, "{}\n"},
		{[]int{}, "[]\n"},
		{map[string]interface{}{"b": []interface{}{map[string]int{"x": 1, "y": 2}}, "a": nil},
			"a: null\nb:\n  - x: 1\n    \"y\": 2\n"},
	}
	for _, tc := range cases {
		got, err := c.EncodeToString(tc.v)
		if err != nil {
			t.Errorf("%#v: %v", tc.v, err)
			continue
		}
		if got != tc.want {
			t.Errorf("%#v: got %q, want %q", tc.v, got, tc.want)
		}
	}
}

func TestYamlCanonicalInlineAndOmit(t *testing.T) {
	type withInline struct {
		StrictBase `yaml:",inline"`
		Name       string            `yaml:"name"`
		Skip       string            `yaml:"-"`
		Zero       int               `yaml:"zero,omitzero"`
		Extra      map[string]string `yaml:",inline"`
	}
	v := withInline{StrictBase: StrictBase{ID: "1"}, Name: "n", Skip: "s", Extra: map[string]string{"name": "dup", "z": "1", "b": "2"}}
	got, err := strictCodec(YamlCanonical).EncodeToString(v)
	if err != nil {
		t.Fatal(err)
	}
	const want = "id: \"1\"\nname: \"n\"\nb: \"2\"\nz: \"1\"\n"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestYamlCanonicalErrors(t *testing.T) {
	c := strictCodec(YamlCanonical)
	if _, err := c.EncodeToString(map[[2]int]int{{1, 2}: 1}); err == nil {
		t.Error("expected error for composite map key")
	}
	if _, err := c.EncodeToString("\xff"); err == nil {
		t.Error("expected error for invalid UTF-8")
	}
	if _, err := c.EncodeToString(make(chan int)); err == nil {
		t.Error("expected error for channel")
	}
	type cyc struct{ Next *cyc }
	x := &cyc{}
	x.Next = x
	if _, err := c.EncodeToString(x); err == nil {
		t.Error("expected error for cyclic value")
	}
}

// ---- literal block scalars ----

func TestYamlCanonicalBlockScalars(t *testing.T) {
	type doc struct {
		Body string   `yaml:"body"`
		List []string `yaml:"list"`
	}
	cases := []struct {
		name, in, want string
	}{
		{"strip", "a\nb", "body: |-\n  a\n  b\nlist: []\n"},
		{"clip", "a\nb\n", "body: |\n  a\n  b\nlist: []\n"},
		{"keep", "a\nb\n\n\n", "body: |+\n  a\n  b\n\n\nlist: []\n"},
		{"single line with newline", "a\n", "body: |\n  a\nlist: []\n"},
		{"indent indicator", "  code\nnext", "body: |2-\n    code\n  next\nlist: []\n"},
		{"leading empty line then indented", "\n  x", "body: |2-\n\n    x\nlist: []\n"},
		{"inner empty lines", "a\n\nb", "body: |-\n  a\n\n  b\nlist: []\n"},
		{"yaml-looking content", "- x\nk: v # c\n---", "body: |-\n  - x\n  k: v # c\n  ---\nlist: []\n"},
		{"unicode", "héllo\nwörld", "body: |-\n  héllo\n  wörld\nlist: []\n"},
		// Fall back to double quotes.
		{"trailing space on a line", "a \nb", "body: \"a \\nb\"\nlist: []\n"},
		{"tab", "a\tb\nc", "body: \"a\\tb\\nc\"\nlist: []\n"},
		{"carriage return", "a\r\nb", "body: \"a\\r\\nb\"\nlist: []\n"},
		{"only line breaks", "\n\n", "body: \"\\n\\n\"\nlist: []\n"},
		{"line separator", "a\u2028\nb", "body: \"a\\u2028\\nb\"\nlist: []\n"},
	}
	c := strictCodec(YamlCanonical, YamlStrict, YamlStrictSyntax)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := c.EncodeToString(doc{Body: tc.in, List: []string{}})
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
			var back doc
			if err := c.DecodeString(got, &back); err != nil {
				t.Fatal(err)
			}
			if back.Body != tc.in {
				t.Errorf("decoded %q, want %q", back.Body, tc.in)
			}
			again, _ := c.EncodeToString(back)
			if again != got {
				t.Errorf("not byte-stable: %q", again)
			}
		})
	}
}

func TestYamlCanonicalBlockScalarPositions(t *testing.T) {
	v := map[string]interface{}{
		"seq":    []interface{}{" a\nb", []interface{}{"c\nd"}, map[string]string{"k": "e\nf\n"}},
		"nested": map[string]string{"x": "g\nh"},
	}
	c := strictCodec(YamlCanonical, YamlStrict)
	got, err := c.EncodeToString(v)
	if err != nil {
		t.Fatal(err)
	}
	const want = `nested:
  x: |-
    g
    h
seq:
  - |2-
     a
    b
  - - |-
      c
      d
  - k: |
      e
      f
`
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	var back map[string]interface{}
	if err = c.DecodeString(got, &back); err != nil {
		t.Fatal(err)
	}
	if again, _ := c.EncodeToString(back); again != want {
		t.Errorf("not byte-stable:\n%s", again)
	}

	top, err := c.EncodeToString(" x\ny\n")
	if err != nil || top != "|2\n   x\n  y\n" {
		t.Errorf("top-level: got %q, %v", top, err)
	}
	var s string
	if err := c.DecodeString(top, &s); err != nil || s != " x\ny\n" {
		t.Errorf("top-level decode: got %q, %v", s, err)
	}
}

func TestYamlCanonicalBlockScalarKeysStayQuoted(t *testing.T) {
	got, err := strictCodec(YamlCanonical).EncodeToString(map[string]int{"a\nb": 1})
	if err != nil || got != "\"a\\nb\": 1\n" {
		t.Errorf("got %q, %v", got, err)
	}
}

// ---- yaml.MapSlice / yaml.MapItem ----

type orderedDoc struct {
	Name    string          `yaml:"name"`
	Columns yaml.MapSlice   `yaml:"columns"`
	First   yaml.MapItem    `yaml:"first"`
	Rows    []yaml.MapSlice `yaml:"rows"`
	Opt     *yaml.MapSlice  `yaml:"opt"`
}

const orderedWant = `name: t
columns:
  zeta: 1
  alpha: "007"
  "1.0": x
  mid:
    z: 1
    a: 2
first:
  only: v
rows:
  - b: 1
    a: 2
opt: null
`

func sampleOrderedDoc() orderedDoc {
	return orderedDoc{
		Name: "t",
		Columns: yaml.MapSlice{
			{Key: "zeta", Value: uint64(1)},
			{Key: "alpha", Value: "007"},
			{Key: "1.0", Value: "x"},
			{Key: "mid", Value: yaml.MapSlice{{Key: "z", Value: uint64(1)}, {Key: "a", Value: uint64(2)}}},
		},
		First: yaml.MapItem{Key: "only", Value: "v"},
		Rows:  []yaml.MapSlice{{{Key: "b", Value: uint64(1)}, {Key: "a", Value: uint64(2)}}},
	}
}

func TestYamlCanonicalMapSlice(t *testing.T) {
	c := strictCodec(YamlCanonical, YamlStrict, YamlStrictSyntax)
	got, err := c.EncodeToString(sampleOrderedDoc())
	if err != nil {
		t.Fatal(err)
	}
	if got != orderedWant {
		t.Fatalf("got:\n%s\nwant:\n%s", got, orderedWant)
	}
	var back orderedDoc
	if err = c.DecodeString(got, &back); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back, sampleOrderedDoc()) {
		t.Errorf("round trip:\n got %#v\nwant %#v", back, sampleOrderedDoc())
	}
	if again, _ := c.EncodeToString(back); again != orderedWant {
		t.Errorf("not byte-stable:\n%s", again)
	}
}

func TestYamlStrictMapSliceKeepsKeyText(t *testing.T) {
	in := "007: a\n1.0: b\ntrue: c\nnested:\n  010: 1\n  - : 2\nlist:\n  - 0x1: z\n"
	in = strings.Replace(in, "  - : 2\n", "", 1)
	var ms yaml.MapSlice
	if err := strictCodec(YamlStrict).DecodeString(in, &ms); err != nil {
		t.Fatal(err)
	}
	want := yaml.MapSlice{
		{Key: "007", Value: "a"},
		{Key: "1.0", Value: "b"},
		{Key: "true", Value: "c"},
		{Key: "nested", Value: yaml.MapSlice{{Key: "010", Value: uint64(1)}}},
		{Key: "list", Value: []interface{}{yaml.MapSlice{{Key: "0x1", Value: "z"}}}},
	}
	if !reflect.DeepEqual(ms, want) {
		t.Errorf("got  %#v\nwant %#v", ms, want)
	}
}

func TestYamlStrictMapSliceScopeAndDefaults(t *testing.T) {
	type mixed struct {
		Ordered yaml.MapSlice          `yaml:"ordered"`
		Plain   map[string]interface{} `yaml:"plain"`
		Any     interface{}            `yaml:"any"`
	}
	in := "ordered:\n  b: {y: 1, x: 2}\nplain:\n  k: {y: 1}\nany:\n  k: 1\n"
	var m mixed
	if err := strictCodec(YamlStrict).DecodeString(in, &m); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Ordered[0].Value.(yaml.MapSlice); !ok {
		t.Errorf("nested value in MapSlice is %T, want yaml.MapSlice", m.Ordered[0].Value)
	}
	// Ordered decoding stays scoped to MapSlice targets.
	if _, ok := m.Plain["k"].(map[string]interface{}); !ok {
		t.Errorf("plain nested value is %T", m.Plain["k"])
	}
	if _, ok := m.Any.(map[string]interface{}); !ok {
		t.Errorf("any is %T", m.Any)
	}

	// Without YamlStrict, keys are resolved as any other value.
	var ms yaml.MapSlice
	if err := YamlCodec().DecodeString("007: a\n", &ms); err != nil || ms[0].Key != uint64(7) {
		t.Errorf("default decoding changed: %#v %v", ms, err)
	}

	// Null and empty.
	var d orderedDoc
	if err := strictCodec(YamlStrict).DecodeString("columns: null\nopt: {}\n", &d); err != nil {
		t.Fatal(err)
	}
	if d.Columns != nil || d.Opt == nil || len(*d.Opt) != 0 {
		t.Errorf("got %#v", d)
	}
}

func TestYamlStrictMapSliceAliasesAndMerge(t *testing.T) {
	in := "base: &b\n  x: 1\nordered:\n  <<: *b\n  y: 2\ncopy: *b\n"
	var v struct {
		Base    yaml.MapSlice `yaml:"base"`
		Ordered yaml.MapSlice `yaml:"ordered"`
		Copy    yaml.MapSlice `yaml:"copy"`
	}
	if err := strictCodec(YamlStrict).DecodeString(in, &v); err != nil {
		t.Fatal(err)
	}
	want := yaml.MapSlice{{Key: "x", Value: uint64(1)}, {Key: "y", Value: uint64(2)}}
	if !reflect.DeepEqual(v.Ordered, want) || !reflect.DeepEqual(v.Copy, v.Base) {
		t.Errorf("got %#v", v)
	}
	if err := strictCodec(YamlStrict, YamlStrictSyntax).DecodeString(in, &v); err == nil {
		t.Error("YamlStrictSyntax should reject the anchor")
	}
}

func TestYamlMapSliceErrors(t *testing.T) {
	c := strictCodec(YamlCanonical, YamlStrict)
	if _, err := c.EncodeToString(yaml.MapSlice{{Key: "a", Value: 1}, {Key: "a", Value: 2}}); err == nil {
		t.Error("expected duplicate key error")
	}
	if _, err := c.EncodeToString(yaml.MapSlice{{Key: nil, Value: 1}}); err == nil {
		t.Error("expected nil key error")
	}
	var item yaml.MapItem
	if err := c.DecodeString("a: 1\nb: 2\n", &item); err == nil {
		t.Error("expected MapItem error for two keys")
	}
	var ms yaml.MapSlice
	err := c.DecodeString("a: 1\na: 2\n", &ms)
	var ye *YamlError
	if !errors.As(err, &ye) {
		t.Errorf("duplicate key: got %v", err)
	}
}

// Decoding into a nil *T target fills it, as encoding/json does.
func TestYamlDecodeIntoNilPointer(t *testing.T) {
	type node struct {
		Name string `yaml:"name"`
		In   *node  `yaml:"in"`
	}
	for name, c := range map[string]Codec{"default": YamlCodec(), "strict": strictCodec(YamlStrict)} {
		t.Run(name, func(t *testing.T) {
			var p *node
			if err := c.DecodeString("name: a\nin:\n  name: b\n", &p); err != nil {
				t.Fatal(err)
			}
			if p == nil || p.Name != "a" || p.In == nil || p.In.Name != "b" {
				t.Fatalf("got %+v", p)
			}
			// A null document leaves it nil.
			var n *node
			if err := c.DecodeString("null\n", &n); err != nil || n != nil {
				t.Errorf("null: got %+v, %v", n, err)
			}
			// Nothing decoded: still nil, error returned.
			var e *node
			if err := c.DecodeString("", &e); err != io.EOF || e != nil {
				t.Errorf("empty: got %+v, %v", e, err)
			}
			var bad *node
			if err := c.DecodeString("name: [1\n", &bad); err == nil || bad != nil {
				t.Errorf("syntax error: got %+v, %v", bad, err)
			}
			// **T and an existing *T keep working.
			var pp **node
			if err := c.DecodeString("name: c\n", &pp); err != nil || pp == nil || *pp == nil || (*pp).Name != "c" {
				t.Errorf("**T: got %v, %v", pp, err)
			}
			existing := &node{Name: "old"}
			if err := c.DecodeString("name: new\n", &existing); err != nil || existing.Name != "new" {
				t.Errorf("existing: got %+v, %v", existing, err)
			}
		})
	}
}
