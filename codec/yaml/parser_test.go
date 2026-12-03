package yaml

import (
	"encoding/binary"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

// TestSyntaxErrors checks that common mistakes are reported where they are and
// in words that help.
func TestSyntaxErrors(t *testing.T) {
	for _, tc := range []struct{ name, yaml, want string }{
		{"tab indentation", "a:\n\tb: 1\n", "line 2, column 2: tabs cannot be used for indentation"},
		{"tab before entry", "a:\n  - b\n\t- c\n", "line 3, column 2: tabs cannot be used for indentation"},
		{"two keys on a line", "a: b: c\n", "line 1, column 5: a mapping value is not allowed here"},
		{"over-indented key", "a: 1\n  b: 2\n", "line 2, column 4: a mapping value is not allowed here: the key must be on one line"},
		{"over-indented key after quotes", "a: '1'\n  b: 2\n", "line 2, column 3: unexpected content: check the indentation, or quote the value"},
		{"under-indented key", "a:\n    b: 1\n  c: 2\n", "line 3, column 3: unexpected content: check the indentation, or quote the value"},
		{"missing colon", "a: 1\nb\nc: 2\n", "line 2, column 1: expected a mapping key followed by ':'"},
		{"missing space after colon", "a: 1\nb:2\n", "line 2, column 1: expected a mapping key followed by ':'"},
		{"entry in a mapping", "a: 1\n- b\n", "line 2, column 1: a sequence entry is not allowed inside a mapping"},
		{"entry on the key's line", "a: - b\n", "line 1, column 4: a sequence entry is not allowed here"},
		{"duplicate key", "a: 1\nb: 2\na: 3\n", `line 3, column 1: mapping key "a" is already defined on line 1`},
		{"duplicate key in flow", "{a: 1, 'a': 3}\n", `line 1, column 8: mapping key "a" is already defined on line 1`},
		{"reserved start", "a: @b\n", `line 1, column 4: a plain value cannot start with "@": quote it`},
		{"percent start", "a: %b\n", `line 1, column 4: a plain value cannot start with "%": quote it`},
		{"open bracket", "a: [1, 2\nb: 3\n", "line 1, column 8: a mapping key inside [] must be on one line (is a ']' missing?)"},
		{"open bracket at end", "a: [1, 2\n", `line 1, column 4: missing closing "]"`},
		{"open brace", "a: {b: 1\n", `line 1, column 4: missing closing "}"`},
		{"open quote", "a: \"b\nc: d\n", `line 1, column 4: missing closing quote "`},
		{"open quote before a document", "a: 'b\n---\nc: d\n", "line 1, column 4: missing closing quote before the document marker"},
		{"text after quotes", "a: 'b' c\n", "line 1, column 8: unexpected content after the value"},
		{"unknown escape", `a: "\d"`, `line 1, column 5: unknown escape sequence \d`},
		{"short escape", `a: "\x4"`, "line 1, column 5: expected 2 hexadecimal digits"},
		{"lone surrogate", `a: "\ud83d"`, "line 1, column 5: invalid character code in escape sequence"},
		{"bad surrogate pair", `a: "\ud83d\u0041"`, "line 1, column 5: invalid surrogate pair"},
		{"code too large", `a: "\U00110000"`, "line 1, column 5: invalid character code in escape sequence"},
		{"unknown anchor", "a: *x\n", `line 1, column 4: unknown anchor "x"`},
		{"unnamed anchor", "a: & b\n", "line 1, column 4: an anchor needs a name"},
		{"unnamed alias", "a: * b\n", "line 1, column 4: an alias needs a name"},
		{"two anchors", "a: &x &y b\n", "line 1, column 7: a value cannot have two anchors"},
		{"two tags", "a: !x !y b\n", "line 1, column 7: a value cannot have two tags"},
		{"anchored alias", "a: &x 1\nb: &y *x\n", "line 2, column 4: an alias cannot have an anchor or a tag"},
		{"unknown tag handle", "a: !e!x 1\n", "line 1, column 4: unknown tag handle !e!"},
		{"bad tag", "a: !!x!y 1\n", "line 1, column 4: invalid tag !!x!y"},
		{"bad tag escape", "a: !x%g1 1\n", "line 1, column 4: invalid escape in tag !x%g1"},
		{"bad verbatim tag", "a: !<x 1\n", "line 1, column 4: invalid verbatim tag"},
		{"bad escape in a verbatim tag", "a: !<x%> 1\n", "line 1, column 4: invalid escape in tag !<x%>"},
		{"bad block header", "a: |x\n  b\n", "line 1, column 5: invalid block scalar header"},
		{"text after block header", "a: | b\n  c\n", "line 1, column 6: unexpected content after the block scalar header"},
		{"version", "%YAML 2.0\n---\na: 1\n", "line 1, column 1: unsupported YAML version 2.0"},
		{"bad version", "%YAML x\n---\na: 1\n", "line 1, column 1: invalid %YAML directive"},
		{"bad tag directive", "%TAG x\n---\na: 1\n", "line 1, column 1: invalid %TAG directive"},
		{"duplicate tag directive", "%TAG !e! x\n%TAG !e! y\n---\na: 1\n", "line 2, column 1: duplicate %TAG directive for !e!"},
		{"lone directive", "%YAML 1.2\n", "a directive must be followed by a document starting with '---'"},
		{"multi-line key", "'a\n b': c\n", "line 1, column 1: a mapping key must be on one line"},
		{"column counts characters", "é: 'ü' x\n", "line 1, column 8: unexpected content after the value"},
		{"windows line breaks", "a: 1\r\nb: 'c' d\r\n", "line 2, column 8: unexpected content after the value"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			events, err := eventsOf(tc.yaml)
			if err == nil {
				t.Fatalf("no error:\n%s", events)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got  %v\nwant %s", err, tc.want)
			}
		})
	}
}

func TestAdjacentValues(t *testing.T) {
	for in, want := range map[string]string{
		"{a:1}":                   `{a: 1}`,
		"{a:1, b:2}":              `{a: 1, b: 2}`,
		"{a:b:c}":                 `{a: b:c}`,
		"{a:[1], b:{c:2}}":        `{a: [1], b: {c: 2}}`,
		"{a:'x'}":                 `{a: x}`,
		"{'a':1}":                 `{a: 1}`,
		"{http://x/y, b: 1}":      `{http://x/y: , b: 1}`,
		"{u: http://x:80/y}":      `{u: http://x:80/y}`,
		"[a:1]":                   `[a:1]`,
		"{a:1: 2}":                `{a:1: 2}`,
		"{a:1 # comment\n, b: 2}": `{a: 1, b: 2}`,
	} {
		p := newParser(in, 0)
		doc, err := p.next()
		if err != nil {
			t.Errorf("%s: %v", in, err)
			continue
		}
		if got := flat(doc.root); got != want {
			t.Errorf("%s: got %s, want %s", in, got, want)
		}
	}
}

// flat renders a node on one line.
func flat(n *node) string {
	if n.kind != seqNode && n.kind != mapNode {
		return n.value
	}
	var parts []string
	for i := 0; i < len(n.items); i++ {
		s := flat(n.items[i])
		if n.kind == mapNode {
			i++
			s += ": " + flat(n.items[i])
		}
		parts = append(parts, s)
	}
	if n.kind == mapNode {
		return "{" + strings.Join(parts, ", ") + "}"
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

func utf16Text(s string, order binary.AppendByteOrder) []byte {
	out := order.AppendUint16(nil, 0xfeff)
	for _, u := range utf16.Encode([]rune(s)) {
		out = order.AppendUint16(out, u)
	}
	return out
}

func TestDecodeText(t *testing.T) {
	const text = "name: héllo 😀\n"
	for _, data := range [][]byte{[]byte(text), utf16Text(text, binary.LittleEndian), utf16Text(text, binary.BigEndian)} {
		if got, err := decodeText(data); err != nil || got != text {
			t.Errorf("%x: got %q, %v", data, got, err)
		}
	}
	for _, bad := range []string{"\xff\xfea", "\xff\xfe\x3d\xd8", "\xff\xfe\x3d\xd8a\x00", "\xff\xfe\x00\xdca\x00"} {
		if got, err := decodeText([]byte(bad)); err == nil {
			t.Errorf("%x: got %q, want an error", bad, got)
		}
	}
}

func TestDepthLimit(t *testing.T) {
	nested := map[string]func(n int) string{
		"flow sequences":  func(n int) string { return strings.Repeat("[", n) + strings.Repeat("]", n) },
		"flow mappings":   func(n int) string { return strings.Repeat("{a: ", n) + strings.Repeat("}", n) },
		"block sequences": func(n int) string { return strings.Repeat("- ", n) + "a" },
		"explicit keys":   func(n int) string { return strings.Repeat("? ", n) + "a" },
		"tags and lines": func(n int) string {
			var b strings.Builder
			for i := range n {
				b.WriteString(strings.Repeat(" ", i) + "a:\n")
			}
			return b.String()
		},
	}
	for name, doc := range nested {
		if _, err := newParser(doc(50), 60).next(); err != nil {
			t.Errorf("%s: 50 levels: %v", name, err)
		}
		if _, err := newParser(doc(100), 60).next(); err == nil || !strings.Contains(err.Error(), "nested more than 60 levels deep") {
			t.Errorf("%s: 100 levels: got %v", name, err)
		}
		if _, err := newParser(doc(5000), 0).next(); err == nil {
			t.Errorf("%s: 5,000 levels: no error", name)
		}
	}
}

// TestParseTimeIsLinear parses inputs that are known to make YAML parsers slow.
func TestParseTimeIsLinear(t *testing.T) {
	const n = 1 << 16
	for name, text := range map[string]string{
		"colons":           "{" + strings.Repeat("a:", n) + "}",
		"blank lines":      "a: b" + strings.Repeat("\n", n) + "c: d\n",
		"blank in plain":   "a: b" + strings.Repeat("\n\n c", n/4) + "\n",
		"comments":         "a:\n" + strings.Repeat("# x\n", n) + " b\n",
		"keys":             strings.Repeat("a: &a\n", 1),
		"open quotes":      strings.Repeat("- '\n", n),
		"short flow pairs": "[" + strings.Repeat("a: b,", n) + "]",
		"tabs":             strings.Repeat("\t", n) + "a",
		"dashes":           strings.Repeat("-\n", n),
		"block scalars":    strings.Repeat("- |\n\n\n", n/4),
		"blank block":      "- |\n" + strings.Repeat("\n", n) + "- |\n",
		"empty entries":    strings.Repeat("-\n\n", n/2),
		"spaces":           "a: b" + strings.Repeat(" ", n) + "c",
		"errors":           strings.Repeat("%X\n", n),
	} {
		start := time.Now()
		p := newParser(text, 0)
		for {
			doc, err := p.next()
			if doc == nil || err != nil {
				break
			}
		}
		if d := time.Since(start); d > 10*time.Second {
			t.Errorf("%s: %d bytes took %v", name, len(text), d)
		}
	}
}

func FuzzParse(f *testing.F) {
	for _, tc := range loadSuite(f) {
		f.Add(tc.YAML)
	}
	f.Fuzz(func(t *testing.T, text string) {
		start := time.Now()
		events, err := eventsOf(text)
		if d := time.Since(start); d > time.Second {
			t.Errorf("%d bytes took %v", len(text), d)
		}
		if err != nil {
			e, ok := err.(*Error)
			if !ok || e.Line < 1 || e.Column < 1 || e.Msg == "" {
				t.Errorf("error without a position: %#v", err)
			}
			return
		}
		if again, err := eventsOf(text); err != nil || again != events {
			t.Errorf("parsing twice gave different results")
		}
	})
}
