package yaml

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"net/netip"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"
	"time"
	"unicode/utf8"
)

var strict = DecodeOptions{Strict: true}

func decodeAs[T any](t *testing.T, doc string, o DecodeOptions) T {
	t.Helper()
	var v T
	if err := Decode([]byte(doc), &v, o); err != nil {
		t.Fatalf("%q: %v", doc, err)
	}
	return v
}

func wantError(t *testing.T, err error, want string) *Error {
	t.Helper()
	if err == nil {
		t.Fatalf("no error, want %q", want)
	}
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("got error  %v\nwant error %s", err, want)
	}
	var e *Error
	errors.As(err, &e)
	return e
}

func TestDecodeErrors(t *testing.T) {
	type doc struct {
		N    int8              `yaml:"n"`
		U    uint              `yaml:"u"`
		F    float32           `yaml:"f"`
		B    bool              `yaml:"b"`
		S    string            `yaml:"s"`
		L    []int             `yaml:"l"`
		A    [2]int            `yaml:"a"`
		M    map[string]int    `yaml:"m"`
		I    map[int]int       `yaml:"i"`
		K    map[any]int       `yaml:"k"`
		Any  any               `yaml:"any"`
		D    *doc              `yaml:"d"`
		T    time.Time         `yaml:"t"`
		Dur  time.Duration     `yaml:"dur"`
		Addr netip.Addr        `yaml:"addr"`
		Str  fmt.Stringer      `yaml:"str"`
		Ch   chan int          `yaml:"ch"`
		Raw  []byte            `yaml:"raw"`
		Arr  [2]byte           `yaml:"arr"`
		Ms   MapSlice          `yaml:"ms"`
		Mi   MapItem           `yaml:"mi"`
		Deep map[string][]*doc `yaml:"deep"`
	}
	for _, tc := range []struct{ in, want string }{
		{"n: x", `yaml: line 1, column 4: $.n: cannot decode "x" into int8`},
		{"n: 128", `$.n: "128" is out of range for int8`},
		{"n: -129", `$.n: "-129" is out of range for int8`},
		{"n: 1.5", `$.n: cannot decode "1.5" into int8`},
		{"n: .inf", `$.n: cannot decode ".inf" into int8`},
		{"n: [1]", `$.n: cannot decode a sequence into int8`},
		{"n: true", `$.n: cannot decode "true" into int8`},
		{"n: 1e300", `$.n: "1e300" is out of range for int8`},
		{"u: -1", `$.u: "-1" is out of range for uint`},
		{"u: 18446744073709551616", `is out of range for uint`},
		{"f: 1.0e39", `$.f: "1.0e39" is out of range for float32`},
		{"f: x", `$.f: cannot decode "x" into float32`},
		{"f: _1", `$.f: cannot decode "_1" into float32`},
		{"b: 'yes'", `$.b: cannot decode "yes" into bool`},
		{"b: 1", `$.b: cannot decode "1" into bool`},
		{"s: {a: b}", `$.s: cannot decode a mapping into string`},
		{"l: 1", `$.l: cannot decode "1" into []int`},
		{"l: [1, 2, x]", `line 1, column 11: $.l[2]: cannot decode "x" into int`},
		{"a: [1, 2, 3]", `$.a: 3 values do not fit in [2]int`},
		{"m: []", `$.m: cannot decode a sequence into map[string]int`},
		{"m: {a: x}", `$.m.a: cannot decode "x" into int`},
		{"m: {a b: x}", `$.m["a b"]: cannot decode "x" into int`},
		{"m: {? [a] : 1}", `$.m["?"]: a sequence cannot be a key of map[string]int`},
		{"i: {a: 1}", `$.i.a: cannot decode "a" into int`},
		{"i: {1: 1, 0x1: 2}", `mapping key "0x1" has the same value as an earlier key`},
		{"k: {!!binary YQ==: 1}", `cannot be a key of map[interface {}]int`},
		{"any: {1: 1, 0x1: 2}", `$.any["0x1"]`[:5]},
		{"any: {1: 1, 0x1: 2}", `mapping key "0x1" has the same value as an earlier key`},
		{"any: {? {a: b} : 1}", `$.any: a mapping cannot be a key here`},
		{"any: !!int x", `$.any: "x" is not a valid !!int`},
		{"any: !!str [a]", `$.any: a !!str cannot be a sequence`},
		{"any: [!!int {a: b}]", `$.any[0]: a !!int cannot be a mapping`},
		{"any: {!!int x: 1}", `"x" is not a valid !!int`},
		{"d: x", `$.d: cannot decode "x" into yaml.doc`},
		{"d: {d: {n: x}}", `$.d.d.n: cannot decode "x" into int8`},
		{"t: yesterday", `$.t: cannot decode "yesterday" into time.Time`},
		{"t: [1]", `$.t: cannot decode a sequence into time.Time`},
		{"t: 5", `$.t: cannot decode "5" into time.Time`},
		{"dur: 5", `$.dur: cannot decode "5" into time.Duration`},
		{"dur: soon", `$.dur: cannot decode "soon" into time.Duration`},
		{"addr: nope", `$.addr: ParseAddr("nope")`},
		{"addr: [1]", `$.addr: cannot decode a sequence into netip.Addr`},
		{"addr: !!int x", `$.addr: "x" is not a valid !!int`},
		{"str: x", `$.str: cannot decode "x" into fmt.Stringer`},
		{"ch: x", `$.ch: cannot decode into chan int`},
		{"raw: x", `$.raw: cannot decode "x" into []uint8`},
		{"raw: !!binary '%'", `$.raw: "%" is not a valid !!binary`},
		{"arr: !!binary YWJj", `$.arr: 3 bytes do not fit in [2]uint8`},
		{"ms: [a]", `$.ms: cannot decode a sequence into yaml.MapSlice`},
		{"ms: {? [a] : 1}", `$.ms: a sequence cannot be a key of yaml.MapSlice`},
		{"mi: [a]", `$.mi: cannot decode a sequence into yaml.MapItem`},
		{"mi: {a: 1, b: 2}", `$.mi: a yaml.MapItem needs a mapping with exactly one key, got 2`},
		{"deep:\n  x.y:\n    - n: 1\n    - n: z\n", `line 4, column 10: $.deep["x.y"][1].n: cannot decode "z" into int8`},
		{"s: " + strings.Repeat("x", 100) + "\nn: " + strings.Repeat("y", 100), `cannot decode "` + strings.Repeat("y", 37) + `..." into int8`},
	} {
		var v doc
		wantError(t, Decode([]byte(tc.in), &v, DecodeOptions{}), tc.want)
		var w doc
		wantError(t, Decode([]byte(tc.in), &w, strict), tc.want)
		if !reflect.DeepEqual(w, doc{}) {
			t.Errorf("%s: strict decoding changed the target in spite of an error: %+v", tc.in, w)
		}
	}
}

func TestDecodeTargets(t *testing.T) {
	for _, v := range []any{nil, 1, map[string]any{}, (*int)(nil)} {
		wantError(t, Unmarshal([]byte("a: 1"), v), "decoding needs a non-nil pointer")
		wantError(t, NewDecoder(strings.NewReader("a: 1"), DecodeOptions{}).Decode(v), "decoding needs a non-nil pointer")
		wantError(t, DecodeAll([]byte("a: 1"), v, DecodeOptions{}), "yaml: ")
	}
	var m map[string]any
	wantError(t, DecodeAll([]byte("a: 1"), &m, DecodeOptions{}), "DecodeAll needs a pointer to a slice, got *map[string]interface {}")

	if err := Unmarshal([]byte("# nothing\n"), &m); err != nil || m != nil {
		t.Errorf("empty input: got %v, %v", m, err)
	}
	if err := Decode(nil, &m, DecodeOptions{}); err != io.EOF {
		t.Errorf("empty input: got %v, want io.EOF", err)
	}

	type node struct {
		Name string `yaml:"name"`
		Next *node  `yaml:"next"`
	}
	old := &node{Name: "old", Next: &node{Name: "next"}}
	p := old
	if err := Unmarshal([]byte("name: new"), &p); err != nil || p.Name != "new" || p.Next != nil || old.Name != "old" {
		t.Errorf("a pointer gets a new value: got %+v, old %+v, %v", p, old, err)
	}
	if err := Unmarshal([]byte("null"), &p); err != nil || p != nil {
		t.Errorf("null: got %+v, %v", p, err)
	}
	p = old
	if err := Unmarshal([]byte("name: [1]"), &p); err == nil || p != old {
		t.Errorf("error: got %+v, %v", p, err)
	}
	// Inside a value, what a pointer points to is the default, and is not changed.
	if err := Unmarshal([]byte("next: {next: {name: x}}"), old); err != nil || old.Next.Name != "next" || old.Next.Next.Name != "x" {
		t.Errorf("got %+v, %v", old.Next, err)
	}
	inner := old.Next
	if err := Unmarshal([]byte("next: {name: y}"), old); err != nil || inner.Name != "next" || old.Next.Name != "y" {
		t.Errorf("got %+v and %+v, %v", inner, old.Next, err)
	}
}

func TestDecodeUTF16(t *testing.T) {
	for _, order := range []binary.AppendByteOrder{binary.LittleEndian, binary.BigEndian} {
		data := utf16Text("name: héllo 😀\r\nlist: [1]\r\n", order)
		var v struct {
			Name string
			List []int
		}
		if err := Decode(data, &v, strict); err != nil || v.Name != "héllo 😀" || len(v.List) != 1 {
			t.Errorf("got %+v, %v", v, err)
		}
		var all []any
		if err := DecodeAll(data, &all, DecodeOptions{}); err != nil || len(all) != 1 {
			t.Errorf("got %v, %v", all, err)
		}
	}
	var v any
	bad := []byte("\xff\xfea")
	wantError(t, Unmarshal(bad, &v), "invalid UTF-16 text")
	wantError(t, DecodeAll(bad, &[]any{}, DecodeOptions{}), "invalid UTF-16 text")
	d := NewDecoder(strings.NewReader(string(bad)), DecodeOptions{})
	wantError(t, d.Decode(&v), "invalid UTF-16 text")
	wantError(t, d.Decode(&v), "invalid UTF-16 text")
}

// ---- strict mode ----

type strictDoc struct {
	Code  string            `yaml:"code"`
	Ptr   *string           `yaml:"ptr"`
	Tags  []string          `yaml:"tags"`
	Map   map[string]string `yaml:"map"`
	Num   int               `yaml:"num"`
	Any   any               `yaml:"any"`
	Addr  version           `yaml:"addr"`
	Items []strictDoc       `yaml:"items"`
}

// version shows the text an encoding.TextUnmarshaler receives.
type version string

func (v *version) UnmarshalText(b []byte) error { *v = version("v" + string(b)); return nil }

func TestStrictKeepsText(t *testing.T) {
	const in = "code: 007\nptr: 1.0\ntags: [0x1F, True, 1e3, ~, 1_0]\nmap: {1.0: 2.50, 010: yes}\nnum: 010\nany: {1.0: 010}\naddr: 1.10\n"
	got := decodeAs[strictDoc](t, in, strict)
	one := "1.0"
	want := strictDoc{Code: "007", Ptr: &one, Tags: []string{"0x1F", "True", "1e3", "", "1_0"},
		Map: map[string]string{"1.0": "2.50", "010": "yes"}, Num: 8, Any: map[string]any{"1": uint64(8)}, Addr: "v1.10"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("strict:\n got %+v\nwant %+v", got, want)
	}
	one = "1"
	want = strictDoc{Code: "7", Ptr: &one, Tags: []string{"31", "true", "1e3", "", "10"},
		Map: map[string]string{"1": "2.5", "8": "yes"}, Num: 8, Any: map[string]any{"1": uint64(8)}, Addr: "v1.1"}
	if got := decodeAs[strictDoc](t, in, DecodeOptions{}); !reflect.DeepEqual(got, want) {
		t.Errorf("default:\n got %+v\nwant %+v", got, want)
	}
	if got := decodeAs[map[string]any](t, "1.0: {1.0: !!str 1.0}\n~: x", strict); !reflect.DeepEqual(got, map[string]any{"1.0": map[string]any{"1": "1.0"}, "": "x"}) {
		t.Errorf("got %#v", got)
	}
}

func TestStrictReportsEverything(t *testing.T) {
	in := `code: ok
typo: 1
num: x
items:
  - code: [1]
    nested.key: 1
  - num: 1.5
`
	v := strictDoc{Code: "before"}
	err := Decode([]byte(in), &v, strict)
	want := `yaml: line 2, column 1: $.typo: unknown field "typo" in yaml.strictDoc
yaml: line 3, column 6: $.num: cannot decode "x" into int
yaml: line 5, column 11: $.items[0].code: cannot decode a sequence into string
yaml: line 6, column 5: $.items[0]["nested.key"]: unknown field "nested.key" in yaml.strictDoc
yaml: line 7, column 10: $.items[1].num: cannot decode "1.5" into int`
	if err == nil || err.Error() != want {
		t.Errorf("got\n%v\nwant\n%s", err, want)
	}
	if !reflect.DeepEqual(v, strictDoc{Code: "before"}) {
		t.Errorf("the target changed: %+v", v)
	}
	err = Decode([]byte(in), &v, DecodeOptions{})
	wantError(t, err, `yaml: line 3, column 6: $.num: cannot decode "x" into int`)
	if strings.Contains(err.Error(), "\n") {
		t.Errorf("the default reports the first error only, got %v", err)
	}

	var many strings.Builder
	for i := range 1000 {
		fmt.Fprintf(&many, "k%d: 1\n", i)
	}
	if n := strings.Count(Decode([]byte(many.String()), &v, strict).Error(), "\n") + 1; n != maxErrors {
		t.Errorf("%d errors reported, want %d", n, maxErrors)
	}
}

func TestStrictUnknownFieldsThroughAliasesAndMerges(t *testing.T) {
	type inner struct{ A int }
	var v struct {
		Base map[string]int
		X, Y inner
	}
	if err := Decode([]byte("base: &b {a: 1, zz: 2}\nx: {<<: *b}\n"), &v, strict); err != nil || v.X.A != 1 {
		t.Errorf("merged keys the struct does not declare are ignored: %+v, %v", v, err)
	}
	e := wantError(t, Decode([]byte("base: &b {a: 1, zz: 2}\nx: *b\n"), &v, strict), `$.x.zz: unknown field "zz"`)
	if e.Line != 1 || e.Column != 17 {
		t.Errorf("got line %d, column %d", e.Line, e.Column)
	}
}

func TestStrictSyntax(t *testing.T) {
	in := "a: &x 1\nb: [*x, !!str c]\nm:\n  <<: {k: &y v}\n  d: 1\n"
	want := `yaml: line 1, column 7: $.a: anchors are not allowed
yaml: line 2, column 5: $.b[0]: aliases are not allowed
yaml: line 2, column 15: $.b[1]: tags are not allowed
yaml: line 4, column 3: $.m: merge keys are not allowed
yaml: line 4, column 14: $.m.k: anchors are not allowed`
	o := DecodeOptions{Strict: true, StrictSyntax: true}
	var v any
	if err := Decode([]byte(in), &v, o); err == nil || err.Error() != want || v != nil {
		t.Errorf("got\n%v\nwant\n%s", err, want)
	}
	two := "a: 1\n---\nb: 2\n"
	e := wantError(t, Decode([]byte(two), &v, o), "multi-document streams are not allowed")
	if e.Line != 2 {
		t.Errorf("got line %d", e.Line)
	}
	// A stream is what DecodeAll and Decoder are for.
	var all []map[string]int
	if err := DecodeAll([]byte(two), &all, o); err != nil || len(all) != 2 {
		t.Errorf("got %v, %v", all, err)
	}
	wantError(t, DecodeAll([]byte("a: 1\n---\nb: &x 2\n"), &all, o), "line 3, column 7: $.b: anchors are not allowed")
}

// ---- types that decode themselves ----

type selfBytes struct{ text string }

func (s *selfBytes) UnmarshalYAML(b []byte) error {
	s.text = string(b)
	if s.text == "bad" {
		return errSelf
	}
	return nil
}

type selfBytesContext struct{ text string }

func (s *selfBytesContext) UnmarshalYAML(ctx context.Context, b []byte) error {
	s.text = fmt.Sprint(ctx != nil, " ", string(b))
	return nil
}

type selfValueContext struct{ n int }

func (s *selfValueContext) UnmarshalYAML(ctx context.Context, f func(any) error) error {
	return f(&s.n)
}

var errSelf = errors.New("self-made error")

// selfValue accepts a number or {n: number}.
type selfValue struct{ N int }

func (s *selfValue) UnmarshalYAML(unmarshal func(any) error) error {
	if err := unmarshal(&s.N); err == nil {
		return nil
	}
	type plain selfValue
	if err := unmarshal((*plain)(s)); err != nil {
		return err
	}
	if s.N < 0 {
		return errSelf
	}
	return nil
}

type treeNode interface{ Kind() int }

// Node has the name of the syntax tree type that such methods take elsewhere.
type Node interface{ treeNode }

type selfTree struct{ N int }

func (s *selfTree) UnmarshalYAML(Node) error { return nil }

type selfOther struct{ N int }

func (s *selfOther) UnmarshalYAML(*strings.Builder) error { return errSelf }

func TestCustomUnmarshalers(t *testing.T) {
	type doc struct {
		B  selfBytes             `yaml:"b"`
		BP *selfBytes            `yaml:"bp"`
		BC selfBytesContext      `yaml:"bc"`
		V  selfValue             `yaml:"v"`
		VL []*selfValue          `yaml:"vl"`
		VM map[string]selfValue  `yaml:"vm"`
		VC selfValueContext      `yaml:"vc"`
		O  selfOther             `yaml:"o"`
		I  *big.Int              `yaml:"i"`
		K  map[netip.Addr]string `yaml:"k"`
	}
	in := "b: 007\nbp: {a: 1}\nbc: 'x'\nv: 1\nvl: [2, {n: 3}, ~]\nvm: {a: 4}\nvc: 5\no: {n: 6}\ni: 12345678901234567890123\nk: {10.0.0.1: a}\n"
	for _, o := range []DecodeOptions{{}, strict} {
		v := decodeAs[doc](t, in, o)
		big1, _ := new(big.Int).SetString("12345678901234567890123", 10)
		want := doc{B: selfBytes{"007"}, BP: &selfBytes{"{a: 1}"}, BC: selfBytesContext{"true 'x'"}, V: selfValue{1},
			VL: []*selfValue{{2}, {3}, nil}, VM: map[string]selfValue{"a": {4}}, VC: selfValueContext{5}, O: selfOther{6},
			I: big1, K: map[netip.Addr]string{netip.MustParseAddr("10.0.0.1"): "a"}}
		if !reflect.DeepEqual(v, want) {
			t.Errorf("got  %+v\nwant %+v", v, want)
		}
	}

	var v doc
	err := Unmarshal([]byte("b: bad"), &v)
	if e := wantError(t, err, "line 1, column 4: $.b: self-made error"); !errors.Is(err, errSelf) || e.Err != errSelf {
		t.Errorf("the cause is lost: %#v", err)
	}
	wantError(t, Unmarshal([]byte("v: {n: -1}"), &v), "$.v: self-made error")
	// An error from the function already says where.
	err = Unmarshal([]byte("vl:\n  - {n: x}"), &v)
	if got := err.Error(); got != `yaml: line 2, column 9: $.vl[0].n: cannot decode "x" into int` {
		t.Errorf("got %v", got)
	}
	err = Decode([]byte("vl:\n  - {n: x, zz: 1}\nvc: y"), &v, strict)
	if got := err.Error(); got != `yaml: line 2, column 9: $.vl[0].n: cannot decode "x" into int
yaml: line 2, column 12: $.vl[0].zz: unknown field "zz" in yaml.plain
yaml: line 3, column 5: $.vc: cannot decode "y" into int` {
		t.Errorf("got %v", got)
	}
	var tree struct{ T selfTree }
	wantError(t, Unmarshal([]byte("t: {n: 1}"), &tree), "$.t: the UnmarshalYAML method of yaml.selfTree has an unsupported signature")
}

type badTarget struct{}

func (*badTarget) UnmarshalYAML(f func(any) error) error { return f(1) }

// subDocument decodes its text as a document of its own.
type subDocument struct{ N int }

func (s *subDocument) UnmarshalYAML(b []byte) error {
	type plain subDocument
	return Unmarshal(b, (*plain)(s))
}

func TestCustomUnmarshalerErrors(t *testing.T) {
	var v struct {
		B badTarget
		S subDocument
	}
	wantError(t, Unmarshal([]byte("b: 1"), &v), "$.b: yaml: decoding needs a non-nil pointer, got int")
	// Positions inside the method's text are relative; the outer one is given too.
	e := wantError(t, Unmarshal([]byte("x: 1\ns:\n  n: z\n"), &v), `line 3, column 3: $.s: yaml: line 1, column 4: $.n: cannot decode "z" into int`)
	if e.Line != 3 {
		t.Errorf("got %+v", e)
	}
}

func TestRenderedText(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"b: 1\na:\n    - x\n    -   y: 'z'\n        w: \"\\t\"\n", "b: 1\na:\n- x\n- y: 'z'\n  w: \"\\t\""},
		{"{b: 1, a: [x, {y: 'z'}], c: }", "{b: 1, a: [x, {y: 'z'}], c: null}"},
		{"a: # comment\n  b: 1 # comment\n", "a:\n  b: 1"},
		{"a: &x [1, 2]\nb: *x\nc: &y {k: v}\nd: {<<: *y}\n", "a: [1, 2]\nb: [1, 2]\nc: {k: v}\nd: {<<: {k: v}}"},
		{"a: &x\n  - a, b\n  - 1\n  - 'q'\nb: [*x]\n", "a:\n- a, b\n- 1\n- 'q'\nb: [[\"a, b\", 1, 'q']]"},
		{"!!str : 1\na: {!foo : b}\n", "!!str : 1\na: {!foo : b}"},
		{"a: |\n  x\n  y\n", "a: |\n  x\n  y\n"},
		{"a: |\n  x\nb: 1\n", "a: |\n  x\nb: 1"},
		{"a: >\n  x\n  y\n", "a: |\n  x y\n"},
		{"a: x\n  y\n", "a: x y"},
		{"? [a, b]\n: c\n? x\n: \n", "[a, b]: c\nx: null"},
		{"? a\n  b\n: c\n", "a b: c"},
		{"a: !foo\n  b: !!str 1\nc: !x\nd: !!set {e}\n", "a: !foo\n  b: !!str 1\nc: !x\nd: !!set {e: null}"},
		{"- !foo\n  a: 1\n- !<tag:example.com,2000:x> b\n- !<a%25b> c\n- !a%3Eb%20c d\n", "- !foo\n  a: 1\n- !<tag:example.com,2000:x> b\n- !<a%25b> c\n- !<!a%3Eb%20c> d"},
		{"!foo\na: 1\n", "!foo\na: 1"},
		{"[]", "[]"},
		{" ---", `"---"`},
		{"&a :: *a", `:: ":"`},
		{"a: &x !foo 12\nb: [*x]\nc: *x", "a: !foo 12\nb: [!foo 12]\nc: !foo 12"},
		{" --- a: ... b", `"--- a": "... b"`},
		{"a: ~\nb: NULL\n", "a: null\nb: null"},
	} {
		v := decodeAs[selfBytes](t, tc.in, DecodeOptions{})
		if v.text != tc.want {
			t.Errorf("%q:\n got %q\nwant %q", tc.in, v.text, tc.want)
		}
		var before, after any
		if err := Unmarshal([]byte(tc.in), &before); err != nil {
			continue // it has a key that is not a scalar
		}
		if err := Unmarshal([]byte(v.text), &after); err != nil || !reflect.DeepEqual(before, after) {
			t.Errorf("%q: the text means %#v (%v), want %#v", tc.in, after, err, before)
		}
	}
}

// ---- anchors, aliases and merge keys ----

func TestAliases(t *testing.T) {
	type inner struct{ A, B string }
	var v struct {
		P1, P2 *inner
		S      inner
		L      []inner
		M      map[string]*inner
		Any    any
		Order  MapSlice
	}
	in := "p1: &x {a: 007, b: y}\np2: *x\ns: *x\nl: [*x, *x]\nm: {k: *x}\nany: [*x, *x]\norder: *x\n"
	if err := Unmarshal([]byte(in), &v); err != nil {
		t.Fatal(err)
	}
	if v.P1 != v.P2 || v.M["k"] != v.P1 {
		t.Error("pointers made from one anchor should be the same")
	}
	if want := (inner{"7", "y"}); *v.P1 != want || v.S != want || v.L[0] != want || v.L[1] != want {
		t.Errorf("got %+v", v)
	}
	if want := map[string]any{"a": uint64(7), "b": "y"}; !reflect.DeepEqual(v.Any, []any{want, want}) {
		t.Errorf("got %#v", v.Any)
	}
	if !reflect.DeepEqual(v.Order, MapSlice{{"a", uint64(7)}, {"b", "y"}}) {
		t.Errorf("got %#v", v.Order)
	}

	// An alias is decoded over existing values, as its text would be.
	v.S, v.P2 = inner{"old", "old"}, &inner{"old", "old"}
	if err := Unmarshal([]byte("any: &x {a: new}\ns: *x\np2: *x\n"), &v); err != nil || v.S != (inner{"new", "old"}) || *v.P2 != (inner{"new", "old"}) {
		t.Errorf("got %+v, %+v, %v", v.S, v.P2, err)
	}
	// A null keeps what is there, and that is not shared with other targets.
	w := struct{ A, B []int }{A: []int{1}}
	if err := Unmarshal([]byte("a: &n ~\nb: *n\n"), &w); err != nil || w.B != nil || len(w.A) != 1 {
		t.Errorf("got %+v, %v", w, err)
	}
	// Names can be defined again, and end with their document.
	if got := decodeAs[map[string]int](t, "a: &x 1\nb: *x\nc: &x 2\nd: *x\n", strict); !reflect.DeepEqual(got, map[string]int{"a": 1, "b": 1, "c": 2, "d": 2}) {
		t.Errorf("got %v", got)
	}
	var all []any
	wantError(t, DecodeAll([]byte("a: &x 1\n---\nb: *x\n"), &all, DecodeOptions{}), `line 3, column 4: unknown anchor "x"`)
	if got := decodeAs[map[string]string](t, "&k a: &v b\n*v : *k\n", strict); !reflect.DeepEqual(got, map[string]string{"a": "b", "b": "a"}) {
		t.Errorf("got %v", got)
	}
}

func TestSelfContainingAnchors(t *testing.T) {
	for _, in := range []string{
		"&x [*x]", "a: &x {b: *x}", "a: &x {<<: *x}", "a: &x {b: {<<: *x}}", "a: &x {<<: [{k: v}, *x]}", "a: &x [&y [*x, *y]]", "&x a: {k: &x [*x]}",
	} {
		for name, v := range map[string]any{
			"any": new(any), "MapSlice": new(struct{ A any }), "bytes": new(selfBytes), "ordered": new(MapSlice),
		} {
			for _, o := range []DecodeOptions{{}, strict} {
				err := Decode([]byte(in), v, o)
				if err == nil {
					t.Errorf("%s into %s: no error, got %+v", in, name, v)
				}
			}
		}
	}
	var v any
	e := wantError(t, Unmarshal([]byte("a: &x\n  - 1\n  - *x\n"), &v), `$.a[1]: anchor "x" contains itself`)
	if e.Line != 3 {
		t.Errorf("reported at line %d, want the alias", e.Line)
	}
}

func TestMergeKeys(t *testing.T) {
	const in = `
base: &base {a: 1, b: 1}
other: &other {b: 2, c: 2}
x:
  first: 0
  <<: [*base, *other]
  a: 9
  last: 0
`
	var v struct {
		X struct {
			A, B, C int
			First   *int
			Rest    map[string]int `yaml:",inline"`
		}
	}
	if err := Unmarshal([]byte(in), &v); err != nil || v.X.A != 9 || v.X.B != 1 || v.X.C != 2 || v.X.First == nil || !reflect.DeepEqual(v.X.Rest, map[string]int{"last": 0}) {
		t.Errorf("got %+v, %v", v, err)
	}
	var o struct{ X MapSlice }
	if err := Unmarshal([]byte(in), &o); err != nil {
		t.Fatal(err)
	}
	want := MapSlice{{"first", uint64(0)}, {"b", uint64(1)}, {"c", uint64(2)}, {"a", uint64(9)}, {"last", uint64(0)}}
	if !reflect.DeepEqual(o.X, want) {
		t.Errorf("got  %v\nwant %v", o.X, want)
	}
	for _, tc := range []struct{ in, want string }{
		{"{<<: 1}", `$: a merge key needs a mapping or a sequence of mappings`},
		{"{<<: }", `a merge key needs a mapping`},
		{"{<<: [{a: 1}, b]}", `a merge key needs a mapping`},
		{"a: &x 1\nb: {<<: *x}", `line 2, column 9: $.b: a merge key needs a mapping`},
	} {
		for _, target := range []any{new(any), new(map[string]any), new(map[string]map[string]string), new(MapSlice)} {
			wantError(t, Decode([]byte(tc.in), target, strict), tc.want)
		}
	}
	if got := decodeAs[any](t, "{'<<': {a: 1}}", DecodeOptions{}); !reflect.DeepEqual(got, map[string]any{"<<": map[string]any{"a": uint64(1)}}) {
		t.Errorf("a quoted << is an ordinary key, got %v", got)
	}
	if got := decodeAs[map[string]int](t, "{!!merge <<: {a: 1}, b: 2}", DecodeOptions{}); got["a"] != 1 || got["b"] != 2 {
		t.Errorf("got %v", got)
	}
}

// ---- ordered maps ----

func TestMapSlice(t *testing.T) {
	const in = "z: 1\n007: {y: 1, x: [{w: 1, v: 2}, 3]}\na: ~\n"
	want := MapSlice{{"z", uint64(1)}, {uint64(7), map[string]any{"y": uint64(1), "x": []any{map[string]any{"w": uint64(1), "v": uint64(2)}, uint64(3)}}}, {"a", nil}}
	if got := decodeAs[MapSlice](t, in, DecodeOptions{}); !reflect.DeepEqual(got, want) {
		t.Errorf("default:\n got %v\nwant %v", got, want)
	}
	want = MapSlice{{"z", uint64(1)}, {"007", MapSlice{{"y", uint64(1)}, {"x", []any{MapSlice{{"w", uint64(1)}, {"v", uint64(2)}}, uint64(3)}}}}, {"a", nil}}
	if got := decodeAs[MapSlice](t, in, strict); !reflect.DeepEqual(got, want) {
		t.Errorf("strict:\n got %v\nwant %v", got, want)
	}
	item := decodeAs[MapItem](t, "a: {b: 1}", strict)
	if !reflect.DeepEqual(item, MapItem{"a", MapSlice{{"b", uint64(1)}}}) {
		t.Errorf("got %v", item)
	}
	shared := decodeAs[MapSlice](t, "a: &x {b: 1}\nc: [*x]\nd: &y [1]\ne: *y\n", strict)
	if !reflect.DeepEqual(shared, MapSlice{{"a", MapSlice{{"b", uint64(1)}}}, {"c", []any{MapSlice{{"b", uint64(1)}}}}, {"d", []any{uint64(1)}}, {"e", []any{uint64(1)}}}) {
		t.Errorf("got %v", shared)
	}
	wantError(t, Decode([]byte("a: !!str [b]"), &shared, strict), "a !!str cannot be a sequence")
	wantError(t, Decode([]byte("a: !!int b"), &shared, strict), `$.a: "b" is not a valid !!int`)

	m := MapSlice{{"a", 1}, {2, "b"}, {nil, 3}, {[]int{1}, 4}}.ToMap()
	if !reflect.DeepEqual(m, map[any]any{"a": 1, 2: "b", nil: 3}) {
		t.Errorf("ToMap: got %v", m)
	}
}

// foreign has the MapSlice of another YAML package.
func TestForeignMapSlice(t *testing.T) {
	type MapItem struct{ Key, Value any }
	type MapSlice []MapItem
	got := decodeAs[MapSlice](t, "b: 1\na: {d: 1, c: 2}\n", strict)
	want := MapSlice{{"b", uint64(1)}, {"a", MapSlice{{"d", uint64(1)}, {"c", uint64(2)}}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %#v\nwant %#v", got, want)
	}
	if out, err := Marshal(want); err != nil || string(out) != "b: 1\na:\n  d: 1\n  c: 2\n" {
		t.Errorf("got %q, %v", out, err)
	}
	item := decodeAs[MapItem](t, "b: {a: 1}\n", strict)
	if out, err := Marshal(item); err != nil || string(out) != "b:\n- a: 1\n" {
		t.Errorf("got %q, %v", out, err)
	}
}

// ---- struct fields ----

type hiddenBase struct {
	ID string `yaml:"id"`
}

func TestStructFields(t *testing.T) {
	type deep struct {
		D int            `yaml:"d"`
		M map[string]int `yaml:",inline"`
	}
	type base struct {
		*deep `yaml:",inline"`
		B     int `yaml:"b"`
	}
	type Base struct {
		Deep *struct {
			D int `yaml:"d"`
		} `yaml:",inline"`
		B int `yaml:"b"`
	}
	var v struct {
		hiddenBase `yaml:",inline"`
		Base       Base             `yaml:",inline"`
		Rest       *map[string]bool `yaml:",inline"`
		Ten        int              `yaml:"10"`
		Yes        int              `yaml:"yes"`
		private    int
	}
	if err := Decode([]byte("id: 1\nb: 2\nd: 3\n10: 4\nyes: 5\nprivate: true\n"), &v, strict); err != nil {
		t.Fatal(err)
	}
	if v.ID != "1" || v.Base.B != 2 || v.Base.Deep.D != 3 || v.Ten != 4 || v.Yes != 5 || !(*v.Rest)["private"] || v.private != 0 {
		t.Errorf("got %+v", v)
	}
	if err := Unmarshal([]byte("0xA: 7"), &v); err != nil || v.Ten != 7 {
		t.Errorf("a key is also found by its value: got %+v, %v", v, err)
	}
	var h struct {
		base `yaml:",inline"`
	}
	if err := Unmarshal([]byte("b: 1\nx: 1"), &h); err != nil || h.B != 1 {
		t.Errorf("got %+v, %v", h, err)
	}
	wantError(t, Unmarshal([]byte("d: 1"), &h), `$.d: field "d" of struct`)

	var dup struct {
		A int `yaml:"x"`
		B int `yaml:"x"`
	}
	wantError(t, Unmarshal([]byte("x: 1"), &dup), `duplicated struct field name "x"`)
	var badInline struct {
		A int `yaml:",inline"`
	}
	wantError(t, Unmarshal([]byte("x: 1"), &badInline), "must be a struct or a map")
}

type recursiveInline struct {
	*recursiveInline `yaml:",inline"`
}

var _ = recursiveInline{}.recursiveInline // used by reflection only

func TestRecursiveInline(t *testing.T) {
	var v recursiveInline
	wantError(t, Unmarshal([]byte("x: 1"), &v), "recursive inline struct")
	_, err := Marshal(v)
	wantError(t, err, "recursive inline struct")
}

func TestNumbers(t *testing.T) {
	type nums struct {
		I   int
		I8  int8
		U   uint64
		F32 float32
		F64 float64
		Big int64
	}
	got := decodeAs[nums](t, "i: '-1_000'\ni8: -128.0\nu: '18446744073709551615'\nf32: 3.4028235e+38\nf64: '1e3'\nbig: '-9223372036854775808'\n", DecodeOptions{})
	want := nums{-1000, -128, math.MaxUint64, math.MaxFloat32, 1000, math.MinInt64}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if f := decodeAs[[]float32](t, "[.inf, -.inf, 16777217, 0.1, !!float 1]", strict); !math.IsInf(float64(f[0]), 1) || !math.IsInf(float64(f[1]), -1) || f[2] != 16777216 || f[3] != 0.1 || f[4] != 1 {
		t.Errorf("got %v", f)
	}
	for _, s := range []string{"-9223372036854775809", "'-9223372036854775809'", "9223372036854775808", "'18446744073709551616'"} {
		var i int64
		wantError(t, Unmarshal([]byte(s), &i), "is out of range for int64")
	}
}

func TestBinary(t *testing.T) {
	in := "!!binary |\n  aGVs\n  bG8=\n"
	if got := decodeAs[[]byte](t, in, strict); string(got) != "hello" {
		t.Errorf("got %q", got)
	}
	if got := decodeAs[string](t, in, strict); got != "hello" {
		t.Errorf("got %q", got)
	}
	if got := decodeAs[[8]byte](t, in, strict); string(got[:]) != "hello\x00\x00\x00" {
		t.Errorf("got %q", got)
	}
	if got := decodeAs[any](t, in, strict); string(got.([]byte)) != "hello" {
		t.Errorf("got %q", got)
	}
}

// ---- streams ----

func TestDecoder(t *testing.T) {
	d := NewDecoder(strings.NewReader("a: 1\n---\na: x\n---\n---\na: 4\n...\n# end\n"), DecodeOptions{})
	type doc struct{ A int }
	var v doc
	if err := d.Decode(&v); err != nil || v.A != 1 {
		t.Fatalf("got %+v, %v", v, err)
	}
	wantError(t, d.Decode(&v), `line 3, column 4: $.a: cannot decode "x" into int`)
	p := &v
	if err := d.Decode(&p); err != nil || p != nil {
		t.Fatalf("got %+v, %v", p, err)
	}
	if err := d.Decode(&v); err != nil || v.A != 4 {
		t.Fatalf("got %+v, %v", v, err)
	}
	for range 2 {
		if err := d.Decode(&v); err != io.EOF {
			t.Fatalf("got %v, want io.EOF", err)
		}
	}

	// Documents before a syntax error are returned.
	d = NewDecoder(strings.NewReader("a: 1\n---\na: [\n---\na: 3\n"), DecodeOptions{})
	if err := d.Decode(&v); err != nil || v.A != 1 {
		t.Fatalf("got %+v, %v", v, err)
	}
	for range 2 {
		wantError(t, d.Decode(&v), "line 4, column 1")
	}
	var all []doc
	wantError(t, DecodeAll([]byte("a: 1\n---\na: [\n"), &all, DecodeOptions{}), "line 3")
	wantError(t, Decode([]byte("a: 1\n---\na: [\n"), &v, DecodeOptions{}), "line 3")
	wantError(t, Decode([]byte("a: [\n"), &v, DecodeOptions{}), "line 1")

	boom := errors.New("boom")
	d = NewDecoder(iotest.ErrReader(boom), DecodeOptions{})
	for range 2 {
		if err := d.Decode(&v); err != boom {
			t.Errorf("got %v", err)
		}
	}
}

func TestDecodeAll(t *testing.T) {
	all := []map[string]int{{"old": 1}}
	if err := DecodeAll([]byte("a: 1\n---\nb: 2\n--- {c: 3}\n"), &all, strict); err != nil || !reflect.DeepEqual(all, []map[string]int{{"a": 1}, {"b": 2}, {"c": 3}}) {
		t.Errorf("got %v, %v", all, err)
	}
	wantError(t, DecodeAll([]byte("a: 1\n---\nb: x\n"), &all, strict), `line 3, column 4: $.b: cannot decode "x" into int`)
	if len(all) != 3 {
		t.Errorf("the slice changed: %v", all)
	}
	if err := DecodeAll(nil, &all, strict); err != nil || all == nil || len(all) != 0 {
		t.Errorf("got %v, %v", all, err)
	}
}

// ---- limits ----

func aliasBomb(levels int) string {
	var b strings.Builder
	b.WriteString("a0: &a0 [x,x,x,x,x,x,x,x,x,x]\n")
	for i := 1; i <= levels; i++ {
		fmt.Fprintf(&b, "a%d: &a%d [%s]\n", i, i, strings.TrimSuffix(strings.Repeat(fmt.Sprintf("*a%d,", i-1), 10), ","))
	}
	return b.String()
}

func mergeBomb(levels int) string {
	var b strings.Builder
	b.WriteString("a0: &a0 {k0: v}\n")
	for i := 1; i <= levels; i++ {
		fmt.Fprintf(&b, "a%d: &a%d {<<: [%s], k%d: v}\n", i, i, strings.TrimSuffix(strings.Repeat(fmt.Sprintf("*a%d,", i-1), 10), ","), i)
	}
	return b.String()
}

// TestHostileInput checks that small inputs cannot use much time or memory.
func TestHostileInput(t *testing.T) {
	type custom struct {
		X map[string]selfValue `yaml:",inline"`
	}
	var chain, merges strings.Builder
	chain.WriteString("- &a0 x\n")
	merges.WriteString("- &a0 {k0: 0}\n")
	for i := 1; i <= 5_000; i++ {
		fmt.Fprintf(&chain, "- &a%d [*a%d]\n", i, i-1)
		if i <= 2_000 {
			fmt.Fprintf(&merges, "- &a%d {<<: *a%d, k%d: %d}\n", i, i-1, i, i)
		}
	}
	// The same chains with the uses before the definitions are followed, so that
	// nothing has been decoded when the last alias is.
	hidden := "unknown:\n  " + strings.ReplaceAll(strings.TrimSuffix(chain.String(), "\n"), "\n", "\n  ") + "\nx: *a5000\n"
	hiddenMerges := "unknown:\n  " + strings.ReplaceAll(strings.TrimSuffix(merges.String(), "\n"), "\n", "\n  ") + "\nx: {<<: *a2000}\n"

	inputs := map[string]string{
		"alias bomb": aliasBomb(50), "merge bomb": mergeBomb(50), "chain": chain.String(), "merges": merges.String(),
		"hidden chain": hidden, "hidden merges": hiddenMerges,
		"long text":   "x: &x " + strings.Repeat("x", 20_000) + "\na: [" + strings.Repeat("*x, ", 10_000) + "]\n",
		"many keys":   "{" + strings.Repeat("a, ", 1) + strings.Repeat("[", 900) + strings.Repeat("]", 900) + ": b}",
		"many errors": "{" + strings.Repeat("\"\u00e9\": 1, ", 1) + "a: [" + strings.Repeat("{}, ", 20_000) + "]}",
	}
	for name, in := range inputs {
		started := time.Now()
		for target, fresh := range map[string]func() any{
			"any": func() any { return new(any) }, "MapSlice": func() any { return new(MapSlice) }, "bytes": func() any { return new(selfBytes) },
			"map of bytes": func() any { return new(map[string]selfBytes) }, "custom": func() any { return new(custom) },
			"struct":  func() any { return new(struct{ X any }) },
			"structs": func() any { return new(struct{ A []struct{ B int } }) },
			"ordered": func() any { return new(struct{ X MapSlice }) },
		} {
			// The default limits are tried with one target only, to save time.
			options := []DecodeOptions{{MaxExpansion: 5_000}, {MaxExpansion: 5_000, Strict: true}}
			if target == "bytes" {
				options = append(options, DecodeOptions{})
			}
			for _, o := range options {
				start := time.Now()
				_ = Decode([]byte(in), fresh(), o)
				if d := time.Since(start); d > 20*time.Second {
					t.Errorf("%s (%d bytes) into %s took %v", name, len(in), target, d)
				}
			}
		}
		t.Logf("%-14s %7d bytes %v", name, len(in), time.Since(started))
	}
	var text selfBytes
	wantError(t, Unmarshal([]byte(aliasBomb(50)), &text), "merge keys and aliases expand to too many values")
	var x struct{ X any }
	wantError(t, Unmarshal([]byte(hidden), &x), "$.x")
	wantError(t, Unmarshal([]byte(hidden), &x), "nested more than 1000 levels deep")
	wantError(t, Unmarshal([]byte(hiddenMerges), &x), "nested more than 1000 levels deep")
}

func TestLimits(t *testing.T) {
	var v any
	wantError(t, Decode([]byte("[[[1]]]"), &v, DecodeOptions{MaxDepth: 3}), "nested more than 3 levels deep")
	if err := Decode([]byte("[[[1]]]"), &v, DecodeOptions{MaxDepth: 4}); err != nil {
		t.Error(err)
	}
	var m map[string]any
	in := []byte("a: &a {x: 1, y: 2}\nb: {<<: *a}\n")
	wantError(t, Decode(in, &m, DecodeOptions{MaxExpansion: 1}), "expand to too many values")
	if err := Decode(in, &m, DecodeOptions{MaxExpansion: 2}); err != nil {
		t.Error(err)
	}
	var s struct{ A, B selfBytes }
	wantError(t, Decode([]byte("a: &a [1, 2]\nb: [*a]\n"), &s, DecodeOptions{MaxExpansion: 2}), "expand to too many values")
}

// small takes the nodes of v from the budget and reports whether it is enough.
func small(v any, budget *int) bool {
	*budget--
	switch v := v.(type) {
	case []any:
		for _, item := range v {
			if *budget < 0 || !small(item, budget) {
				return false
			}
		}
	case map[string]any:
		for _, item := range v {
			if *budget < 0 || !small(item, budget) {
				return false
			}
		}
	}
	return *budget >= 0
}

func FuzzDecode(f *testing.F) {
	for _, tc := range loadSuite(f) {
		f.Add(tc.YAML)
	}
	compatCases(func(_, doc string) { f.Add(doc) })
	f.Add(aliasBomb(6))
	f.Add(mergeBomb(6))
	f.Fuzz(func(t *testing.T, doc string) {
		start := time.Now()
		for _, o := range []DecodeOptions{{}, strict, {Strict: true, StrictSyntax: true}} {
			for _, name := range []string{"any", "doc", "filled", "MapSlice", "custombytes", "inline"} {
				_ = Decode([]byte(doc), compatTargets[name](), o)
			}
		}
		if d := time.Since(start); d > 20*time.Second {
			t.Errorf("%d bytes took %v", len(doc), d)
		}
		// What decodes must survive every output style.
		var v any
		if Decode([]byte(doc), &v, DecodeOptions{}) != nil {
			return
		}
		if budget := 2_000; !small(v, &budget) {
			return // Go values share what aliases refer to, output repeats it
		}
		checkRoundTrip(t, v)
		// The text given to UnmarshalYAML([]byte) means the same.
		var text selfBytes
		if Decode([]byte(doc), &text, DecodeOptions{}) != nil || text.text == "" || !utf8.ValidString(doc) {
			return // invalid UTF-8 is given as !!binary
		}
		var again any
		if err := Decode([]byte(text.text), &again, DecodeOptions{}); err != nil || !sameValue(v, again) {
			t.Errorf("%q was rendered as %q\n got %#v (%v)\nwant %#v", doc, text.text, again, err, v)
		}
	})
}
