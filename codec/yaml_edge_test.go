package codec

import (
	"context"
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"oss.nandlabs.io/golly/codec/yaml"
)

// ---- canonical encoder: marshalers ----

type ycIfaceM struct{ V int }

func (y ycIfaceM) MarshalYAML() (interface{}, error) { return map[string]int{"wrapped": y.V}, nil }

type ycIfaceCtxM struct{}

func (ycIfaceCtxM) MarshalYAML(context.Context) (interface{}, error) { return []string{"ctx"}, nil }

type ycBytesM struct{}

func (ycBytesM) MarshalYAML() ([]byte, error) { return []byte("b: 2\na: 007\n"), nil }

type ycBytesCtxM struct{}

func (ycBytesCtxM) MarshalYAML(context.Context) ([]byte, error) { return []byte("[x, 1]"), nil }

type ycTextM struct{ S string }

func (t ycTextM) MarshalText() ([]byte, error) { return []byte("T-" + t.S), nil }

type ycPtrTextM struct{ S string }

func (t *ycPtrTextM) MarshalText() ([]byte, error) { return []byte("P-" + t.S), nil }

type ycErrM struct{}

func (ycErrM) MarshalYAML() (interface{}, error) { return nil, errors.New("boom") }

type ycErrBytesM struct{}

func (ycErrBytesM) MarshalYAML() ([]byte, error) { return nil, errors.New("bytes boom") }

type ycErrTextM struct{}

func (ycErrTextM) MarshalText() ([]byte, error) { return nil, errors.New("text boom") }

type ycBadBytesM struct{}

func (ycBadBytesM) MarshalYAML() ([]byte, error) { return []byte("a: [1"), nil }

func TestYamlCanonicalMarshalers(t *testing.T) {
	c := strictCodec(YamlCanonical)
	type doc struct {
		Iface    ycIfaceM    `yaml:"iface"`
		IfaceCtx ycIfaceCtxM `yaml:"ifaceCtx"`
		Bytes    ycBytesM    `yaml:"bytes"`
		BytesCtx ycBytesCtxM `yaml:"bytesCtx"`
		Text     ycTextM     `yaml:"text"`
		PtrText  ycPtrTextM  `yaml:"ptrText"`
		NilText  *ycTextM    `yaml:"nilText"`
	}
	// Passed by pointer, so fields are addressable and the pointer-receiver
	// TextMarshaler is used.
	got, err := c.EncodeToString(&doc{Iface: ycIfaceM{3}, Text: ycTextM{"a"}, PtrText: ycPtrTextM{"b"}})
	if err != nil {
		t.Fatal(err)
	}
	const want = `iface:
  wrapped: 3
ifaceCtx:
  - ctx
bytes:
  a: 7
  b: 2
bytesCtx:
  - x
  - 1
text: T-a
ptrText: P-b
nilText: null
`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	// By value, the pointer-receiver marshaler is not reachable: the struct is
	// encoded field by field.
	got, err = c.EncodeToString(struct {
		P ycPtrTextM `yaml:"p"`
	}{ycPtrTextM{"c"}})
	if err != nil || got != "p:\n  s: c\n" {
		t.Errorf("by value: got %q, %v", got, err)
	}
	for name, v := range map[string]interface{}{
		"interface marshaler error": ycErrM{},
		"bytes marshaler error":     ycErrBytesM{},
		"text marshaler error":      ycErrTextM{},
		"bytes marshaler bad yaml":  ycBadBytesM{},
		"func":                      func() {},
		"complex":                   complex(1, 2),
		"text key error":            map[ycErrTextM]int{{}: 1},
		"bad key in struct":         struct{ M map[[1]int]int }{M: map[[1]int]int{{1}: 1}},
		"bad value in map slice":    yaml.MapSlice{{Key: "a", Value: make(chan int)}},
		"bad key in map slice":      yaml.MapSlice{{Key: []int{1}, Value: 1}},
		"bad value in slice":        []interface{}{make(chan int)},
		"invalid utf-8 key":         map[string]int{"\xff": 1},
		"invalid utf-8 in map item": yaml.MapSlice{{Key: "\xff", Value: 1}},
	} {
		if _, err := c.EncodeToString(v); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

// ---- canonical encoder: keys, omit rules, inline ----

func TestYamlCanonicalMapKeyKinds(t *testing.T) {
	c := strictCodec(YamlCanonical)
	cases := []struct {
		name string
		v    interface{}
		want string
	}{
		{"bool keys", map[bool]int{true: 1, false: 0}, "false: 0\ntrue: 1\n"},
		{"float keys numeric order", map[float64]string{10.5: "b", 9: "a", -1: "m"}, "-1.0: m\n9.0: a\n10.5: b\n"},
		{"uint keys numeric order", map[uint8]int{20: 2, 3: 1}, "3: 1\n20: 2\n"},
		{"text marshaler keys", map[ycTextM]int{{"b"}: 2, {"a"}: 1}, "T-a: 1\nT-b: 2\n"},
		{"mixed interface keys sort as text", map[interface{}]int{"b": 2, 10: 3, "a": 1}, "10: 3\na: 1\nb: 2\n"},
		{"keys needing quotes", map[string]int{"007": 1, "a: b": 2, "": 3}, "\"\": 3\n\"007\": 1\n\"a: b\": 2\n"},
		// MapSlice keys are written as strings, as YamlStrict reads them.
		{"map slice numeric and bool keys", yaml.MapSlice{{Key: 2, Value: "x"}, {Key: true, Value: "z"}}, "\"2\": x\n\"true\": z\n"},
		{"map item", yaml.MapItem{Key: "k", Value: []int{}}, "k: []\n"},
		{"nil map slice", yaml.MapSlice(nil), "null\n"},
		{"nil map", map[string]int(nil), "null\n"},
		{"nil slice", []int(nil), "null\n"},
		{"array", [2]string{"a", "b"}, "- a\n- b\n"},
		{"interface holding pointer", []interface{}{&ycIfaceM{1}}, "- wrapped: 1\n"},
	}
	for _, tc := range cases {
		got, err := c.EncodeToString(tc.v)
		if err != nil || got != tc.want {
			t.Errorf("%s: got %q, %v; want %q", tc.name, got, err, tc.want)
		}
	}
}

type ycZeroer struct{ N int }

func (z ycZeroer) IsZero() bool { return z.N < 0 }

func TestYamlCanonicalOmitRules(t *testing.T) {
	type inner struct{ A int }
	type doc struct {
		Str      string            `yaml:"str,omitempty"`
		Num      int               `yaml:"num,omitempty"`
		Flag     bool              `yaml:"flag,omitempty"`
		Slice    []int             `yaml:"slice,omitempty"`
		Map      map[string]int    `yaml:"map,omitempty"`
		Arr      [0]int            `yaml:"arr,omitempty"`
		Ptr      *int              `yaml:"ptr,omitempty"`
		Iface    interface{}       `yaml:"iface,omitempty"`
		Struct   inner             `yaml:"struct,omitempty"`
		Zeroer   ycZeroer          `yaml:"zeroer,omitzero"`
		ZeroPtr  *ycZeroer         `yaml:"zeroPtr,omitzero"`
		Time     time.Time         `yaml:"time,omitzero"`
		EmptyZ   []int             `yaml:"emptyZ,omitzero"`
		Kept     map[string]string `yaml:"kept"`
		Float    float64           `yaml:"float,omitempty"`
		Unsigned uint              `yaml:"unsigned,omitempty"`
	}
	c := strictCodec(YamlCanonical)
	got, err := c.EncodeToString(doc{Zeroer: ycZeroer{-1}, EmptyZ: []int{}})
	if err != nil {
		t.Fatal(err)
	}
	// Everything omitted except kept (no omit tag) and emptyZ (omitzero keeps
	// an empty, non-nil slice).
	if want := "emptyZ: []\nkept: null\n"; got != want {
		t.Errorf("zero values: got %q, want %q", got, want)
	}
	one := 1
	got, err = c.EncodeToString(doc{Str: "s", Num: 1, Flag: true, Slice: []int{1}, Map: map[string]int{"a": 1},
		Ptr: &one, Iface: "i", Struct: inner{A: 1}, Zeroer: ycZeroer{0}, ZeroPtr: &ycZeroer{0},
		Time: time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC), Float: 0.5, Unsigned: 2})
	if err != nil {
		t.Fatal(err)
	}
	const want = `str: s
num: 1
flag: true
slice:
  - 1
map:
  a: 1
ptr: 1
iface: i
struct:
  a: 1
zeroer:
  "n": 0
zeroPtr:
  "n": 0
time: "2024-01-01T00:00:00Z"
kept: null
float: 0.5
unsigned: 2
`
	if got != want {
		t.Errorf("set values: got:\n%s\nwant:\n%s", got, want)
	}
}

type ycInlineBase struct {
	ID   string `yaml:"id"`
	Name string `yaml:"name"`
}

type YcDeepBase struct {
	Deep  string            `yaml:"deep"`
	Extra map[string]string `yaml:",inline"`
}

type YcMidBase struct {
	YcDeepBase `yaml:",inline"`
	Mid        string `yaml:"mid"`
}

func TestYamlCanonicalInlineVariants(t *testing.T) {
	c := strictCodec(YamlCanonical, YamlStrict)
	type withPtr struct {
		*ycInlineBase `yaml:",inline"`
		Name          string `yaml:"name"` // shadows the inlined name
	}
	got, err := c.EncodeToString(withPtr{ycInlineBase: &ycInlineBase{ID: "i", Name: "hidden"}, Name: "nm"})
	if err != nil || got != "id: i\nname: nm\n" {
		t.Errorf("pointer inline: got %q, %v", got, err)
	}
	got, err = c.EncodeToString(withPtr{Name: "nm"})
	if err != nil || got != "name: nm\n" {
		t.Errorf("nil pointer inline: got %q, %v", got, err)
	}

	type nested struct {
		YcMidBase `yaml:",inline"`
		Top       string `yaml:"top"`
	}
	v := nested{YcMidBase: YcMidBase{YcDeepBase: YcDeepBase{Deep: "d", Extra: map[string]string{"z": "1", "mid": "dup"}}, Mid: "m"}, Top: "t"}
	got, err = c.EncodeToString(v)
	if err != nil {
		t.Fatal(err)
	}
	if want := "deep: d\nz: \"1\"\nmid: m\ntop: t\n"; got != want {
		t.Errorf("nested inline: got %q, want %q", got, want)
	}
	var back nested
	if err := c.DecodeString("deep: d\nz: \"1\"\nmid: m\ntop: t\nother: x\n", &back); err != nil {
		t.Fatalf("decode nested inline: %v", err)
	}
	if back.Deep != "d" || back.Mid != "m" || back.Top != "t" || back.Extra["other"] != "x" {
		t.Errorf("decoded %+v", back)
	}

	type dup struct {
		A string `yaml:"x"`
		B string `yaml:"x"`
	}
	type badInline struct {
		N int `yaml:",inline"`
	}
	type recursive struct {
		*recursive `yaml:",inline"`
		V          int
	}
	for name, v := range map[string]interface{}{"duplicate names": dup{}, "inline int": badInline{}, "recursive inline": recursive{recursive: nil}} {
		if _, err := c.EncodeToString(v); err == nil {
			t.Errorf("%s: expected an error", name)
		}
		if err := c.DecodeString("x: 1\n", reflect.New(reflect.TypeOf(v)).Interface()); err == nil {
			t.Errorf("%s: strict decode: expected an error", name)
		}
	}
}

func TestYamlCanonicalQuotingEscapes(t *testing.T) {
	c := strictCodec(YamlCanonical, YamlStrict)
	for _, s := range []string{"tab\there", "nul\x00byte", "cr\rx", "bell\x07", "del\x7f", "c1\u0085x", "bom\ufeffx", "quote\"and\\slash",
		"Yes", "OFF", "~", "#comment", "a #b", "key: v", "- item", "[a]", "{a}", "*alias", "&anchor", "!tag", "%dir", "@at", "`tick",
		"1e3", "0x1F", "0o17", "+1", ".5", "-.inf", ".NaN", "1_000", "2024-01-02", "12:30", "null", "trailing ", " leading"} {
		out, err := c.EncodeToString(map[string]string{"k": s})
		if err != nil {
			t.Errorf("%q: %v", s, err)
			continue
		}
		var back map[string]string
		if err := c.DecodeString(out, &back); err != nil || back["k"] != s {
			t.Errorf("%q: wrote %q, read back %q, %v", s, out, back["k"], err)
		}
	}
}

func TestYamlCanonicalNumbers(t *testing.T) {
	c := strictCodec(YamlCanonical, YamlStrict)
	type nums struct {
		I8   int8    `yaml:"i8"`
		I64  int64   `yaml:"i64"`
		U64  uint64  `yaml:"u64"`
		F32  float32 `yaml:"f32"`
		F64  float64 `yaml:"f64"`
		Tiny float64 `yaml:"tiny"`
		Neg  float64 `yaml:"neg"`
	}
	v := nums{I8: math.MinInt8, I64: math.MinInt64, U64: math.MaxUint64, F32: math.MaxFloat32, F64: math.SmallestNonzeroFloat64, Tiny: 1e-7, Neg: -2}
	out, err := c.EncodeToString(v)
	if err != nil {
		t.Fatal(err)
	}
	var back nums
	if err := c.DecodeString(out, &back); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if back != v {
		t.Errorf("round trip:\n got %+v\nwant %+v\n%s", back, v, out)
	}
	if again, _ := c.EncodeToString(back); again != out {
		t.Errorf("not byte-stable:\n%s\n%s", out, again)
	}
}

// ---- strict decoder edges ----

type yamlCustomString string

func (s *yamlCustomString) UnmarshalYAML(b []byte) error {
	*s = yamlCustomString("custom:" + strings.TrimSpace(string(b)))
	return nil
}

func TestYamlStrictEdgeCases(t *testing.T) {
	c := strictCodec(YamlStrict)

	t.Run("special scalars into strings keep text", func(t *testing.T) {
		var v struct {
			A string `yaml:"a"`
			B string `yaml:"b"`
			C string `yaml:"c"`
			D string `yaml:"d"`
			E string `yaml:"e"`
		}
		if err := c.DecodeString("a: .inf\nb: -.Inf\nc: .nan\nd: true\ne: 1_000\n", &v); err != nil {
			t.Fatal(err)
		}
		if v.A != ".inf" || v.B != "-.Inf" || v.C != ".nan" || v.D != "true" || v.E != "1_000" {
			t.Errorf("got %+v", v)
		}
	})

	t.Run("self-decoding types are left to themselves", func(t *testing.T) {
		var v struct {
			S yamlCustomString `yaml:"s"`
		}
		if err := c.DecodeString("s: 007\n", &v); err != nil || v.S != "custom:007" {
			t.Errorf("got %q, %v", v.S, err)
		}
	})

	t.Run("tags on collections are walked", func(t *testing.T) {
		var m struct {
			M map[string]string `yaml:"m"`
		}
		if err := c.DecodeString("m: !!map {a: 1.0}\n", &m); err != nil || m.M["a"] != "1.0" {
			t.Errorf("got %+v, %v", m, err)
		}
		var v struct {
			L []string `yaml:"l"`
		}
		if err := c.DecodeString("l: !!seq [1.0, 007]\n", &v); err != nil {
			t.Fatal(err)
		}
		if len(v.L) != 2 || v.L[0] != "1.0" || v.L[1] != "007" {
			t.Errorf("got %+v", v)
		}
		var bad struct {
			L []string `yaml:"l"`
		}
		if err := c.DecodeString("l: !!seq [1]\nx: 1\n", &bad); err == nil {
			t.Error("unknown field next to a tagged sequence not reported")
		}
	})

	t.Run("!!str keeps the source text", func(t *testing.T) {
		var v struct {
			A string      `yaml:"a"`
			B string      `yaml:"b"`
			C string      `yaml:"c"`
			D string      `yaml:"d"`
			E interface{} `yaml:"e"`
			F string      `yaml:"f"`
		}
		in := "a: !!str 007\nb: !!str 1.0\nc: !!str true\nd: !!str null\ne: !!str 010\nf: !!str \"q\"\n"
		if err := c.DecodeString(in, &v); err != nil {
			t.Fatal(err)
		}
		if v.A != "007" || v.B != "1.0" || v.C != "true" || v.D != "null" || v.E != "010" || v.F != "q" {
			t.Errorf("got %+v", v)
		}
		// Without YamlStrict the number is resolved first.
		var d struct {
			A string `yaml:"a"`
		}
		if err := YamlCodec().DecodeString("a: !!str 007\n", &d); err != nil || d.A != "7" {
			t.Errorf("default codec changed: %+v %v", d, err)
		}
		// Into a number, `!!str 7` behaves like the quoted "7", which is
		// accepted for integer targets.
		var n struct {
			N int `yaml:"n"`
		}
		if err := c.DecodeString("n: !!str 7\n", &n); err != nil || n.N != 7 {
			t.Errorf("!!str into an int: got %d, %v", n.N, err)
		}
	})

	t.Run("anchors keep string text", func(t *testing.T) {
		var v struct {
			A string `yaml:"a"`
			B string `yaml:"b"`
		}
		if err := c.DecodeString("a: &x 007\nb: *x\n", &v); err != nil || v.A != "007" || v.B != "007" {
			t.Errorf("got %+v, %v", v, err)
		}
	})

	t.Run("merge keys into a struct", func(t *testing.T) {
		var v struct {
			Base map[string]int `yaml:"base"`
			Item struct {
				A int `yaml:"a"`
				B int `yaml:"b"`
			} `yaml:"item"`
		}
		if err := c.DecodeString("base: &b {a: 1}\nitem:\n  <<: *b\n  b: 2\n", &v); err != nil {
			t.Fatal(err)
		}
		if v.Item.A != 1 || v.Item.B != 2 {
			t.Errorf("got %+v", v)
		}
	})

	t.Run("complex keys", func(t *testing.T) {
		var v map[string]interface{}
		err := c.DecodeString("? [a, b]\n: c\n", &v)
		var ye *YamlError
		if err != nil && !errors.As(err, &ye) {
			t.Errorf("complex key: unexpected error type %T: %v", err, err)
		}
		if err := strictCodec(YamlStrict, YamlStrictSyntax).DecodeString("? &k [a]\n: c\n", &v); err == nil {
			t.Error("anchor inside a complex key not rejected")
		}
	})

	t.Run("unknown key in nested struct of a slice of pointers", func(t *testing.T) {
		var v struct {
			Items []*struct {
				Name string `yaml:"name"`
			} `yaml:"items"`
		}
		err := c.DecodeString("items:\n  - name: a\n  - nmea: b\n", &v)
		var ye *YamlError
		if !errors.As(err, &ye) || ye.Path != "$.items[1].nmea" || ye.Line != 3 {
			t.Errorf("got %v", err)
		}
	})

	t.Run("duplicate struct field names in the target", func(t *testing.T) {
		var v struct {
			A string `yaml:"x"`
			B string `yaml:"x"`
		}
		if err := c.DecodeString("x: 1\n", &v); err == nil {
			t.Error("expected an error")
		}
	})

	t.Run("reader error", func(t *testing.T) {
		boom := errors.New("read failed")
		var v map[string]string
		if err := c.Read(iotest.ErrReader(boom), &v); !errors.Is(err, boom) {
			t.Errorf("got %v", err)
		}
	})

	t.Run("errors unwrap to the cause", func(t *testing.T) {
		var v struct {
			N failingYAML `yaml:"n"`
		}
		err := c.DecodeString("n: [1]\n", &v)
		var ye *YamlError
		if !errors.As(err, &ye) || !errors.Is(err, errFailingYAML) {
			t.Fatalf("got %T %v", err, err)
		}
		if errors.Unwrap(ye) != errFailingYAML || ye.Path != "$.n" || ye.Line != 1 || ye.Column != 4 {
			t.Errorf("got %#v", ye)
		}
	})

	t.Run("non-pointer target", func(t *testing.T) {
		var v map[string]string
		if err := c.DecodeString("a: b\n", v); err == nil {
			t.Error("expected an error for a non-pointer target")
		}
	})

	t.Run("YamlError without position or path", func(t *testing.T) {
		e := &YamlError{Msg: "m"}
		if e.Error() != "yaml: m" {
			t.Errorf("got %q", e.Error())
		}
	})
}

var errFailingYAML = errors.New("unmarshal failed")

type failingYAML struct{}

func (*failingYAML) UnmarshalYAML([]byte) error { return errFailingYAML }

func TestYamlStrictMapSliceEdges(t *testing.T) {
	c := strictCodec(YamlStrict)
	var v struct {
		O yaml.MapSlice `yaml:"o"`
	}
	in := "o:\n  a: &x {007: 1}\n  b: *x\n  c: !!map {1.0: z}\n  d: [{010: y}]\n"
	if err := c.DecodeString(in, &v); err != nil {
		t.Fatal(err)
	}
	want := yaml.MapSlice{
		{Key: "a", Value: yaml.MapSlice{{Key: "007", Value: uint64(1)}}},
		{Key: "b", Value: yaml.MapSlice{{Key: "007", Value: uint64(1)}}},
		{Key: "c", Value: yaml.MapSlice{{Key: "1.0", Value: "z"}}},
		{Key: "d", Value: []interface{}{yaml.MapSlice{{Key: "010", Value: "y"}}}},
	}
	if !reflect.DeepEqual(v.O, want) {
		t.Errorf("got  %#v\nwant %#v", v.O, want)
	}
	// Custom unmarshalers are not called for null: a null MapItem is the
	// zero value, as a null MapSlice is nil.
	var item struct {
		I yaml.MapItem `yaml:"i"`
	}
	if err := c.DecodeString("i: ~\n", &item); err != nil || item.I != (yaml.MapItem{}) {
		t.Errorf("null MapItem: got %+v, %v", item.I, err)
	}
}

// Escaped strings inside a yaml.MapSlice keep their value.
func TestYamlStrictMapSliceEscapes(t *testing.T) {
	c := strictCodec(YamlStrict)
	var v struct {
		O yaml.MapSlice `yaml:"o"`
	}
	in := "o:\n  \"z\\u2028\": \"\\x41\\u00e9\"\n  k: \"a\\tb\\\\c\\\"\"\n  'q''s': 'it''s'\n  e: \"\\U0001F600\"\n"
	if err := c.DecodeString(in, &v); err != nil {
		t.Fatal(err)
	}
	want := yaml.MapSlice{
		{Key: "z\u2028", Value: "Aé"},
		{Key: "k", Value: "a\tb\\c\""},
		{Key: "q's", Value: "it's"},
		{Key: "e", Value: "😀"},
	}
	if !reflect.DeepEqual(v.O, want) {
		t.Errorf("got  %#v\nwant %#v", v.O, want)
	}
}

func TestYamlStrictMapSliceMergeAndErrors(t *testing.T) {
	c := strictCodec(YamlStrict)
	var v struct {
		A yaml.MapSlice `yaml:"a"`
		B yaml.MapSlice `yaml:"b"`
		O yaml.MapSlice `yaml:"o"`
	}
	// Explicit keys win over merged ones; earlier merged mappings win.
	in := "a: &a {x: 1, y: 1}\nb: &b {y: 2, z: 2}\no:\n  <<: [*a, *b]\n  x: 9\n"
	if err := c.DecodeString(in, &v); err != nil {
		t.Fatal(err)
	}
	want := yaml.MapSlice{{Key: "y", Value: uint64(1)}, {Key: "z", Value: uint64(2)}, {Key: "x", Value: uint64(9)}}
	if !reflect.DeepEqual(v.O, want) {
		t.Errorf("merge: got %#v, want %#v", v.O, want)
	}

	cases := []struct {
		name, in, msg string
		line          int
	}{
		{"complex key", "o:\n  a: 1\n  ? [x]\n  : 2\n", "a sequence cannot be a key", 3},
		{"merge of a scalar", "o:\n  <<: 1\n", "a merge key needs a mapping", 2},
		{"not a mapping", "o: [1, 2]\n", "cannot decode a sequence into yaml.MapSlice", 1},
		{"unknown anchor", "o:\n  k: *nope\n", "", 0},
		{"anchor of another kind", "o: {k: &i v}\nm: *i\n", `cannot decode "v" into map[string]string`, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var d struct {
				O yaml.MapSlice     `yaml:"o"`
				M map[string]string `yaml:"m"`
			}
			err := c.DecodeString(tc.in, &d)
			if err == nil {
				t.Fatal("expected an error")
			}
			if tc.msg == "" {
				return
			}
			var ye *YamlError
			if !errors.As(err, &ye) || !strings.Contains(ye.Msg, tc.msg) || ye.Line != tc.line {
				t.Errorf("got %v (line %d), want %q at line %d", err, ye.Line, tc.msg, tc.line)
			}
		})
	}

	// An anchor can be used for a MapSlice and for other types.
	var shared struct {
		O yaml.MapSlice     `yaml:"o"`
		M map[string]string `yaml:"m"`
	}
	if err := c.DecodeString("o: &m {k: 007}\nm: *m\n", &shared); err != nil || shared.M["k"] != "007" || shared.O[0].Value != uint64(7) {
		t.Errorf("shared anchor: got %+v, %v", shared, err)
	}

	var item struct {
		I yaml.MapItem `yaml:"i"`
	}
	err := c.DecodeString("i:\n  a: 1\n  b: 2\n", &item)
	var ye *YamlError
	if !errors.As(err, &ye) || ye.Path != "$.i" || ye.Line != 2 {
		t.Errorf("MapItem with two keys: got %v", err)
	}
	if err := c.DecodeString("i: {k: \"\\u00e9\"}\n", &item); err != nil || item.I.Key != "k" || item.I.Value != "é" {
		t.Errorf("MapItem: got %+v, %v", item.I, err)
	}
}

// Explicit keys (`? key`) are checked and decoded like plain keys.
func TestYamlStrictExplicitKeys(t *testing.T) {
	c := strictCodec(YamlStrict)
	var s struct {
		Name string `yaml:"name"`
	}
	if err := c.DecodeString("? name\n: 007\n", &s); err != nil || s.Name != "007" {
		t.Errorf("known explicit key: got %+v, %v", s, err)
	}
	err := c.DecodeString("? nmea\n: x\n", &s)
	var ye *YamlError
	if !errors.As(err, &ye) || ye.Path != "$.nmea" || ye.Line != 1 {
		t.Errorf("unknown explicit key: got %v", err)
	}
	var m map[string]int
	if err := c.DecodeString("? 007\n: 1\n", &m); err != nil || m["007"] != 1 {
		t.Errorf("explicit key into map[string]int: got %v, %v", m, err)
	}
	var o struct {
		O yaml.MapSlice `yaml:"o"`
	}
	if err := c.DecodeString("o:\n  ? x\n  : 2\n  y: 3\n", &o); err != nil ||
		!reflect.DeepEqual(o.O, yaml.MapSlice{{Key: "x", Value: uint64(2)}, {Key: "y", Value: uint64(3)}}) {
		t.Errorf("explicit key in MapSlice: got %#v, %v", o.O, err)
	}
}

func TestYamlStrictMapSliceTagsAnchorsAndSyntax(t *testing.T) {
	var v struct {
		O yaml.MapSlice `yaml:"o"`
	}
	in := "o:\n  &k ak: 1\n  !!str 007: !!str 010\n  n: !!str null\n  i: !!int \"7\"\n  s: !!seq [a]\n  m: !!map {x: 1}\n  r: *k\n"
	if err := strictCodec(YamlStrict).DecodeString(in, &v); err != nil {
		t.Fatal(err)
	}
	want := yaml.MapSlice{
		{Key: "ak", Value: uint64(1)},
		{Key: "007", Value: "010"},
		{Key: "n", Value: "null"},
		{Key: "i", Value: 7}, // !!int gives an int
		{Key: "s", Value: []interface{}{"a"}},
		{Key: "m", Value: yaml.MapSlice{{Key: "x", Value: uint64(1)}}},
		{Key: "r", Value: "ak"},
	}
	if !reflect.DeepEqual(v.O, want) {
		t.Errorf("got  %#v\nwant %#v", v.O, want)
	}

	// YamlStrictSyntax rules apply inside ordered values too, with positions.
	strictSyntax := strictCodec(YamlStrict, YamlStrictSyntax)
	for name, doc := range map[string]string{
		"anchor value": "o:\n  a: &x 1\n",
		"anchor key":   "o:\n  &x a: 1\n",
		"alias":        "base: 1\no:\n  a: *base\n",
		"tag value":    "o:\n  a: !!str 1\n",
		"tag key":      "o:\n  !!str a: 1\n",
		"merge":        "o:\n  <<: {a: 1}\n",
		"anchor on it": "o: &x\n  a: 1\n",
	} {
		var d struct {
			Base int           `yaml:"base"`
			O    yaml.MapSlice `yaml:"o"`
		}
		err := strictSyntax.DecodeString(doc, &d)
		var ye *YamlError
		if !errors.As(err, &ye) || ye.Line == 0 {
			t.Errorf("%s: got %v", name, err)
		}
	}

	// A scalar that cannot be resolved reports its position and path.
	err := strictCodec(YamlStrict).DecodeString("o:\n  a: !!bool maybe\n", &v)
	var ye *YamlError
	if !errors.As(err, &ye) || ye.Path != "$.o.a" || ye.Line != 2 {
		t.Errorf("bad scalar: got %v", err)
	}
}
