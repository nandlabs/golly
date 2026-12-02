package codec

import (
	"bytes"
	"context"
	"encoding"
	"fmt"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/goccy/go-yaml"
)

// The canonical YAML encoder (see YamlCanonical) writes YAML with fixed rules
// that live in this file, so its output does not depend on the version of the
// underlying YAML library:
//
//   - block style only, two-space indentation, sequences indented under their key;
//   - struct fields in declaration order, map keys sorted (numerically for numeric keys);
//   - empty collections as [] and {}, nil values as null;
//   - yaml.MapSlice is written as a mapping in slice order, yaml.MapItem as a
//     one-entry mapping; their keys are always written as strings (key 0 as
//     "0"), matching how YamlStrict reads them;
//   - a string is written plain only when it starts with a letter, '_' or '/',
//     contains only ASCII letters, digits, ' ', '_', '-', '.' and '/', does not
//     end with a space and is not a YAML 1.1 boolean or null word;
//   - a string value containing a line break is written as a literal block
//     scalar: "|-" without a trailing line break, "|" with exactly one and "|+"
//     with more; the indentation indicator 2 is added ("|2-") when the first
//     non-empty line starts with a space. It is double-quoted instead when it
//     has no non-empty line, a line ending in a space, or a character that
//     double-quoting would escape other than the line break;
//   - every other string is double-quoted, escaping only '"', '\', control
//     characters, U+2028, U+2029 and U+FEFF; mapping keys are never block scalars;
//   - floats use the shortest representation that round-trips, always with a
//     '.' or an exponent; .inf, -.inf and .nan for the special values;
//   - time.Duration is written as its String form, encoding.TextMarshaler
//     values as strings.
const yamlCanonicalMaxDepth = 1000

type ycKind int

const (
	ycScalar ycKind = iota
	ycSeq
	ycMap
)

type ycNode struct {
	kind   ycKind
	text   string // scalar text, already quoted when needed; block scalar header ("|2-") when lines != nil
	lines  []string
	items  []*ycNode
	keys   []string // mapping keys, already quoted when needed
	values []*ycNode
}

var ycNull = &ycNode{kind: ycScalar, text: "null"}

var (
	textMarshalerType = reflect.TypeOf((*encoding.TextMarshaler)(nil)).Elem()
	ifaceMarshalerTyp = reflect.TypeOf((*yaml.InterfaceMarshaler)(nil)).Elem()
	ifaceMarshalerCtx = reflect.TypeOf((*yaml.InterfaceMarshalerContext)(nil)).Elem()
	bytesMarshalerTyp = reflect.TypeOf((*yaml.BytesMarshaler)(nil)).Elem()
	bytesMarshalerCtx = reflect.TypeOf((*yaml.BytesMarshalerContext)(nil)).Elem()
	mapSliceType      = reflect.TypeOf(yaml.MapSlice{})
	mapItemType       = reflect.TypeOf(yaml.MapItem{})
)

func encodeCanonicalYAML(v interface{}) ([]byte, error) {
	n, err := ycBuild(reflect.ValueOf(v), 0)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	switch {
	case n.kind == ycScalar:
		ycWriteScalar(&b, n, 2)
	case n.kind == ycSeq && len(n.items) == 0:
		b.WriteString("[]\n")
	case n.kind == ycMap && len(n.keys) == 0:
		b.WriteString("{}\n")
	case n.kind == ycSeq:
		ycWriteSeq(&b, n, 0, false)
	default:
		ycWriteMap(&b, n, 0, false)
	}
	return b.Bytes(), nil
}

// marshalerOf returns the value through which v implements one of the
// marshaling interfaces, preferring the pointer receiver when addressable.
func marshalerOf(v reflect.Value, t reflect.Type) (reflect.Value, bool) {
	if !v.CanInterface() {
		return reflect.Value{}, false
	}
	if v.Type().Implements(t) {
		if (v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface) && v.IsNil() {
			return reflect.Value{}, false
		}
		return v, true
	}
	if v.CanAddr() && v.Addr().Type().Implements(t) {
		return v.Addr(), true
	}
	return reflect.Value{}, false
}

func ycBuild(v reflect.Value, depth int) (*ycNode, error) {
	if depth > yamlCanonicalMaxDepth {
		return nil, fmt.Errorf("yaml: canonical encoding exceeded max depth %d (cyclic value?)", yamlCanonicalMaxDepth)
	}
	if !v.IsValid() {
		return ycNull, nil
	}
	switch v.Type() {
	case durationType:
		return ycString(time.Duration(v.Int()).String())
	case mapSliceType:
		if v.IsNil() {
			return ycNull, nil
		}
		return ycBuildMapSlice(v.Interface().(yaml.MapSlice), depth)
	case mapItemType:
		return ycBuildMapSlice(yaml.MapSlice{v.Interface().(yaml.MapItem)}, depth)
	}
	if m, ok := marshalerOf(v, ifaceMarshalerCtx); ok {
		out, err := m.Interface().(yaml.InterfaceMarshalerContext).MarshalYAML(context.Background())
		if err != nil {
			return nil, err
		}
		return ycBuild(reflect.ValueOf(out), depth+1)
	}
	if m, ok := marshalerOf(v, ifaceMarshalerTyp); ok {
		out, err := m.Interface().(yaml.InterfaceMarshaler).MarshalYAML()
		if err != nil {
			return nil, err
		}
		return ycBuild(reflect.ValueOf(out), depth+1)
	}
	if m, ok := marshalerOf(v, bytesMarshalerCtx); ok {
		out, err := m.Interface().(yaml.BytesMarshalerContext).MarshalYAML(context.Background())
		if err != nil {
			return nil, err
		}
		return ycFromYAML(out, depth)
	}
	if m, ok := marshalerOf(v, bytesMarshalerTyp); ok {
		out, err := m.Interface().(yaml.BytesMarshaler).MarshalYAML()
		if err != nil {
			return nil, err
		}
		return ycFromYAML(out, depth)
	}
	if m, ok := marshalerOf(v, textMarshalerType); ok {
		out, err := m.Interface().(encoding.TextMarshaler).MarshalText()
		if err != nil {
			return nil, err
		}
		return ycString(string(out))
	}

	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if v.IsNil() {
			return ycNull, nil
		}
		return ycBuild(v.Elem(), depth+1)
	case reflect.String:
		return ycString(v.String())
	case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64:
		return &ycNode{kind: ycScalar, text: ycNumberOrBool(v)}, nil
	case reflect.Slice:
		if v.IsNil() {
			return ycNull, nil
		}
		fallthrough
	case reflect.Array:
		n := &ycNode{kind: ycSeq, items: make([]*ycNode, v.Len())}
		for i := 0; i < v.Len(); i++ {
			item, err := ycBuild(v.Index(i), depth+1)
			if err != nil {
				return nil, err
			}
			n.items[i] = item
		}
		return n, nil
	case reflect.Map:
		if v.IsNil() {
			return ycNull, nil
		}
		n := &ycNode{kind: ycMap}
		if err := ycAddMapEntries(n, v, nil, depth); err != nil {
			return nil, err
		}
		return n, nil
	case reflect.Struct:
		return ycBuildStruct(v, depth)
	}
	return nil, fmt.Errorf("yaml: canonical encoding does not support %s", v.Type())
}

// ycFromYAML canonicalizes YAML produced by a yaml.BytesMarshaler.
func ycFromYAML(b []byte, depth int) (*ycNode, error) {
	var out interface{}
	if err := yaml.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return ycBuild(reflect.ValueOf(out), depth+1)
}

func ycBuildStruct(v reflect.Value, depth int) (*ycNode, error) {
	info, err := yamlStructFields(v.Type())
	if err != nil {
		return nil, err
	}
	n := &ycNode{kind: ycMap}
	mapIdx := 0
	addInlineMaps := func(upTo int) error {
		for ; mapIdx < len(info.inlineMaps) && info.inlineMaps[mapIdx].pos <= upTo; mapIdx++ {
			mv, ok := fieldByIndex(v, info.inlineMaps[mapIdx].index)
			if !ok || mv.IsNil() {
				continue
			}
			if err := ycAddMapEntries(n, mv, info.byName, depth); err != nil {
				return err
			}
		}
		return nil
	}
	for i, f := range info.fields {
		if err := addInlineMaps(i); err != nil {
			return nil, err
		}
		fv, ok := fieldByIndex(v, f.index)
		if !ok {
			continue
		}
		if (f.omitZero && ycIsZero(fv)) || (f.omitEmpty && ycIsEmpty(fv)) {
			continue
		}
		child, err := ycBuild(fv, depth+1)
		if err != nil {
			return nil, err
		}
		key, err := ycQuote(f.name)
		if err != nil {
			return nil, err
		}
		n.keys = append(n.keys, key)
		n.values = append(n.values, child)
	}
	if err := addInlineMaps(len(info.fields)); err != nil {
		return nil, err
	}
	return n, nil
}

// ycBuildMapSlice writes the items of s as a mapping, in slice order.
func ycBuildMapSlice(s yaml.MapSlice, depth int) (*ycNode, error) {
	n := &ycNode{kind: ycMap}
	seen := make(map[string]bool, len(s))
	for _, item := range s {
		k := reflect.ValueOf(item.Key)
		if !k.IsValid() {
			return nil, fmt.Errorf("yaml: canonical encoding does not support nil yaml.MapSlice keys")
		}
		for k.Kind() == reflect.Interface && !k.IsNil() {
			k = k.Elem()
		}
		text, _, err := ycKeyText(k)
		if err != nil {
			return nil, err
		}
		if seen[text] {
			return nil, fmt.Errorf("yaml: duplicate yaml.MapSlice key %q", text)
		}
		seen[text] = true
		// MapSlice keys are written as strings, as YamlStrict reads them back:
		// key 0 is written "0", so re-encoding a decoded document gives the
		// same bytes.
		quoted, err := ycQuote(text)
		if err != nil {
			return nil, err
		}
		child, err := ycBuild(reflect.ValueOf(item.Value), depth+1)
		if err != nil {
			return nil, err
		}
		n.keys = append(n.keys, quoted)
		n.values = append(n.values, child)
	}
	return n, nil
}

type ycEntry struct {
	key    reflect.Value
	text   string // raw key text, used for sorting and for skip
	quoted string // key as written
}

// ycAddMapEntries appends the entries of map m to n in sorted key order,
// skipping keys listed in skip (names declared by an enclosing struct).
func ycAddMapEntries(n *ycNode, m reflect.Value, skip map[string]int, depth int) error {
	entries := make([]ycEntry, 0, m.Len())
	numeric := true
	iter := m.MapRange()
	for iter.Next() {
		k := iter.Key()
		for k.Kind() == reflect.Interface && !k.IsNil() {
			k = k.Elem()
		}
		text, isNum, err := ycKeyText(k)
		if err != nil {
			return err
		}
		quoted := text
		if k.Kind() == reflect.String || !isNum && k.Kind() != reflect.Bool {
			if quoted, err = ycQuote(text); err != nil {
				return err
			}
		}
		numeric = numeric && isNum
		entries = append(entries, ycEntry{key: iter.Key(), text: text, quoted: quoted})
	}
	sort.Slice(entries, func(i, j int) bool {
		if numeric {
			a, _ := strconv.ParseFloat(entries[i].text, 64)
			b, _ := strconv.ParseFloat(entries[j].text, 64)
			if a != b {
				return a < b
			}
		}
		return entries[i].text < entries[j].text
	})
	for _, e := range entries {
		if _, declared := skip[e.text]; declared {
			continue
		}
		child, err := ycBuild(m.MapIndex(e.key), depth+1)
		if err != nil {
			return err
		}
		n.keys = append(n.keys, e.quoted)
		n.values = append(n.values, child)
	}
	return nil
}

// ycKeyText returns the unquoted text of a scalar map key.
func ycKeyText(k reflect.Value) (string, bool, error) {
	if m, ok := marshalerOf(k, textMarshalerType); ok {
		b, err := m.Interface().(encoding.TextMarshaler).MarshalText()
		return string(b), false, err
	}
	switch k.Kind() {
	case reflect.String:
		return k.String(), false, nil
	case reflect.Bool:
		return strconv.FormatBool(k.Bool()), false, nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64:
		return ycNumberOrBool(k), true, nil
	}
	return "", false, fmt.Errorf("yaml: canonical encoding does not support map keys of type %s", k.Type())
}

func ycNumberOrBool(v reflect.Value) string {
	switch v.Kind() {
	case reflect.Bool:
		return strconv.FormatBool(v.Bool())
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(v.Int(), 10)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return strconv.FormatUint(v.Uint(), 10)
	}
	f := v.Float()
	switch {
	case math.IsInf(f, 1):
		return ".inf"
	case math.IsInf(f, -1):
		return "-.inf"
	case math.IsNaN(f):
		return ".nan"
	}
	bits := 64
	if v.Kind() == reflect.Float32 {
		bits = 32
	}
	s := strconv.FormatFloat(f, 'g', -1, bits)
	if !strings.ContainsAny(s, ".e") {
		s += ".0"
	}
	return s
}

func ycString(s string) (*ycNode, error) {
	if lines, header, ok := ycBlock(s); ok {
		return &ycNode{kind: ycScalar, text: header, lines: lines}, nil
	}
	q, err := ycQuote(s)
	if err != nil {
		return nil, err
	}
	return &ycNode{kind: ycScalar, text: q}, nil
}

var ycReserved = map[string]bool{
	"null": true, "true": true, "false": true, "yes": true, "no": true,
	"on": true, "off": true, "y": true, "n": true,
}

func ycPlainSafe(s string) bool {
	if s == "" || s[len(s)-1] == ' ' || ycReserved[strings.ToLower(s)] {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c == '_', c == '/':
		case i > 0 && (c >= '0' && c <= '9' || c == '-' || c == '.' || c == ' '):
		default:
			return false
		}
	}
	return true
}

// ycQuote returns s as a YAML scalar: plain when safe, double-quoted otherwise.
func ycQuote(s string) (string, error) {
	if ycPlainSafe(s) {
		return s, nil
	}
	if !utf8.ValidString(s) {
		return "", fmt.Errorf("yaml: canonical encoding requires valid UTF-8 strings, got %q", s)
	}
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\t':
			b.WriteString(`\t`)
		case '\r':
			b.WriteString(`\r`)
		case 0:
			b.WriteString(`\0`)
		default:
			switch {
			case r < 0x20 || r == 0x7f:
				fmt.Fprintf(&b, `\x%02X`, r)
			case r >= 0x80 && r <= 0x9f, r == 0x2028, r == 0x2029, r == 0xfeff:
				fmt.Fprintf(&b, `\u%04X`, r)
			default:
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String(), nil
}

// ycNeedsEscape reports whether double-quoting escapes r (see ycQuote).
func ycNeedsEscape(r rune) bool {
	return r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) || r == 0x2028 || r == 0x2029 || r == 0xfeff
}

// ycBlock returns the lines and header of s written as a literal block
// scalar, or ok=false when s has no line break or cannot be written as one.
func ycBlock(s string) (lines []string, header string, ok bool) {
	if !strings.Contains(s, "\n") || !utf8.ValidString(s) {
		return nil, "", false
	}
	for _, r := range s {
		if r != '\n' && ycNeedsEscape(r) {
			return nil, "", false
		}
	}
	body := strings.TrimRight(s, "\n")
	trailing := len(s) - len(body)
	lines = strings.Split(body, "\n")
	firstContent := ""
	for _, l := range lines {
		if strings.HasSuffix(l, " ") {
			return nil, "", false
		}
		if firstContent == "" && l != "" {
			firstContent = l
		}
	}
	if firstContent == "" {
		return nil, "", false
	}
	header = "|"
	if firstContent[0] == ' ' {
		header += "2"
	}
	switch trailing {
	case 0:
		header += "-"
	case 1:
	default:
		header += "+"
		for i := 1; i < trailing; i++ {
			lines = append(lines, "")
		}
	}
	return lines, header, true
}

func ycIsZero(v reflect.Value) bool {
	if (v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface) && v.IsNil() {
		return true
	}
	if v.CanInterface() {
		if z, ok := v.Interface().(interface{ IsZero() bool }); ok {
			return z.IsZero()
		}
	}
	return v.IsZero()
}

func ycIsEmpty(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.String, reflect.Slice, reflect.Map, reflect.Array:
		return v.Len() == 0
	case reflect.Pointer, reflect.Interface:
		return v.IsNil()
	case reflect.Struct:
		return ycIsZero(v)
	}
	return v.IsZero()
}

func ycIndent(b *bytes.Buffer, n int) {
	for i := 0; i < n; i++ {
		b.WriteByte(' ')
	}
}

// ycWriteValue writes a value that follows "key:" or "-" on the same line.
func ycWriteValue(b *bytes.Buffer, n *ycNode, indent int, inSeq bool) {
	switch {
	case n.kind == ycScalar:
		b.WriteByte(' ')
		ycWriteScalar(b, n, indent+2)
	case n.kind == ycSeq && len(n.items) == 0:
		b.WriteString(" []\n")
	case n.kind == ycMap && len(n.keys) == 0:
		b.WriteString(" {}\n")
	case inSeq:
		// "- " followed by the first line of the nested collection.
		b.WriteByte(' ')
		if n.kind == ycSeq {
			ycWriteSeq(b, n, indent+2, true)
		} else {
			ycWriteMap(b, n, indent+2, true)
		}
	default:
		b.WriteByte('\n')
		if n.kind == ycSeq {
			ycWriteSeq(b, n, indent+2, false)
		} else {
			ycWriteMap(b, n, indent+2, false)
		}
	}
}

// ycWriteScalar writes a scalar and its line break. A block scalar's lines are
// indented by contentIndent; its empty lines carry no spaces.
func ycWriteScalar(b *bytes.Buffer, n *ycNode, contentIndent int) {
	b.WriteString(n.text)
	b.WriteByte('\n')
	for _, l := range n.lines {
		if l != "" {
			ycIndent(b, contentIndent)
			b.WriteString(l)
		}
		b.WriteByte('\n')
	}
}

func ycWriteMap(b *bytes.Buffer, n *ycNode, indent int, continued bool) {
	for i, k := range n.keys {
		if i > 0 || !continued {
			ycIndent(b, indent)
		}
		b.WriteString(k)
		b.WriteByte(':')
		ycWriteValue(b, n.values[i], indent, false)
	}
}

func ycWriteSeq(b *bytes.Buffer, n *ycNode, indent int, continued bool) {
	for i, item := range n.items {
		if i > 0 || !continued {
			ycIndent(b, indent)
		}
		b.WriteByte('-')
		ycWriteValue(b, item, indent, true)
	}
}
