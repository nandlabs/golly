package yaml

import (
	"bytes"
	"context"
	"errors"
	"math"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// sameValue is reflect.DeepEqual with NaN equal to itself.
func sameValue(a, b any) bool {
	switch x := a.(type) {
	case float64:
		y, ok := b.(float64)
		return ok && (x == y || math.IsNaN(x) && math.IsNaN(y))
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !sameValue(x[i], y[i]) {
				return false
			}
		}
		return true
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for k := range x {
			if other, ok := y[k]; !ok || !sameValue(x[k], other) {
				return false
			}
		}
		return true
	}
	return reflect.DeepEqual(a, b)
}

// readsBack adjusts a decoded value to what its encoding is read back as: an int
// from !!int as int64 or uint64, bytes as a list of numbers, a tagged time as
// text.
func readsBack(v any, canonical bool) any {
	switch v := v.(type) {
	case int:
		if v < 0 {
			return int64(v)
		}
		return uint64(v)
	case float64:
		// The canonical style writes 1e+21 as it always has, and a plain number
		// with an exponent and no point is text when no type asks for a number.
		if s := strconv.FormatFloat(v, 'g', -1, 64); canonical && strings.Contains(s, "e") && !strings.Contains(s, ".") {
			return s
		}
	case int64:
		if v >= 0 {
			return uint64(v)
		}
	case []byte:
		list := make([]any, len(v))
		for i, b := range v {
			list[i] = uint64(b)
		}
		return list
	case string:
		if !utf8.ValidString(v) {
			return []byte(v)
		}
	case time.Time:
		return v.Format(time.RFC3339Nano)
	case []any:
		out := make([]any, len(v))
		for i := range v {
			out[i] = readsBack(v[i], canonical)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(v))
		for k := range v {
			out[k] = readsBack(v[k], canonical)
		}
		return out
	}
	return v
}

var outputStyles = func() []EncodeOptions {
	styles := []EncodeOptions{{Canonical: true}}
	for _, indent := range []int{0, 3, 9} {
		for _, quote := range []QuoteStyle{QuoteDouble, QuoteSingle} {
			for _, seqs := range []bool{false, true} {
				styles = append(styles, EncodeOptions{Indent: indent, Quote: quote, IndentSequences: seqs, DocumentStart: seqs})
			}
		}
	}
	return styles
}()

func checkRoundTrip(t *testing.T, v any) {
	t.Helper()
	for _, o := range outputStyles {
		want := readsBack(v, o.Canonical)
		out, err := Encode(v, o)
		if err != nil {
			if o.Canonical && strings.Contains(err.Error(), "valid UTF-8") {
				continue
			}
			if strings.Contains(err.Error(), "levels deep") {
				return
			}
			t.Fatalf("%+v: %#v: %v", o, v, err)
		}
		var back any
		if err = Decode(out, &back, DecodeOptions{StrictSyntax: !bytes.Contains(out, []byte("!!binary"))}); err != nil || !sameValue(back, want) {
			t.Fatalf("%+v:\n got %#v (%v)\nwant %#v\n%s", o, back, err, want, out)
		}
		if !sameValue(v, want) {
			continue // a time, for example, is text now and gets quotes
		}
		again, err := Encode(back, o)
		if err != nil || !bytes.Equal(again, out) {
			t.Fatalf("%+v: encoding again gives other output (%v)\n%s---\n%s", o, err, out, again)
		}
	}
}

func TestRoundTrip(t *testing.T) {
	for _, s := range compatStrings {
		checkRoundTrip(t, map[string]any{"k": s, "l": []any{s, []any{s}, map[string]any{s: s}}, "m": map[string]any{"x": s}})
		checkRoundTrip(t, s)
		checkRoundTrip(t, []any{s, "x"})
		flow := struct {
			F []any          `yaml:"f,flow"`
			M map[string]any `yaml:"m,flow"`
		}{[]any{s, []any{s}}, map[string]any{s: s}}
		for _, o := range outputStyles {
			out, err := Encode(flow, o)
			if err != nil {
				t.Fatal(err)
			}
			back := flow
			back.F, back.M = nil, nil
			if err := Decode(out, &back, DecodeOptions{}); err != nil || !reflect.DeepEqual(back, flow) {
				t.Errorf("%+v: %q: got %+v, %v\n%s", o, s, back, err, out)
			}
		}
	}
	for _, tc := range loadSuite(t) {
		var all []any
		if DecodeAll([]byte(tc.YAML), &all, DecodeOptions{}) == nil {
			checkRoundTrip(t, all)
		}
	}
}

func FuzzEncode(f *testing.F) {
	for _, s := range compatStrings {
		f.Add(s, "x", 1.5, int64(1))
	}
	f.Fuzz(func(t *testing.T, a, b string, n float64, i int64) {
		checkRoundTrip(t, map[string]any{a: []any{b, n, map[string]any{b: a}}, "k": a, "i": i, "l": []any{[]any{a, b}, a + "\n" + b}})
		type flow struct {
			F []string          `yaml:"f,flow"`
			M map[string]string `yaml:"m,flow"`
			S string            `yaml:"s"`
		}
		v := flow{[]string{a, b}, map[string]string{a: b}, a}
		for _, o := range []EncodeOptions{{}, {Quote: QuoteSingle}} {
			out, err := Encode(v, o)
			if err != nil {
				t.Fatal(err)
			}
			var back flow
			if err := Decode(out, &back, DecodeOptions{Strict: true}); err != nil || !reflect.DeepEqual(v, back) {
				t.Fatalf("got %+v, %v\nwant %+v\n%s", back, err, v, out)
			}
		}
	})
}

func encodeString(t *testing.T, v any, o EncodeOptions) string {
	t.Helper()
	out, err := Encode(v, o)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestOutputOptions(t *testing.T) {
	v := map[string]any{
		"list": []any{"it's", "#1", map[string]any{"a": 1, "b": []any{2}}, []any{3, 4}},
		"map":  map[string]any{"text": "a\n\nb\n", "ctl": "\x01"},
	}
	for _, tc := range []struct {
		o    EncodeOptions
		want string
	}{
		{EncodeOptions{}, "list:\n- it's\n- \"#1\"\n- a: 1\n  b:\n  - 2\n- - 3\n  - 4\nmap:\n  ctl: \"\\x01\"\n  text: |\n    a\n    \n    b\n"},
		{EncodeOptions{Indent: 4, Quote: QuoteSingle}, "list:\n- it's\n- '#1'\n- a: 1\n  b:\n  - 2\n- - 3\n  - 4\nmap:\n    ctl: \"\\x01\"\n    text: |\n        a\n        \n        b\n"},
		{EncodeOptions{IndentSequences: true, DocumentStart: true}, "---\nlist:\n  - it's\n  - \"#1\"\n  - a: 1\n    b:\n      - 2\n  - - 3\n    - 4\nmap:\n  ctl: \"\\x01\"\n  text: |\n    a\n    \n    b\n"},
	} {
		if got := encodeString(t, v, tc.o); got != tc.want {
			t.Errorf("%+v:\n%s\nwant\n%s", tc.o, got, tc.want)
		}
	}
	if got := encodeString(t, "'it''s #1'", EncodeOptions{Quote: QuoteSingle}); got != "'''it''''s #1'''\n" {
		t.Errorf("got %s", got)
	}
	for _, tc := range []struct {
		o    EncodeOptions
		want string
	}{
		{EncodeOptions{Indent: 1}, "indentation must be from 2 to 9, got 1"},
		{EncodeOptions{Indent: 10}, "indentation must be from 2 to 9, got 10"},
		{EncodeOptions{Quote: 2}, "unknown quote style 2"},
		{EncodeOptions{Canonical: true, Indent: 2}, "cannot be combined"},
		{EncodeOptions{Canonical: true, DocumentStart: true}, "cannot be combined"},
	} {
		_, err := Encode(1, tc.o)
		wantError(t, err, tc.want)
	}
}

func TestDeepIndentation(t *testing.T) {
	var v any = "x\ny"
	for range 60 {
		v = map[string]any{"k": v}
	}
	checkRoundTrip(t, v)
}

func TestBinaryOutput(t *testing.T) {
	in := map[string]string{"\xff": "a\xfe\n"}
	out := encodeString(t, in, EncodeOptions{})
	if want := "!!binary /w==: !!binary Yf4K\n"; out != want {
		t.Errorf("got %q, want %q", out, want)
	}
	for _, o := range []DecodeOptions{{}, strict} {
		if back := decodeAs[map[string]string](t, out, o); !reflect.DeepEqual(back, in) {
			t.Errorf("got %q", back)
		}
	}
	_, err := Encode(in, EncodeOptions{Canonical: true})
	wantError(t, err, "requires valid UTF-8")
	_, err = Encode(map[string]string{"k": "\xff"}, EncodeOptions{Canonical: true})
	wantError(t, err, "requires valid UTF-8")
	_, err = Encode(MapSlice{{"\xff", 1}}, EncodeOptions{Canonical: true})
	wantError(t, err, "requires valid UTF-8")
}

func TestEncoder(t *testing.T) {
	var b strings.Builder
	e := NewEncoder(&b, EncodeOptions{})
	for _, v := range []any{map[string]int{"a": 1}, "x\ny\n\n", nil, []int{}} {
		if err := e.Encode(v); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.Encode(make(chan int)); err == nil {
		t.Error("no error")
	}
	want := "a: 1\n---\n|+\n  x\n  y\n\n---\nnull\n---\n[]\n"
	if b.String() != want {
		t.Errorf("got %q, want %q", b.String(), want)
	}
	var back []any
	if err := DecodeAll([]byte(b.String()), &back, DecodeOptions{}); err != nil || !reflect.DeepEqual(back, []any{map[string]any{"a": uint64(1)}, "x\ny\n\n", nil, []any{}}) {
		t.Errorf("got %#v, %v", back, err)
	}

	out, err := EncodeAll([]any{1, "a"}, EncodeOptions{DocumentStart: true})
	if err != nil || string(out) != "---\n1\n---\na\n" {
		t.Errorf("got %q, %v", out, err)
	}
	if out, err = EncodeAll([0]int{}, EncodeOptions{}); err != nil || len(out) != 0 {
		t.Errorf("got %q, %v", out, err)
	}
	_, err = EncodeAll(1, EncodeOptions{})
	wantError(t, err, "EncodeAll needs a slice, got int")
	_, err = EncodeAll([]any{1, make(chan int)}, EncodeOptions{})
	wantError(t, err, "cannot encode a value of type chan int")
	boom := errors.New("boom")
	if err := NewEncoder(failingWriter{boom}, EncodeOptions{}).Encode(1); err != boom {
		t.Errorf("got %v", err)
	}
}

type failingWriter struct{ err error }

func (w failingWriter) Write([]byte) (int, error) { return 0, w.err }

type marshalPointer struct{ V string }

func (m *marshalPointer) MarshalYAML() (any, error) { return "p:" + m.V, nil }

type marshalBytesContext struct{ text string }

func (m marshalBytesContext) MarshalYAML(context.Context) ([]byte, error) { return []byte(m.text), nil }

type textKey struct{ S string }

func (k textKey) MarshalText() ([]byte, error) {
	if k.S == "" {
		return nil, errSelf
	}
	return []byte(k.S), nil
}

func TestMarshalers(t *testing.T) {
	canonical := EncodeOptions{Canonical: true}
	v := struct {
		P *marshalPointer
		V marshalPointer
	}{&marshalPointer{"a"}, marshalPointer{"b"}}
	if got := encodeString(t, &v, EncodeOptions{}); got != "p: p:a\nv:\n  v: b\n" {
		t.Errorf("got %q", got)
	}
	if got := encodeString(t, &v, canonical); got != "p: \"p:a\"\nv: \"p:b\"\n" {
		t.Errorf("got %q", got)
	}
	b := []any{marshalBytesContext{"b: 007\na: 'x' # c\n"}, marshalBytesContext{""}}
	if got := encodeString(t, b, EncodeOptions{}); got != "- b: 007\n  a: 'x'\n- null\n" {
		t.Errorf("got %q", got)
	}
	if got := encodeString(t, b, canonical); got != "- a: x\n  b: 7\n- null\n" {
		t.Errorf("got %q", got)
	}
	flow := struct {
		F []any `yaml:"f,flow"`
	}{[]any{marshalBytesContext{"a:\n  - b, c\n  - |\n    d\n"}, marshalBytesContext{"&x [1, *x]"}}}
	_, err := Encode(flow, EncodeOptions{})
	wantError(t, err, "contains itself")
	flow.F = flow.F[:1]
	if got := encodeString(t, flow, EncodeOptions{}); got != "f: [{a: [\"b, c\", \"d\\n\"]}]\n" {
		t.Errorf("got %q", got)
	}
	for _, bad := range []any{marshalBytesContext{"a: ["}, marshalBytesContext{"\xff\xfea"}, textKey{}, map[textKey]int{{}: 1}} {
		for _, o := range []EncodeOptions{{}, canonical} {
			if out, err := Encode(bad, o); err == nil {
				t.Errorf("%+v: got %q, want an error", bad, out)
			}
		}
	}
}

func TestMapKeys(t *testing.T) {
	when := time.Date(2001, 12, 14, 0, 0, 0, 0, time.UTC)
	got := encodeString(t, map[any]any{nil: 1, 10: 2, 9: 3, "9": 4, "a": 5, true: 6, 1.5: 7, time.Second: 8, when: 9, textKey{"t"}: 10, "<<": 11}, EncodeOptions{})
	want := "1.5: 7\n10: 2\n1s: 8\n2001-12-14T00:00:00Z: 9\n\"9\": 4\n9: 3\n\"<<\": 11\na: 5\nnull: 1\nt: 10\ntrue: 6\n"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if got := encodeString(t, map[any]int{10: 2, 9: 3}, EncodeOptions{Canonical: true}); got != "9: 3\n10: 2\n" {
		t.Errorf("got %q", got)
	}
	for _, tc := range []struct {
		v    any
		want string
	}{
		{map[any]int{1: 1, int8(1): 2}, "are both written as 1"},
		{map[[1]int]int{{1}: 1}, "cannot encode a map key of type [1]int"},
		{MapSlice{{"a", 1}, {"a", 2}}, `duplicate MapSlice key "a"`},
		{MapSlice{{[]int{}, 1}}, "cannot encode a map key of type []int"},
		{MapItem{"a", make(chan int)}, "cannot encode a value of type chan int"},
		{map[string]any{"a": make(chan int)}, "cannot encode a value of type chan int"},
		{compatInline{Rest: map[string]any{"a": make(chan int)}}, "cannot encode a value of type chan int"},
	} {
		for _, o := range []EncodeOptions{{}, {Canonical: true}} {
			_, err := Encode(tc.v, o)
			wantError(t, err, tc.want)
		}
	}
	for _, v := range []any{map[any]int{nil: 1}, MapSlice{{nil, 1}}} {
		_, err := Encode(v, EncodeOptions{Canonical: true})
		wantError(t, err, "does not support nil")
	}
}

func TestInlinePointerMap(t *testing.T) {
	m := map[string]int{"b": 1, "a": 2}
	v := struct {
		A int
		M *map[string]int `yaml:",inline"`
		N *map[string]int `yaml:",inline"`
	}{A: 5, M: &m}
	for _, o := range []EncodeOptions{{}, {Canonical: true}} {
		if got := encodeString(t, v, o); got != "a: 5\nb: 1\n" {
			t.Errorf("got %q", got)
		}
	}
}

func TestCyclicValue(t *testing.T) {
	m := map[string]any{}
	m["m"] = m
	for _, o := range []EncodeOptions{{}, {Canonical: true}} {
		_, err := Encode(m, o)
		wantError(t, err, "value nested more than 1000 levels deep (does it contain itself?)")
	}
}

// ---- benchmarks ----

type benchItem struct {
	Name  string            `yaml:"name"`
	Port  int               `yaml:"port"`
	Tags  []string          `yaml:"tags"`
	Label map[string]string `yaml:"label"`
}

func benchDoc() []benchItem {
	items := make([]benchItem, 1000)
	for i := range items {
		items[i] = benchItem{"svc-" + strings.Repeat("x", i%5), i, []string{"a", "b: c", "007"}, map[string]string{"k": "v", "z": "multi\nline\n"}}
	}
	return items
}

func BenchmarkDecode(b *testing.B) {
	data, err := Marshal(benchDoc())
	if err != nil {
		b.Fatal(err)
	}
	run := func(name string, o DecodeOptions, target func() any) {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(data)))
			for b.Loop() {
				if err := Decode(data, target(), o); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
	run("struct", DecodeOptions{}, func() any { return new([]benchItem) })
	run("strict", strict, func() any { return new([]benchItem) })
	run("any", DecodeOptions{}, func() any { return new(any) })
}

func BenchmarkEncode(b *testing.B) {
	doc := benchDoc()
	for name, o := range map[string]EncodeOptions{"default": {}, "canonical": {Canonical: true}} {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := Encode(doc, o); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
