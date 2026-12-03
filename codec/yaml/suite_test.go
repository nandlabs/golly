package yaml

import (
	"encoding/json"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"
)

// The YAML test suite (https://github.com/yaml/yaml-test-suite, release
// data-2022-01-17), packed into one file.
type suiteCase struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	YAML   string  `json:"yaml"`
	Events string  `json:"events"`
	JSON   *string `json:"json"`
	Error  bool    `json:"error"`
}

func loadSuite(t testing.TB) []suiteCase {
	t.Helper()
	data, err := os.ReadFile("testdata/yaml-test-suite.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []suiteCase
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	return cases
}

// suiteExceptions are the cases where the parser deliberately does something
// else than the suite expects.
var suiteExceptions = map[string]string{
	"2JQS":     "duplicate keys are an error, here two empty ones",
	"9C9N":     "lines inside [] need no indentation: a closing bracket at the column of its key is common",
	"VJP3/00":  "lines inside {} need no indentation, as for []",
	"Y79Y/003": "lines inside [] need no indentation, so a tab there is harmless",
	"QB6E":     "continuation lines of a quoted scalar need no indentation",
	"DK95/01":  "continuation lines of a quoted scalar need no indentation, so a tab there is harmless",
	"G5U8":     "a lone - inside [] is the string \"-\", as in [cat, -]",
	"YJV2":     "a lone - inside [] is the string \"-\", as in [cat, -]",
	"L24T/01":  "a block scalar cut off by the end of the file without a line break does not gain one",
}

func TestSuiteEvents(t *testing.T) {
	passed := 0
	for _, tc := range loadSuite(t) {
		t.Run(tc.ID, func(t *testing.T) {
			got, err := eventsOf(tc.YAML)
			ok := err != nil
			if !tc.Error {
				ok = err == nil && got == tc.Events
			}
			if reason, skip := suiteExceptions[tc.ID]; skip {
				if ok {
					t.Errorf("passes now; remove the exception %q", reason)
				}
				return
			}
			if ok {
				passed++
				return
			}
			t.Errorf("%s (want error: %v)\n%s\n--- got (%v)\n%s--- want\n%s", tc.Name, tc.Error, tc.YAML, err, got, tc.Events)
		})
	}
	t.Logf("%d cases passed, %d exceptions", passed, len(suiteExceptions))
}

// eventsOf renders a stream in the notation of the suite's test.event files.
func eventsOf(text string) (string, error) {
	var b strings.Builder
	b.WriteString("+STR\n")
	p := newParser(text, 0)
	for {
		doc, err := p.next()
		if err != nil {
			return b.String(), err
		}
		if doc == nil {
			b.WriteString("-STR\n")
			return b.String(), nil
		}
		b.WriteString("+DOC")
		if doc.explicitStart {
			b.WriteString(" ---")
		}
		b.WriteByte('\n')
		writeEvents(&b, doc.root)
		b.WriteString("-DOC")
		if doc.explicitEnd {
			b.WriteString(" ...")
		}
		b.WriteByte('\n')
	}
}

func writeEvents(b *strings.Builder, n *node) {
	prop := func() {
		if n.anchor != "" {
			b.WriteString(" &" + n.anchor)
		}
		if n.tag != "" {
			b.WriteString(" <" + n.tag + ">")
		}
	}
	switch n.kind {
	case aliasNode:
		b.WriteString("=ALI *" + n.value + "\n")
	case scalarNode:
		b.WriteString("=VAL")
		prop()
		b.WriteByte(' ')
		b.WriteByte(":'\"|>"[n.style])
		b.WriteString(strings.NewReplacer("\\", `\\`, "\n", `\n`, "\t", `\t`, "\r", `\r`, "\b", `\b`).Replace(n.value))
		b.WriteByte('\n')
	default:
		name, brackets := "SEQ", " []"
		if n.kind == mapNode {
			name, brackets = "MAP", " {}"
		}
		b.WriteString("+" + name)
		if n.flow {
			b.WriteString(brackets)
		}
		prop()
		b.WriteByte('\n')
		for _, item := range n.items {
			writeEvents(b, item)
		}
		b.WriteString("-" + name + "\n")
	}
}

// TestSuiteJSON decodes the documents that the suite also gives as JSON.
func TestSuiteJSON(t *testing.T) {
	exceptions := map[string]string{
		"565N": "!!binary is decoded, the suite's JSON has its text with line breaks",
	}
	for _, tc := range loadSuite(t) {
		if tc.JSON == nil || tc.Error || suiteExceptions[tc.ID] != "" {
			continue
		}
		t.Run(tc.ID, func(t *testing.T) {
			var want []any
			for dec := json.NewDecoder(strings.NewReader(*tc.JSON)); ; {
				var v any
				if err := dec.Decode(&v); err == io.EOF {
					break
				} else if err != nil {
					t.Skipf("the suite's JSON is not usable: %v", err)
				}
				want = append(want, v)
			}
			var got []any
			err := DecodeAll([]byte(tc.YAML), &got, DecodeOptions{})
			b, jsonErr := json.Marshal(got)
			var plain []any
			_ = json.Unmarshal(b, &plain)
			same := err == nil && jsonErr == nil && len(plain) == len(want) && (len(want) == 0 || reflect.DeepEqual(plain, want))
			if reason, skip := exceptions[tc.ID]; skip {
				if same {
					t.Errorf("passes now; remove the exception %q", reason)
				}
				return
			}
			if !same {
				t.Errorf("%s\n%s\n got %s (%v)\nwant %v", tc.Name, tc.YAML, b, err, want)
			}
		})
	}
}
