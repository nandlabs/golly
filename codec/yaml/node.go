package yaml

import (
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"
)

type nodeKind uint8

const (
	scalarNode nodeKind = iota
	seqNode
	mapNode
	aliasNode
)

type scalarStyle uint8

const (
	plainStyle scalarStyle = iota
	singleQuotedStyle
	doubleQuotedStyle
	literalStyle
	foldedStyle
)

// node is one element of a parsed document.
type node struct {
	kind   nodeKind
	style  scalarStyle
	flow   bool // collection written as [...] or {...}
	empty  bool // scalar with no text at all (an implicit null)
	value  string
	raw    string // source text of a one-line plain or quoted scalar
	tag    string // resolved tag, "!" for the non-specific tag, "" for none
	anchor string
	// items holds the elements of a sequence, or the alternating keys and
	// values of a mapping.
	items  []*node
	target *node // what an alias refers to
	off    int   // byte offset in the source
}

// Error describes a problem in a YAML document or in decoding it.
type Error struct {
	// Path is the key path of the offending node, such as $.spec.items[2].name.
	// It is empty when the path is not known, as for syntax errors.
	Path string
	// Line and Column are 1-based; zero when the position is not known.
	// Column counts characters, not bytes.
	Line   int
	Column int
	// Msg describes the problem.
	Msg string
	// Err is the underlying error, if any, such as one returned by an
	// UnmarshalYAML method.
	Err error
}

func (e *Error) Error() string {
	var b strings.Builder
	b.WriteString("yaml")
	if e.Line > 0 {
		fmt.Fprintf(&b, ": line %d, column %d", e.Line, e.Column)
	}
	if e.Path != "" {
		b.WriteString(": ")
		b.WriteString(e.Path)
	}
	b.WriteString(": ")
	b.WriteString(e.Msg)
	return b.String()
}

// Unwrap returns the underlying error, if any.
func (e *Error) Unwrap() error { return e.Err }

// source is the text being parsed. It turns byte offsets into positions, which
// is only needed for error messages.
type source struct {
	text  string
	lines []int // offsets of line starts, built on first use
}

func (s *source) position(off int) (line, column int) {
	if s.lines == nil {
		s.lines = append(s.lines, 0)
		for i := 0; i < len(s.text); i++ {
			if s.text[i] == '\n' {
				s.lines = append(s.lines, i+1)
			}
		}
	}
	if off > len(s.text) {
		off = len(s.text)
	}
	line = sort.SearchInts(s.lines, off+1)
	return line, utf8.RuneCountInString(s.text[s.lines[line-1]:off]) + 1
}

func (s *source) errorAt(off int, format string, args ...any) *Error {
	e := &Error{Msg: fmt.Sprintf(format, args...)}
	e.Line, e.Column = s.position(off)
	return e
}
