package yaml

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/netip"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The inputs and types behind testdata/compat-*.json. Those files record what
// golly v1.9.0 did, when it used github.com/goccy/go-yaml v1.19.2.

type compatInner struct {
	A string `yaml:"a"`
	B int    `yaml:"b"`
}

type CompatBase struct {
	ID   string `yaml:"id"`
	Kind string `yaml:"kind"`
}

type compatDoc struct {
	Name   string            `yaml:"name"`
	Count  int               `yaml:"count"`
	Ratio  float64           `yaml:"ratio"`
	On     bool              `yaml:"on"`
	Ptr    *string           `yaml:"ptr"`
	List   []string          `yaml:"list"`
	Nums   []int             `yaml:"nums"`
	Map    map[string]string `yaml:"map"`
	IntMap map[int]string    `yaml:"intmap"`
	Any    any               `yaml:"any"`
	In     compatInner       `yaml:"in"`
	InPtr  *compatInner      `yaml:"inptr"`
	Ins    []compatInner     `yaml:"ins"`
	InPtrs []*compatInner    `yaml:"inptrs"`
	Array  [2]int            `yaml:"array"`
	At     time.Time         `yaml:"at"`
	Dur    time.Duration     `yaml:"dur"`
	JSON   string            `json:"viaJson"`
	NoTag  string
	Skip   string      `yaml:"-"`
	hidden string      //nolint:unused // must be ignored
	Addr   netip.Addr  `yaml:"addr"`
	Order  MapSlice    `yaml:"order"`
	Item   MapItem     `yaml:"item"`
	Bytes  compatBytes `yaml:"bytes"`
	Func   compatFunc  `yaml:"func"`
}

type compatInline struct {
	CompatBase `yaml:",inline"`
	Kind       string         `yaml:"kind"`
	Rest       map[string]any `yaml:",inline"`
}

type compatInlinePtr struct {
	*CompatBase `yaml:",inline"`
	Name        string `yaml:"name"`
}

type compatEmbedded struct {
	CompatBase
	Name string
}

// compatBytes records the text UnmarshalYAML([]byte) receives.
type compatBytes struct{ Text string }

func (c *compatBytes) UnmarshalYAML(b []byte) error {
	c.Text = string(b)
	if strings.Contains(c.Text, "fail") {
		return errors.New("compatBytes failed")
	}
	return nil
}

// compatFunc decodes through UnmarshalYAML(func(any) error).
type compatFunc struct {
	S string
	L []string
}

func (c *compatFunc) UnmarshalYAML(unmarshal func(any) error) error {
	if err := unmarshal(&c.S); err == nil {
		return nil
	}
	return unmarshal(&c.L)
}

// compatTargets are the decode targets, by name. Each call gives a new pointer.
var compatTargets = map[string]func() any{
	"any":                func() any { return new(any) },
	"string":             func() any { return new(string) },
	"int":                func() any { return new(int) },
	"int8":               func() any { return new(int8) },
	"uint8":              func() any { return new(uint8) },
	"uint64":             func() any { return new(uint64) },
	"float64":            func() any { return new(float64) },
	"float32":            func() any { return new(float32) },
	"bool":               func() any { return new(bool) },
	"time":               func() any { return new(time.Time) },
	"duration":           func() any { return new(time.Duration) },
	"text":               func() any { return new(netip.Addr) },
	"bytes":              func() any { return new([]byte) },
	"strings":            func() any { return new([]string) },
	"anys":               func() any { return new([]any) },
	"array":              func() any { return new([2]string) },
	"ints":               func() any { return new([]int) },
	"map[string]any":     func() any { return new(map[string]any) },
	"map[string]string":  func() any { return new(map[string]string) },
	"map[any]any":        func() any { return new(map[any]any) },
	"map[int]string":     func() any { return new(map[int]string) },
	"map[bool]string":    func() any { return new(map[bool]string) },
	"map[float64]string": func() any { return new(map[float64]string) },
	"map[text]string":    func() any { return new(map[netip.Addr]string) },
	"MapSlice":           func() any { return new(MapSlice) },
	"MapItem":            func() any { return new(MapItem) },
	"doc":                func() any { return new(compatDoc) },
	"inline":             func() any { return new(compatInline) },
	"inlineptr":          func() any { return new(compatInlinePtr) },
	"embedded":           func() any { return new(compatEmbedded) },
	"custombytes":        func() any { return new(compatBytes) },
	"customfunc":         func() any { return new(compatFunc) },
	"filled": func() any { // a struct that already holds values
		s := "ptr"
		return &compatDoc{Name: "n", Count: 1, On: true, Ptr: &s, List: []string{"l"}, Map: map[string]string{"k": "v"}, Any: 1,
			In: compatInner{"ia", 1}, InPtr: &compatInner{"pa", 2}, Ins: []compatInner{{"sa", 3}}, Array: [2]int{1, 2},
			Dur: time.Second, At: time.Unix(0, 0).UTC(), Order: MapSlice{{Key: "o", Value: 1}}, Bytes: compatBytes{"b"}}
	},
}

// compatScalars are decoded into every scalar target, and into structs as
// fields of any.
var compatScalars = []string{
	"~", "null", "Null", "NULL", "nULL", "''", `""`, "true", "True", "TRUE", "tRUE", "false", "False", "FALSE",
	"yes", "Yes", "YES", "no", "on", "On", "off", "OFF", "y", "n", "Y", "N", "'yes'", "'true'", "'null'", "'~'",
	"0", "-0", "+0", "1", "-1", "+1", "12", "-12", "007", "017", "08", "-017", "+017", "00", "0o17", "0O17", "-0o17", "0x1F", "0X1F", "-0x1f", "+0x1f",
	"0b11", "0B11", "-0b11", "1_000", "_1", "1_", "-1_0", "1__0", "0x_1F", "0x", "0b", "0o", "0b2", "0o8", "0xg", "127", "128", "-128", "-129", "255", "256",
	"9223372036854775807", "9223372036854775808", "-9223372036854775808", "-9223372036854775809", "18446744073709551615", "18446744073709551616",
	"0xFFFFFFFFFFFFFFFF", "0x10000000000000000",
	"1.0", "1.5", "-1.5", "+1.5", ".5", "-.5", "+.5", "5.", "-5.", "1.50", "1.2.3", "1_0.5", "01.5", "00.5", "1.0e3", "1.5e3", "1.5E3", "1.5e+3", "1.5e-3", "1e3", "1E3", "1e+3", "1e-3", "-1e3", "1.e3", ".e3", "1e400", "1.0e400", "1.7e39", "1.0e-400",
	".", "-", "+", "..", "-.", "+.", "--1", "+-1", "-+1", "1-", "1+1", "0.1", "0.30000000000000004", "123456789.0", "1234567890123456789.0", "1.0e21", "100000000000000000000.0",
	".inf", ".Inf", ".INF", ".iNF", "+.inf", "+.Inf", "-.inf", "-.Inf", "-.INF", "inf", "-inf", ".nan", ".NaN", ".NAN", ".Nan", "nan", "NaN", "Infinity",
	"'1'", `"1"`, "'007'", "'0x1F'", "'1.5'", "'1.0'", "'1e3'", "' 1'", "'1 '", "'-1'", "'abc'", "'1_000'", "'.inf'", "'300'",
	"2001-12-14", "2001-12-14T21:59:43Z", "2001-12-14t21:59:43.10-05:00", "2001-12-14 21:59:43", "2001-12-14 21:59:43.10 -5", "2001-12-14 21:59:43 Z", "2001-1-2", "'2001-12-14'", "'2001-12-14T21:59:43Z'", "2001-13-14", "12:30:45", "12:30", "15:4",
	"1m30s", "1h", "5s", "'5s'", "1.5h", "-1s", "1m 30s", "90", "10.0.0.1", "'10.0.0.1'", "::1", "'::1'",
	"abc", "a b", "a:b", "http://x.y/z", "é", "😀", "a#b", "a # b", `"a\nb"`, `"a\tb"`, `"\u00e9"`, "'it''s'", "<<", "=", "-a", "?a", ":a", "a:", "~a", "a~",
	"!!str 007", "!!str 1.0", "!!str true", "!!str null", "!!str ~", "!!str", "!!str abc", "!!str '007'", "!!str 0x1F", "!!str 1e3",
	"!!int 12", "!!int '12'", "!!int 1.5", "!!int 1.0", "!!int abc", "!!int", "!!int 0x1F", "!!int -5", "!!int 007", "!!int 18446744073709551615", "!!int 1e3", "!!int true",
	"!!float 1", "!!float 1.5", "!!float '1.5'", "!!float abc", "!!float", "!!float .inf", "!!float 1e3", "!!float 0x1F", "!!bool true", "!!bool 'true'", "!!bool yes", "!!bool abc", "!!bool 1", "!!bool",
	"!!null null", "!!null ''", "!!null abc", "!!null", "!!binary aGVsbG8=", "!!binary 'aGVsbG8='", "!!binary '!!'", "!!binary", "!!binary /w==", "!!timestamp 2001-12-14", "!!timestamp abc", "!!timestamp 2001-12-14T21:59:43Z", "!!timestamp '2001-12-14'",
	"! 12", "! abc", "! '12'", "!foo 12", "!foo abc", "!foo 'abc'", "!foo", "!<tag:yaml.org,2002:str> 12", "!<tag:yaml.org,2002:int> '12'", "!!unknown x",
	"|\n  a\n  b", "|-\n  a", ">\n  a\n  b\n\n  c", "|\n  12", ">-\n  1.5", "a\n  b", "'a\n  b'", "\"a\\\n  b\"",
	"[]", "{}", "[a]", "{a: b}", "[1, 2]", "['1', x]", "!!seq [a]", "!!map {a: b}", "!!str [a]", "!!int {a: b}", "!foo [a]", "&x 12", "&x [a]", "&x null", "&x !!str 12",
}

var compatScalarTargets = []string{"any", "string", "int", "int8", "uint8", "uint64", "float64", "float32", "bool", "time", "duration", "text", "bytes", "strings", "map[string]any", "custombytes", "customfunc", "array", "MapSlice", "doc"}

// compatDocs are whole documents, with the targets they are decoded into.
var compatDocs = []struct {
	targets string
	docs    []string
}{
	{"any map[string]any map[string]string map[any]any map[int]string map[bool]string map[float64]string MapSlice MapItem", []string{
		"a: 1\nb: x\n", "1: a\n2: b\n", "007: a\n", "1.0: a\n", "1.5: a\n", "true: a\nfalse: b\n", "null: a\n", "~: a\n", ": a\n", "0x10: a\n1_0: b\n",
		"'1': a\n", "1: a\n0x1: b\n", "1: a\n'1': b\n", "a: 1\na: 2\n", "yes: a\n", ".inf: a\n", "1e3: a\n", "2001-12-14: a\n", "-1: a\n",
		"a: ~\n", "a:\n", "a: [1, {b: 2}]\n", "a: {b: {c: d}}\n", "z: 1\ny: 2\nx: {c: 1, b: 2, a: 3}\n", "? a\n: b\n", "? [a, b]\n: c\n", "? {a: b}\n: c\n", "? 1\n: c\n", "? |\n  x\n: c\n",
		"&k a: 1\nb: *k\n", "!!str 1: a\n", "!!int '1': a\n", "{a: 1, b: 2}", "{a:1}", "{a:1, b:2}", "{a, b}", "{a: , b: }", "{'a':1}", "{a: {b:1}}", "{a:b:c}", "{http://x/y: 1}", "{a: http://x:80/}", "{a: 1,}", "[a: 1]", "[a: 1, b: 2]", "[a:1]",
		"!!set {a, b}", "!!set\n? a\n? b\n", "!!omap\n- a: 1\n- b: 2\n", "{}", "[]", "null", "", "# c\n", "---\n", "---\na: 1\n", "a: 1\n...\n", "a: 1\n---\nb: 2\n", "---\n---\na: 1\n", "--- {a: 1}\n", "--- a\n", "%YAML 1.2\n---\na: 1\n", "\ufeffa: 1\n",
		"a: 1\r\nb: 2\r\n", "a: |\r\n  x\r\n  y\r\n", "\n\n a: 1\n b: 2\n", "a: 1 # c\n# d\nb: 2\n", "a: 'x' # c\n", "\"a b\": 1\n'c d': 2\n", "a b: 1\n",
	}},
	{"any map[string]any MapSlice", []string{
		"a: &x {k: 1}\nb: *x\n", "a: &x 1\nb: [*x, *x]\n", "a: &x [1, *x]\n", "a: &x 1\nb: &x 2\nc: *x\n", "a: *x\n",
		"a: &x {k: 1}\nb: {<<: *x}\n", "a: &x {k: 1}\nb: {<<: *x, k: 2}\n", "a: &x {k: 1}\nb: {k: 2, <<: *x}\n", "a: &x {k: 1}\nb: &y {k: 2, l: 3}\nc: {<<: [*x, *y]}\n",
		"a: &x {k: 1}\nb:\n  m: 0\n  <<: *x\n  n: 5\n", "b: {<<: {k: 1}}\n", "b: {<<: [{k: 1}, {l: 2}]}\n", "b: {'<<': {k: 1}}\n", "b: {<<: 1}\n", "b: {<<: }\n", "b: {<<: [1]}\n", "b: {<<: []}\n", "a: &x {k: 1}\nb: &y {<<: *x, l: 1}\nc: {<<: *y, m: 1}\n",
		"a: &x {k: {m: 1}}\nb: {<<: *x, k: {n: 2}}\n", "a: &x\n  k: 1\nb:\n  <<: *x\n  <<: *x\n",
		"a:\n- 1\n- 2\nb:\n  - 3\n", "- - 1\n  - 2\n- - 3\n", "- a: 1\n  b: 2\n- c: 3\n", "- a:\n  - 1\n", "-\n  a: 1\n", "a: [\n  1,\n  2\n]\n", "a: {\n  b: 1\n}\n", "a: [1,\n2]\n", "a: \"x\n  y\"\n", "a: \"x\ny\"\n", "a: 'x\n\n  y'\n", "a: x\n  y\n\n  z\nb: 1\n",
		"a: |\n  x\n   y\n  z\n\nb: 1\n", "a: |+\n  x\n\nb: 1\n", "a: |-\n  x\n\nb: 1\n", "a: >\n  x\n  y\n\n  z\n   w\n  v\nb: 1\n", "a: |2\n    x\n  y\n", "a: |\n\n  x\n", "a: |\n  x", "a: |\n  x\n  ", "a: >\n  x", "a: |\n\nb: 1\n", "a: |+\n\n\nb: 1\n", "a: >-\n  x\n\n\n  y\n\n", "a: |\n  # x\n  y\n", "a: |\n  a: b\n  - c\n", "a: |\n x\n# c\nb: 1\n",
		"a: |  # c\n  x\n", "- |\n  x\n- >\n  y\n", "- |\n a\n-  |\n  b\n", "a:\n  - |\n    x\n  - y\n",
		"a: x#y\n", "a: 'b'#c\n", "a: [b]#c\n", "a: \"\"\n", "a: 'b' c\n", "a: [-]\n", "a: [- , b]\n", "a: [a b, c d]\n", "a: [a, , b]\n", "a: [,]\n", "a: [a,]\n", "a: b: c\n", "a:b\n", "a:b: c\n", "a::b: c\n", "a: b:c\n", "a: b:\n", "a\nb\n", "a: 1\n b: 2\n", "a:\n\tb: 1\n", "a:\tb\n", "a: b\t\n", "a: \tb\n", "a:  b  \n", "a: @x\n", "a: `x\n", "a: %x\n", "a: !x\n", "a: &x\n", "a: \"\\d\"\n", "a: \"\\x41\\u0042\\U00000043\\e\\0\\_\\N\\L\\P\\/\"\n", "a: \"\\ud83d\\ude00\"\n", "a: \"b\\\n  c\"\n", "a: \"b\\n\\\n  c\"\n", "a: \"b  \n  c\"\n", "a: 'b\\nc'\n",
	}},
	{"doc filled", []string{
		"name: a\ncount: 3\nratio: 1.5\non: true\nptr: p\n", "name: 007\n", "name: 1.0\n", "name: ~\ncount: ~\nratio: ~\non: ~\nptr: ~\nlist: ~\nnums: ~\nmap: ~\nany: ~\nin: ~\ninptr: ~\nins: ~\narray: ~\nat: ~\ndur: ~\naddr: ~\norder: ~\nitem: ~\nbytes: ~\nfunc: ~\n",
		"unknown: 1\n", "Name: a\n", "NAME: a\n", "viaJson: j\n", "viajson: j\n", "notag: n\nNoTag: m\n", "skip: s\nSkip: s\n", "hidden: h\n", "-: x\n",
		"list: [a, 1, 1.0, true, ~]\n", "list: a\n", "list: {a: b}\n", "list: []\n", "list: ''\n", "nums: [1, 2.0, '3', 1e3]\n", "nums: [1, 2.5]\n", "nums: [a]\n", "nums: [~, 1]\n",
		"map: {a: 1, 2: b, c: ~}\n", "map: {1.0: x}\n", "map: []\n", "map: {}\n", "map: x\n", "map: {a: [b]}\n", "intmap: {1: a, '2': b, 0x3: c}\n", "intmap: {a: b}\n", "intmap: {1.5: b}\n",
		"in: {a: x, b: 2}\n", "in: {a: x}\n", "in: {}\n", "in: []\n", "in: x\n", "inptr: {a: x}\n", "inptr: {}\n", "ins: [{a: x}, {b: 1}]\n", "ins: [~]\n", "inptrs: [{a: x}, ~]\n", "ins: {a: x}\n", "inptr: {b: x}\n",
		"array: [5, 6]\n", "array: [5]\n", "array: [5, 6, 7]\n", "array: []\n", "at: 2001-12-14\ndur: 5s\naddr: 10.0.0.1\n", "dur: 5\n", "dur: x\n", "at: x\n", "addr: x\n", "addr: [1]\n", "addr: ''\n",
		"order: {z: 1, a: {y: 1, x: 2}}\n", "order: []\n", "item: {a: 1}\n", "item: {a: 1, b: 2}\n", "bytes: x\n", "bytes: {b: 1, a: [1, 2]}\n", "bytes:\n  b: 1\n  a:\n    - 1\n    - x: 2\n", "bytes: fail\n", "bytes: 'q'\n", "bytes: |\n  a\n  b\n", "bytes: !foo 1\n", "bytes: [a, b]\n", "bytes:\n  - a\n  - b\n", "bytes: \"a\\tb\"\n", "bytes: 007\n",
		"func: x\n", "func: [a, b]\n", "func: {a: b}\n", "func: 007\n",
		"any: 1\nmap: &m {a: b}\nin: &i {a: x}\ninptr: *i\nins: [*i, *i]\n", "in: &i {a: x, b: 1}\ninptr: {<<: *i, b: 2}\n", "in: &i {a: x, b: 1}\ninptr: {<<: *i}\n", "in: &i {a: x}\nname: {<<: *i}\n", "name: &n 007\nptr: *n\nlist: [*n]\nany: *n\n", "name: &n x\ncount: *n\n", "any: &x {a: 1, zz: 2}\nin: {<<: *x}\n", "bytes: &b {a: 1}\nany: *b\n", "any: &b {a: 1}\nbytes: *b\n", "any: &b 1\nbytes: [*b]\n",
		"name: [a]\n", "name: {a: b}\n", "count: [1]\n", "count: x\n", "on: x\n", "on: 1\n", "ratio: x\n", "ptr: [a]\n", "ptr: 1\n", "any: {b: [1, {c: ~}]}\n", "count: 99999999999999999999\n", "- a\n", "x\n", "? name\n: a\n", "'name': a\n", "name: a\nname: b\n", "&a name: a\n", "!!str name: a\n",
	}},
	{"inline inlineptr embedded", []string{
		"id: 1\nkind: k\nname: n\n", "id: 1\n", "name: n\n", "kind: k\n", "x: 1\ny: {z: 2}\n", "{}", "compatbase: {id: 1}\nname: n\n", "id: ~\n", "name: ~\n",
	}},
	{"strings anys ints array bytes", []string{
		"- a\n- b\n", "- 1\n- 2\n", "[1, 2, 3]", "[~, a]", "[[a]]", "a: b\n", "- a: b\n", "[]", "-\n-\n", "- 1.5\n", "- 300\n", "- 'x'\n- \"y\"\n- z\n", "- &a x\n- *a\n",
	}},
}

// compatCases calls f for every case.
func compatCases(f func(target, doc string)) {
	for _, s := range compatScalars {
		for _, t := range compatScalarTargets {
			if t == "doc" {
				f("doc", "any: "+s+"\n")
				continue
			}
			f(t, s)
		}
	}
	for _, g := range compatDocs {
		for _, d := range g.docs {
			for _, t := range strings.Fields(g.targets) {
				f(t, d)
			}
		}
	}
}

// compatDump describes a value with its types, leaving out zero struct fields.
func compatDump(v any) string {
	var b strings.Builder
	dumpValue(&b, reflect.ValueOf(v).Elem())
	return b.String()
}

func dumpValue(b *strings.Builder, v reflect.Value) {
	if !v.IsValid() {
		b.WriteString("nil")
		return
	}
	if t, ok := v.Interface().(time.Time); ok {
		fmt.Fprintf(b, "time(%s)", t.Format(time.RFC3339Nano))
		return
	}
	if s, ok := v.Interface().(fmt.Stringer); ok && v.Kind() != reflect.Pointer {
		fmt.Fprintf(b, "%s(%s)", v.Type().Name(), s)
		return
	}
	switch v.Kind() {
	case reflect.Interface:
		if v.IsNil() {
			b.WriteString("nil")
			return
		}
		e := v.Elem()
		switch e.Kind() {
		case reflect.String, reflect.Bool, reflect.Map, reflect.Slice:
		default:
			b.WriteString(e.Type().Name() + " ")
		}
		dumpValue(b, e)
	case reflect.Pointer:
		if v.IsNil() {
			b.WriteString("nil")
			return
		}
		b.WriteByte('&')
		dumpValue(b, v.Elem())
	case reflect.String:
		b.WriteString(strconv.Quote(v.String()))
	case reflect.Float32, reflect.Float64:
		f := v.Float()
		if f == 0 && math.Signbit(f) {
			b.WriteString("-0")
			return
		}
		b.WriteString(strconv.FormatFloat(f, 'g', -1, 64))
	case reflect.Slice, reflect.Array:
		if v.Kind() == reflect.Slice && v.IsNil() {
			b.WriteString("nil")
			return
		}
		if b2, ok := v.Interface().([]byte); ok {
			fmt.Fprintf(b, "bytes(%q)", b2)
			return
		}
		if v.Type().Name() != "" {
			b.WriteString(v.Type().Name())
		}
		b.WriteByte('[')
		for i := range v.Len() {
			if i > 0 {
				b.WriteString(", ")
			}
			dumpValue(b, v.Index(i))
		}
		b.WriteByte(']')
	case reflect.Map:
		if v.IsNil() {
			b.WriteString("nil")
			return
		}
		var entries []string
		for it := v.MapRange(); it.Next(); {
			var e strings.Builder
			dumpValue(&e, it.Key())
			e.WriteString(": ")
			dumpValue(&e, it.Value())
			entries = append(entries, e.String())
		}
		sort.Strings(entries)
		if v.Type() != reflect.TypeFor[map[string]any]() {
			b.WriteString(v.Type().String())
		}
		b.WriteString("{" + strings.Join(entries, ", ") + "}")
	case reflect.Struct:
		b.WriteString("(")
		sep := ""
		for i := range v.NumField() {
			f := v.Type().Field(i)
			if !f.IsExported() || v.Field(i).IsZero() {
				continue
			}
			b.WriteString(sep + f.Name + ": ")
			sep = ", "
			dumpValue(b, v.Field(i))
		}
		b.WriteString(")")
	default:
		fmt.Fprint(b, v.Interface())
	}
}

// ---- encoding ----

type compatEnc struct {
	Name    string         `yaml:"name"`
	Opt     string         `yaml:"opt,omitempty"`
	Zero    int            `yaml:"zero,omitzero"`
	List    []string       `yaml:"list"`
	OptList []string       `yaml:"optlist,omitempty"`
	Map     map[string]int `yaml:"map"`
	OptMap  map[string]int `yaml:"optmap,omitempty"`
	In      compatInner    `yaml:"in"`
	OptIn   compatInner    `yaml:"optin,omitempty"`
	Ptr     *compatInner   `yaml:"ptr"`
	OptPtr  *compatInner   `yaml:"optptr,omitempty"`
	OptArr  [1]int         `yaml:"optarr,omitempty"`
	Flow    []int          `yaml:"flow,flow"`
	FlowMap map[string]any `yaml:"flowmap,flow"`
	FlowIn  compatInner    `yaml:"flowin,flow"`
	At      time.Time      `yaml:"at"`
	OptAt   time.Time      `yaml:"optat,omitempty"`
	Dur     time.Duration  `yaml:"dur"`
	Skip    string         `yaml:"-"`
	JSON    string         `json:"viaJson,omitempty"`
	NoTag   bool
	hidden  int               //nolint:unused // must be ignored
	Nested  []compatInner     `yaml:"nested,omitempty"`
	Any     any               `yaml:"any,omitempty"`
	Labels  map[string]string `yaml:"labels,omitempty"`
}

type compatMarshalBytes struct{ Text string }

func (c compatMarshalBytes) MarshalYAML() ([]byte, error) {
	if c.Text == "" {
		return nil, errors.New("no text")
	}
	return []byte(c.Text), nil
}

type compatMarshalAny struct{ V any }

func (c compatMarshalAny) MarshalYAML() (any, error) { return c.V, nil }

type compatMarshalCtx struct{ V any }

func (c compatMarshalCtx) MarshalYAML(context.Context) (any, error) { return c.V, nil }

type compatMarshalPtr struct{ V string }

func (c *compatMarshalPtr) MarshalYAML() (any, error) { return "ptr:" + c.V, nil }

type compatText struct{ V string }

func (c compatText) MarshalText() ([]byte, error) { return []byte(c.V), nil }

type compatString string

type compatIsZero struct{ V int }

func (c compatIsZero) IsZero() bool { return c.V == 7 }

var compatStrings = []string{
	"", " ", "a", "abc", "a b", " a", "a ", "a  b", "null", "Null", "NULL", "nULL", "~", "~x", "true", "True", "TRUE", "tRUE", "false", "yes", "Yes", "YES", "no", "on", "On", "off", "y", "Y", "n", "N", "yEs",
	"0", "1", "-1", "+1", "007", "0x1F", "0o7", "0b1", "1_000", "_1", "1.0", "1.5", ".5", "5.", "-.5", "1e3", "1.5e3", "1.2.3", "-", "--", "-a", "- a", "-1a", "+", "+a", ".", "..", "...", "---", "--- a", "----", ".a", ".inf", "-.inf", "+.inf", ".nan", ".NaN", ".Inf", "inf", "nan",
	"18446744073709551615", "18446744073709551616", "-9223372036854775809", "0x", "08", "0b2",
	"2001-12-14", "2001-12-14T21:59:43Z", "2001-12-14t21:59:43Z", "2001-12-14 21:59:43", "2001-1-2", "12:30:45", "12:30", "15:4", "1:2", "2001-12", "5s", "10.0.0.1", "::1",
	"a:b", "a: b", "a:", ":a", ": a", ":", "a :b", "a : b", "a#b", "a #b", "#a", "a# b", "a -b", "a - b", "a- b", "?", "? a", "?a", "a?", "a ? b",
	"*a", "&a", "!a", "!!str a", "|", "|a", ">", ">a", "%a", "@a", "`a", "'a'", "\"a\"", "'", "\"", "it's", "say \"x\"", "a'", "a\"", "[a", "[a]", "]a", "a]", "a[", "{a", "{a}", "}a", "a}", "a{b}", ",a", "a,b", "a, b", "a,", ",", "a;b", "a=b", "=", "<<", "<a>", "a/b", "/a", "\\", "a\\b", "C:\\x", "$a", "$(a)", "${a}", "a*b", "a&b", "a!", "a|b", "a%b", "50%", "a@b.c", "(a)", "^a", "a^b", "http://x.y/z?a=b&c#d", "http://x.y/z",
	"é", "日本", "😀", "a\u00a0b", "\u00a0", "a\u2028b", "a\ufeffb", "\ufeffa", "a\u0085b", "a\u200bb",
	"\t", "a\tb", "\ta", "a\t", "a\t#b", "a:\tb", "\x00", "a\x01b", "\x1b[0m", "\x7f", "a\bb",
	"a\nb", "a\nb\n", "a\n", "a\n\n", "\n", "\n\n", "\na", "\n\na", " a\nb", "a\n b", "a \nb", "a\nb ", "a\n\nb", "a\nb\n\n", "\n a", "\n  a\nb", "a\n  b\n", "\ta\nb", "a\n\tb", "# a\nb", "a\n# b", "- a\n- b", "a: b\nc: d", "---\na", "a\n---\nb", "a\n...\nb", "a\r\nb", "a\rb", "\r", "a\r\n", "a\n\r\nb", "a\x01\nb", "'a'\nb", "\"a\"\nb", "é\nb", "a\\\nb", "null\n", "1\n", "a: |\n  b\n", "a\n ", " \na", "\n ", "a\n\n \nb",
	"tail:\n", "x: ", "a`b", "key: [1, 2]", "a~", "0.0.0", "1,000", "1 000", "a\vb", "a\fb", "a\u2029b", "a\u0001",
}

// compatValues are encoded with default options. The strings above are added to
// them as a value, a mapping key and a flow element.
var compatValues = []struct {
	name  string
	value any
}{
	{"nil", nil}, {"true", true}, {"int", 12}, {"negative", -5}, {"uint64", uint64(18446744073709551615)}, {"rune", 'a'}, {"byte", byte(7)},
	{"float 1", 1.0}, {"float 1.5", 1.5}, {"float 0.1", 0.1}, {"float32 0.1", float32(0.1)}, {"float 1e21", 1e21}, {"float 1e20", 1e20}, {"float 1e-7", 1e-7}, {"float 123456789", 123456789.0}, {"float 1234567.5", 1234567.5}, {"float -0", math.Copysign(0, -1)}, {"float max", math.MaxFloat64}, {"float min", math.SmallestNonzeroFloat64}, {"float32 max", float32(math.MaxFloat32)},
	{"inf", math.Inf(1)}, {"-inf", math.Inf(-1)}, {"nan", math.NaN()},
	{"time", time.Date(2001, 12, 14, 21, 59, 43, 100, time.UTC)}, {"time zone", time.Date(2001, 12, 14, 21, 59, 43, 0, time.FixedZone("", 3600))}, {"time zero", time.Time{}}, {"duration", 90 * time.Second}, {"duration 0", time.Duration(0)},
	{"addr", netip.MustParseAddr("10.0.0.1")}, {"addr6", netip.MustParseAddr("::1")}, {"named string", compatString("007")}, {"text 007", compatText{"007"}}, {"text lines", compatText{"a\nb\n"}}, {"text empty", compatText{""}}, {"text abc", compatText{"abc"}},
	{"bytes", []byte("hi")}, {"bytes empty", []byte{}}, {"nil slice", []string(nil)}, {"nil map", map[string]int(nil)}, {"nil pointer", (*compatInner)(nil)}, {"empty slice", []int{}}, {"empty map", map[string]int{}}, {"empty struct", struct{}{}}, {"array", [2]int{1, 2}}, {"array empty", [0]int{}},
	{"ints", []int{1, 2}}, {"nested slices", [][]int{{1, 2}, {3}, {}, nil}}, {"slice of maps", []map[string]int{{"a": 1, "b": 2}, {}, nil}}, {"deep", map[string]any{"a": []any{map[string]any{"b": []any{1, []any{2}}, "c": "d"}}, "e": map[string]any{"f": map[string]any{"g": 1}}}},
	{"map order", map[string]int{"b": 1, "a": 2, "C": 3, "10": 4, "9": 5}}, {"int map", map[int]string{10: "a", 9: "b", -1: "c"}}, {"bool map", map[bool]int{true: 1, false: 0}}, {"float map", map[float64]int{1: 1, 1.5: 2}}, {"any map", map[any]any{"b": 1, 2: "c", true: "d", 1.5: "e"}}, {"text map", map[netip.Addr]int{netip.MustParseAddr("10.0.0.1"): 1}}, {"uint8 map", map[uint8]string{1: "x"}}, {"nil key map", map[any]int{nil: 1}},
	{"struct", compatInner{"x", 1}}, {"pointer", &compatInner{"x", 1}}, {"structs", []compatInner{{"x", 1}, {"y", 2}}}, {"pointers", []*compatInner{{"x", 1}, nil}},
	{"enc zero", compatEnc{}}, {"enc full", compatEnc{Name: "n", Opt: "o", Zero: 1, List: []string{"a", "b"}, OptList: []string{"c"}, Map: map[string]int{"x": 1}, OptMap: map[string]int{"y": 2}, In: compatInner{"i", 1}, OptIn: compatInner{"j", 2}, Ptr: &compatInner{"k", 3}, OptPtr: &compatInner{"l", 4}, OptArr: [1]int{5}, Flow: []int{1, 2}, FlowMap: map[string]any{"b": 1, "a": []any{"x", map[string]any{"c": "d"}}}, FlowIn: compatInner{"m", 6}, At: time.Date(2001, 12, 14, 0, 0, 0, 0, time.UTC), OptAt: time.Date(2001, 12, 14, 0, 0, 0, 0, time.UTC), Dur: time.Minute, Skip: "s", JSON: "j", NoTag: true, Nested: []compatInner{{"p", 1}}, Any: map[string]any{"q": 1}, Labels: map[string]string{"a.b/c": "d"}}},
	{"inline", compatInline{CompatBase: CompatBase{"1", "base"}, Kind: "k", Rest: map[string]any{"z": 1, "a": 2}}}, {"inline nil map", compatInline{Kind: "k"}}, {"inline ptr", compatInlinePtr{&CompatBase{"1", "k"}, "n"}}, {"inline nil ptr", compatInlinePtr{Name: "n"}}, {"embedded", compatEmbedded{CompatBase{"1", "k"}, "n"}},
	{"mapslice", MapSlice{{Key: "b", Value: 1}, {Key: "a", Value: MapSlice{{Key: "z", Value: 1}, {Key: "y", Value: 2}}}, {Key: 1, Value: "x"}, {Key: "1", Value: "y"}}}, {"mapslice empty", MapSlice{}}, {"mapslice nil", MapSlice(nil)}, {"mapitem", MapItem{Key: "a", Value: 1}}, {"mapslice nested", map[string]any{"k": MapSlice{{Key: "b", Value: []int{1}}}}}, {"mapslices", []MapSlice{{{Key: "b", Value: 1}, {Key: "a", Value: 2}}}}, {"mapitems", []MapItem{{Key: "a", Value: 1}}},
	{"marshal any string", compatMarshalAny{"007"}}, {"marshal any map", compatMarshalAny{map[string]int{"b": 1, "a": 2}}}, {"marshal any nil", compatMarshalAny{nil}}, {"marshal any nested", map[string]any{"k": compatMarshalAny{[]int{1}}}}, {"marshal ctx", compatMarshalCtx{[]int{1}}}, {"marshal ptr value", compatMarshalPtr{"v"}}, {"marshal ptr pointer", &compatMarshalPtr{"v"}}, {"marshal ptr in map", map[string]any{"k": &compatMarshalPtr{"v"}, "l": compatMarshalPtr{"w"}}},
	{"marshal bytes scalar", map[string]any{"k": compatMarshalBytes{"007"}}}, {"marshal bytes map", map[string]any{"k": compatMarshalBytes{"z: 'q'\na: 007\n"}}}, {"marshal bytes flow", map[string]any{"k": compatMarshalBytes{"[1, 'x', {b: 1}]"}}}, {"marshal bytes literal", map[string]any{"k": compatMarshalBytes{"|\n  a\n  b\n"}}}, {"marshal bytes seq", map[string]any{"k": compatMarshalBytes{"- 1\n- z: 1\n  a: 2\n"}}}, {"marshal bytes top", compatMarshalBytes{"z: 1\na: 2\n"}}, {"marshal bytes comment", map[string]any{"k": compatMarshalBytes{"z: 1 # c\n# d\na: 2\n"}}}, {"marshal bytes in seq", []any{compatMarshalBytes{"z: 1\na: 2\n"}, compatMarshalBytes{"x"}}}, {"marshal bytes quoted", map[string]any{"k": compatMarshalBytes{"\"a\\tb\""}}}, {"marshal bytes error", compatMarshalBytes{""}}, {"marshal bytes nested literal", map[string]any{"k": compatMarshalBytes{"x:\n  y: |-\n    a\n    b\n  z: 1\n"}}}, {"marshal bytes null", map[string]any{"k": compatMarshalBytes{"null"}}}, {"marshal bytes tilde", map[string]any{"k": compatMarshalBytes{"~"}}},
	{"omit iszero", struct {
		A compatIsZero `yaml:"a,omitempty"`
		B compatIsZero `yaml:"b,omitempty"`
		C compatIsZero `yaml:"c,omitzero"`
		D *int         `yaml:"d,omitempty"`
		E any          `yaml:"e,omitempty"`
		F [0]int       `yaml:"f,omitempty"`
		G []int        `yaml:"g,omitzero"`
		H struct{}     `yaml:"h,omitempty"`
		I float64      `yaml:"i,omitempty"`
		J bool         `yaml:"j,omitempty"`
	}{A: compatIsZero{7}, B: compatIsZero{0}, C: compatIsZero{7}, G: []int{}}},
	{"flow nesting", struct {
		A []any          `yaml:"a,flow"`
		B map[string]any `yaml:"b,flow"`
		C []compatInner  `yaml:"c,flow"`
		D []string       `yaml:"d,flow"`
		E []any          `yaml:"e,flow"`
		F []any          `yaml:"f,flow"`
	}{A: []any{1, []any{2, 3}, map[string]any{"x": 1}, nil}, B: map[string]any{"y": []any{"a"}, "x": map[string]any{}, "w": nil}, C: []compatInner{{"a", 1}}, D: nil, E: []any{}, F: []any{1.5, true, "x y", time.Second}}},
	{"flow on scalar", struct {
		A int `yaml:"a,flow"`
	}{1}},
	{"lines in list", []string{"a\nb", "c\nd\n"}}, {"lines in map in list", []map[string]string{{"k": "a\nb\n", "l": "c\nd"}}}, {"lines nested", map[string]map[string]string{"x": {"y": "a\n b\n\nc"}}}, {"lines in seq in map", map[string][]string{"k": {"a\nb", "c"}}}, {"lines in seq in seq", [][]string{{"a\nb"}}},
	{"blank lines in list in map", map[string][]string{"k": {"a\n\nb", "c\n\n\nd\n\n"}}}, {"blank lines in map in list", []map[string]string{{"k": "a\n\nb", "l": "\nc\n\n"}}}, {"blank lines in list in list", [][]string{{"a\n\nb"}}}, {"blank lines in list in map in map", map[string]map[string][]string{"x": {"y": {"a\n\nb\n"}}}}, {"blank lines in map in list in map", map[string][]map[string]string{"x": {{"y": "a\n\nb\n"}}}}, {"blank lines in struct", compatInner{A: "a\n\nb\n\n\n"}}, {"blank lines in struct in struct", struct{ X compatInner }{compatInner{A: "a\n\nb\n\n\n"}}}, {"blank lines in marshaler", map[string]any{"k": compatMarshalAny{"a\n\nb"}, "l": compatText{"a\n\nb"}}},
	{"quotes", []string{"a\\b\u00a0", "#\u2028", "# é", "# \x7f", "# 😀", "#\a\v\f\b\r\x1b\x00"}},
	{"numbers as text", []string{"1.0e400", "0x10000000000000000", "-0x1", "1e400", "00", "0b", "1__0", "_", "1_", ".", "-.5", "1.e3", "2001-12-14 21:59", "2001-12-14T21:59:43", "2001-12-14T21:59:43+01:00", "23:59:59", "24:00", "1:60"}},
	{"nested omitempty", struct {
		A struct {
			B struct{ C int }
			D []int
			E *int
			F [1]int
		} `yaml:"a,omitempty"`
		G netip.Addr      `yaml:"g,omitempty"`
		H struct{ x int } `yaml:"h,omitempty"`
		I []int           `yaml:"i,omitempty"`
		J *struct{}       `yaml:"j,omitempty"`
	}{I: []int{}, J: &struct{}{}}},
	{"duration keys", map[time.Duration]int{time.Second: 1}}, {"pointer keys", map[any]any{int8(1): 1, uint(2): 2, float32(0.5): 3}}, {"string keys", map[compatString]int{"b": 1, "a": 2}},
	{"chan", make(chan int)}, {"func", func() {}}, {"complex", complex(1, 2)}, {"chan field", struct{ C chan int }{}},
	{"error value", errors.New("x")},
}

func compatEncodeCases(f func(name string, v any)) {
	for _, c := range compatValues {
		f(c.name, c.value)
	}
	for _, s := range compatStrings {
		f("value "+strconv.Quote(s), map[string]any{"k": s, "z": 1})
		f("element "+strconv.Quote(s), []any{s, 1})
		f("top "+strconv.Quote(s), s)
		f("key "+strconv.Quote(s), map[string]int{s: 1})
		f("flow "+strconv.Quote(s), struct {
			F []string       `yaml:"f,flow"`
			M map[string]int `yaml:"m,flow"`
		}{[]string{s, "x"}, map[string]int{s: 1}})
	}
}
