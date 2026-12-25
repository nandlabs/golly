package codec

import (
	"math"
	"reflect"
	"testing"
	"unicode/utf8"

	"oss.nandlabs.io/golly/codec/yaml"
)

type fuzzDoc struct {
	S   string            `yaml:"s"`
	P   *string           `yaml:"p"`
	L   []string          `yaml:"l"`
	M   map[string]string `yaml:"m"`
	O   yaml.MapSlice     `yaml:"o"`
	N   int64             `yaml:"n"`
	U   uint32            `yaml:"u"`
	F   float64           `yaml:"f"`
	B   bool              `yaml:"b"`
	Sub *fuzzDoc          `yaml:"sub,omitempty"`
}

// FuzzYamlCanonicalRoundTrip checks the canonical guarantee for arbitrary
// strings and numbers: the output decodes (strictly) to the same value, and
// encoding that value again gives the same bytes.
func FuzzYamlCanonicalRoundTrip(f *testing.F) {
	for _, s := range []string{"", "a", "007", "1.0", "yes", "null", "~", " lead", "trail ", "a\nb", "a\nb\n", "a\n\n\n",
		"  code\nx", "\n  x", "a\tb", "a\r\nb", "héllo\nwörld", "日本語", "😀", "- x", "k: v", "#", "a #b", "'q'", "\"q\"",
		"\\", "\x00", "\u2028", "\ufeff", "a \nb", "\n", "\n\n", "---", "...", "<<", "&a", "*a", "!t", "%x", "@", "`", "|", ">", "{", "["} {
		f.Add(s, int64(-7), uint32(7), 1.5, true)
	}
	f.Add("x", int64(math.MinInt64), uint32(math.MaxUint32), math.MaxFloat64, false)
	f.Add("x", int64(0), uint32(0), math.SmallestNonzeroFloat64, false)
	f.Add("x", int64(1), uint32(1), math.Inf(-1), false)
	f.Fuzz(func(t *testing.T, s string, n int64, u uint32, fl float64, b bool) {
		if !utf8.ValidString(s) || math.IsNaN(fl) {
			t.Skip()
		}
		p := s
		v := fuzzDoc{
			S: s, P: &p, L: []string{s, s + "\n", ""}, M: map[string]string{s: s, "k": s},
			O: yaml.MapSlice{{Key: "z" + s, Value: s}, {Key: "a", Value: "x"}},
			N: n, U: u, F: fl, B: b,
			Sub: &fuzzDoc{S: s, L: []string{}, M: map[string]string{}, O: yaml.MapSlice{}},
		}
		c := strictCodec(YamlCanonical, YamlStrict, YamlStrictSyntax)
		out, err := c.EncodeToString(v)
		if err != nil {
			t.Fatalf("encode %q: %v", s, err)
		}
		var back fuzzDoc
		if err = c.DecodeString(out, &back); err != nil {
			t.Fatalf("decode %q: %v\n%s", s, err, out)
		}
		if !reflect.DeepEqual(back, v) {
			t.Fatalf("round trip of %q changed the value:\n got %#v\nwant %#v\n%s", s, back, v, out)
		}
		again, err := c.EncodeToString(back)
		if err != nil || again != out {
			t.Fatalf("re-encoding %q is not byte-stable (%v):\n%s\n---\n%s", s, err, out, again)
		}
	})
}

type fuzzTarget struct {
	Name  string            `yaml:"name"`
	Code  *string           `yaml:"code"`
	Count int               `yaml:"count"`
	Ratio float64           `yaml:"ratio"`
	Items []fuzzTarget      `yaml:"items"`
	Tags  map[string]string `yaml:"tags"`
	Cols  yaml.MapSlice     `yaml:"cols"`
}

// FuzzYamlStrictRead feeds arbitrary documents to the strict decoder. It must
// not panic; when a document decodes, the canonical encoding of the result
// must decode to the same value and re-encode to the same bytes.
func FuzzYamlStrictRead(f *testing.F) {
	for _, s := range []string{
		"name: a\ncode: 007\ncount: 3\nratio: 1.5\n",
		"items:\n  - name: x\n    items:\n      - code: 1.0\n",
		"tags: {a: 1, b: yes}\ncols:\n  z: 1\n  a: [1, {k: v}]\n",
		"name: !!str 007\n", "name: &a x\ncode: *a\n", "cols:\n  <<: {a: 1}\n", "a: 1\n---\nb: 2\n",
		"name: |-\n  a\n  b\n", "name: >\n  folded\n", "? [a]\n: b\n", "name: [1\n", "nmea: x\n", "",
		"null", "~", "[]", "{}", "- a", "name: \"\\u2028\"\n", "cols: ~\n", "tags:\n  007: x\n",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, doc string) {
		for _, opts := range [][]string{{YamlStrict}, {YamlStrict, YamlStrictSyntax}, {YamlStrictSyntax}} {
			var v fuzzTarget
			if err := strictCodec(opts...).DecodeString(doc, &v); err != nil {
				continue
			}
			var m map[string]interface{}
			_ = strictCodec(opts...).DecodeString(doc, &m)
			var ms yaml.MapSlice
			_ = strictCodec(opts...).DecodeString(doc, &ms)

			c := strictCodec(YamlCanonical, YamlStrict, YamlStrictSyntax)
			out, err := c.EncodeToString(v)
			if err != nil {
				// Only invalid UTF-8 cannot be written canonically.
				continue
			}
			var back fuzzTarget
			if err = c.DecodeString(out, &back); err != nil {
				t.Fatalf("canonical output does not decode: %v\ninput: %q\noutput:\n%s", err, doc, out)
			}
			again, err := c.EncodeToString(back)
			if err != nil || again != out {
				t.Fatalf("canonical output is not byte-stable (%v)\ninput: %q\n%s\n---\n%s", err, doc, out, again)
			}
		}
	})
}
