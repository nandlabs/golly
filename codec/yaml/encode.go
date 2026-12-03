package yaml

import (
	"bytes"
	"context"
	"encoding"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// The encoder turns a Go value into a tree of outNodes and writes that tree in
// one of two styles.
//
// The canonical style has fixed rules, so that equal values always give equal
// bytes:
//
//   - block style only, two-space indentation, sequences indented under their key;
//   - struct fields in declaration order, map keys sorted (numerically for numeric keys);
//   - empty collections as [] and {}, nil values as null;
//   - MapSlice is written as a mapping in slice order, MapItem as a one-entry
//     mapping; their keys are always written as strings (key 0 as "0"), matching
//     how strict decoding reads them;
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
//
// The default style differs as follows:
//
//   - sequences are not indented under their key, unless asked for;
//   - nil slices and maps are written as [] and {};
//   - map keys are sorted by their text;
//   - fields with the `flow` option are written as [...] and {...};
//   - strings are quoted only when they could be read as something else;
//   - time.Time and time.Duration values are not quoted;
//   - strings that are not valid UTF-8 are written as !!binary.

const encodeMaxDepth = 1000

// QuoteStyle is the kind of quotes put around strings that need them.
type QuoteStyle int

const (
	QuoteDouble QuoteStyle = iota // "..."
	// QuoteSingle writes '...', except for strings that need escape sequences.
	QuoteSingle
)

// EncodeOptions change how values are written. The zero value is what Marshal
// uses.
type EncodeOptions struct {
	// Canonical selects the canonical style: equal values give equal bytes, and
	// decoding the output strictly and encoding it again gives the same bytes.
	// It cannot be combined with other options.
	Canonical bool
	// Indent is the number of spaces, from 2 to 9, by which mappings and block
	// scalars are indented below their key. Zero means 2.
	Indent int
	// IndentSequences also indents sequences below their key.
	IndentSequences bool
	// DocumentStart writes "---" before every document.
	DocumentStart bool
	// Quote selects the quotes around strings that need them.
	Quote QuoteStyle
}

func (o EncodeOptions) check() error {
	if o.Canonical && o != (EncodeOptions{Canonical: true}) {
		return errors.New("yaml: canonical encoding cannot be combined with other encoding options")
	}
	if o.Indent != 0 && (o.Indent < 2 || o.Indent > 9) {
		return fmt.Errorf("yaml: indentation must be from 2 to 9, got %d", o.Indent)
	}
	if o.Quote != QuoteDouble && o.Quote != QuoteSingle {
		return fmt.Errorf("yaml: unknown quote style %d", o.Quote)
	}
	return nil
}

// Marshal returns v as a YAML document in the default style.
func Marshal(v any) ([]byte, error) { return Encode(v, EncodeOptions{}) }

// Encode returns v as a YAML document.
func Encode(v any, o EncodeOptions) ([]byte, error) {
	var b bytes.Buffer
	if err := encodeDocument(&b, v, o, o.DocumentStart); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// EncodeAll returns the elements of the slice or array v as a stream of
// documents.
func EncodeAll(v any, o EncodeOptions) ([]byte, error) {
	list := reflect.ValueOf(v)
	if list.Kind() != reflect.Slice && list.Kind() != reflect.Array {
		return nil, fmt.Errorf("yaml: EncodeAll needs a slice, got %T", v)
	}
	var b bytes.Buffer
	e := NewEncoder(&b, o)
	for i := range list.Len() {
		if err := e.Encode(list.Index(i).Interface()); err != nil {
			return nil, err
		}
	}
	return b.Bytes(), nil
}

// Encoder writes a stream of documents.
type Encoder struct {
	w     io.Writer
	o     EncodeOptions
	later bool
}

// NewEncoder returns an Encoder that writes to w.
func NewEncoder(w io.Writer, o EncodeOptions) *Encoder { return &Encoder{w: w, o: o} }

// Encode writes v as the next document, with "---" between documents. Nothing is
// written when v cannot be encoded.
func (e *Encoder) Encode(v any) error {
	var b bytes.Buffer
	if err := encodeDocument(&b, v, e.o, e.later || e.o.DocumentStart); err != nil {
		return err
	}
	e.later = true
	_, err := e.w.Write(b.Bytes())
	return err
}

func encodeDocument(b *bytes.Buffer, v any, o EncodeOptions, start bool) error {
	if err := o.check(); err != nil {
		return err
	}
	e := newEncoder(o)
	n, err := e.build(reflect.ValueOf(v), 0, false)
	if err != nil {
		return err
	}
	if start {
		b.WriteString("---\n")
	}
	e.write(b, n)
	return nil
}

// ---- output tree ----

// outNode is one element of the output. Scalars and keys are already quoted
// where needed.
type outNode struct {
	kind  nodeKind // scalarNode, seqNode or mapNode
	flow  bool     // a collection written on one line
	text  string   // scalar text; the header ("|2-") of a block scalar
	lines []string // lines of a block scalar
	tag   string   // tag of a collection, ending in a space
	keys  []string
	items []*outNode // elements, or the values of keys
}

func scalarOut(text string) *outNode { return &outNode{kind: scalarNode, text: text} }

type encoder struct {
	canonical bool
	quote     QuoteStyle
	indent    int
	seqIndent int // indentation of a sequence below its key
}

func newEncoder(o EncodeOptions) *encoder {
	e := &encoder{canonical: o.Canonical, quote: o.Quote, indent: 2}
	if o.Indent != 0 {
		e.indent = o.Indent
	}
	if o.Canonical || o.IndentSequences {
		e.seqIndent = e.indent
	}
	return e
}

var (
	marshalerType             = reflect.TypeFor[Marshaler]()
	marshalerContextType      = reflect.TypeFor[MarshalerContext]()
	bytesMarshalerType        = reflect.TypeFor[BytesMarshaler]()
	bytesMarshalerContextType = reflect.TypeFor[BytesMarshalerContext]()
	textMarshalerType         = reflect.TypeFor[encoding.TextMarshaler]()
)

// marshalerOf returns the value through which v implements the marshaling
// interface t. Methods of the pointer type count in the canonical style, when v
// is addressable.
func (e *encoder) marshalerOf(v reflect.Value, t reflect.Type) (reflect.Value, bool) {
	if v.Type().PkgPath() == "" && v.Kind() != reflect.Pointer && v.Kind() != reflect.Interface && v.Kind() != reflect.Struct {
		return reflect.Value{}, false // an unnamed type has no methods
	}
	if !v.CanInterface() {
		return reflect.Value{}, false
	}
	if v.Type().Implements(t) {
		if (v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface) && v.IsNil() {
			return reflect.Value{}, false
		}
		return v, true
	}
	if e.canonical && v.CanAddr() && v.Addr().Type().Implements(t) {
		return v.Addr(), true
	}
	return reflect.Value{}, false
}

// build returns the output for v. flow says that it goes inside [] or {}.
func (e *encoder) build(v reflect.Value, depth int, flow bool) (*outNode, error) {
	if depth > encodeMaxDepth {
		return nil, fmt.Errorf("yaml: value nested more than %d levels deep (does it contain itself?)", encodeMaxDepth)
	}
	if !v.IsValid() {
		return scalarOut("null"), nil
	}
	t := v.Type()
	switch {
	case isMapSliceType(t):
		if v.IsNil() && e.canonical {
			return scalarOut("null"), nil
		}
		return e.buildMapSlice(v, depth, flow)
	case isMapItemType(t):
		return e.buildMapItem(v, depth, flow)
	}
	if n, done, err := e.buildMarshaler(v, depth, flow); done || err != nil {
		return n, err
	}
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if v.IsNil() {
			return scalarOut("null"), nil
		}
		return e.build(v.Elem(), depth+1, flow)
	case reflect.String:
		return e.stringNode(v.String(), flow)
	case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64:
		return scalarOut(e.formatNumberOrBool(v)), nil
	case reflect.Slice:
		if v.IsNil() && e.canonical {
			return scalarOut("null"), nil
		}
		fallthrough
	case reflect.Array:
		n := &outNode{kind: seqNode, flow: flow, items: make([]*outNode, v.Len())}
		for i := range n.items {
			item, err := e.build(v.Index(i), depth+1, flow)
			if err != nil {
				return nil, err
			}
			n.items[i] = item
		}
		return n, nil
	case reflect.Map:
		if v.IsNil() && e.canonical {
			return scalarOut("null"), nil
		}
		n := &outNode{kind: mapNode, flow: flow}
		if err := e.addMapEntries(n, v, nil, depth); err != nil {
			return nil, err
		}
		return n, nil
	case reflect.Struct:
		return e.buildStruct(v, depth, flow)
	}
	return nil, fmt.Errorf("yaml: cannot encode a value of type %s", t)
}

// buildMarshaler handles the types that say themselves how they are written.
func (e *encoder) buildMarshaler(v reflect.Value, depth int, flow bool) (n *outNode, done bool, err error) {
	if v.Type() == durationType {
		s := time.Duration(v.Int()).String()
		if e.canonical {
			n, err = e.stringNode(s, flow)
			return n, true, err
		}
		return scalarOut(s), true, nil
	}
	var value any
	if m, ok := e.marshalerOf(v, marshalerContextType); ok {
		value, err = m.Interface().(MarshalerContext).MarshalYAML(context.Background())
	} else if m, ok := e.marshalerOf(v, marshalerType); ok {
		value, err = m.Interface().(Marshaler).MarshalYAML()
	} else {
		return e.buildTextMarshaler(v, depth, flow)
	}
	if err == nil {
		n, err = e.build(reflect.ValueOf(value), depth+1, flow)
	}
	return n, true, err
}

func (e *encoder) buildTextMarshaler(v reflect.Value, depth int, flow bool) (n *outNode, done bool, err error) {
	var text []byte
	if m, ok := e.marshalerOf(v, bytesMarshalerContextType); ok {
		text, err = m.Interface().(BytesMarshalerContext).MarshalYAML(context.Background())
	} else if m, ok := e.marshalerOf(v, bytesMarshalerType); ok {
		text, err = m.Interface().(BytesMarshaler).MarshalYAML()
	} else if m, ok := e.marshalerOf(v, textMarshalerType); ok {
		if t, isTime := v.Interface().(time.Time); isTime && !e.canonical {
			return scalarOut(t.Format(time.RFC3339Nano)), true, nil
		}
		if text, err = m.Interface().(encoding.TextMarshaler).MarshalText(); err != nil {
			return nil, true, err
		}
		n, err = e.stringNode(string(text), flow)
		return n, true, err
	} else {
		return nil, false, nil
	}
	if err == nil {
		n, err = e.buildYAML(text, depth, flow)
	}
	return n, true, err
}

// buildYAML adopts YAML text returned by a MarshalYAML method. The default style
// keeps its key order and scalars, the canonical style only its meaning.
func (e *encoder) buildYAML(text []byte, depth int, flow bool) (*outNode, error) {
	if e.canonical {
		var v any
		if err := Unmarshal(text, &v); err != nil {
			return nil, err
		}
		return e.build(reflect.ValueOf(v), depth+1, flow)
	}
	s, err := decodeText(text)
	if err != nil {
		return nil, err
	}
	p := newParser(s, 0)
	doc, err := p.next()
	if err != nil {
		return nil, err
	}
	if doc == nil {
		return scalarOut("null"), nil
	}
	d := newDecoder(p, doc, DecodeOptions{})
	n, ok := d.outNode(e, doc.root, flow, flow)
	if !ok {
		return nil, errors.Join(d.errs...)
	}
	return n, nil
}

func (e *encoder) buildStruct(v reflect.Value, depth int, flow bool) (*outNode, error) {
	info, err := structFields(v.Type())
	if err != nil {
		return nil, err
	}
	n := &outNode{kind: mapNode, flow: flow}
	mapIdx := 0
	addInlineMaps := func(upTo int) error {
		for ; mapIdx < len(info.inlineMaps) && info.inlineMaps[mapIdx].pos <= upTo; mapIdx++ {
			mv, ok := fieldByIndex(v, info.inlineMaps[mapIdx].index)
			if ok && mv.Kind() == reflect.Pointer {
				mv = mv.Elem()
			}
			if !ok || !mv.IsValid() || mv.IsNil() {
				continue
			}
			if err := e.addMapEntries(n, mv, info.byName, depth); err != nil {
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
		if f.omitZero && isZero(fv) || f.omitEmpty && e.isEmpty(fv) {
			continue
		}
		child, err := e.build(fv, depth+1, flow || f.flow && !e.canonical)
		if err != nil {
			return nil, err
		}
		key, err := e.keyText(f.name, flow)
		if err != nil {
			return nil, err
		}
		n.keys = append(n.keys, key)
		n.items = append(n.items, child)
	}
	if err := addInlineMaps(len(info.fields)); err != nil {
		return nil, err
	}
	return n, nil
}

func (e *encoder) buildMapItem(v reflect.Value, depth int, flow bool) (*outNode, error) {
	n := &outNode{kind: mapNode, flow: flow}
	if err := e.addItem(n, v, map[string]bool{}, depth); err != nil {
		return nil, err
	}
	return n, nil
}

// buildMapSlice writes the items of v as a mapping, in slice order.
func (e *encoder) buildMapSlice(v reflect.Value, depth int, flow bool) (*outNode, error) {
	n := &outNode{kind: mapNode, flow: flow}
	seen := make(map[string]bool, v.Len())
	for i := range v.Len() {
		if err := e.addItem(n, v.Index(i), seen, depth); err != nil {
			return nil, err
		}
	}
	return n, nil
}

func (e *encoder) addItem(n *outNode, item reflect.Value, seen map[string]bool, depth int) error {
	k := item.Field(0).Elem()
	if !k.IsValid() && e.canonical {
		return errors.New("yaml: canonical encoding does not support nil MapSlice keys")
	}
	key, err := e.mapKey(k, n.flow)
	if err != nil {
		return err
	}
	if e.canonical {
		// Always a string, as strict decoding reads it back: key 0 is written
		// "0", so encoding a decoded document again gives the same bytes.
		if key.quoted, err = e.keyText(key.text, n.flow); err != nil {
			return err
		}
	}
	if seen[key.quoted] {
		return fmt.Errorf("yaml: duplicate MapSlice key %q", key.text)
	}
	seen[key.quoted] = true
	child, err := e.build(item.Field(1).Elem(), depth+1, n.flow)
	if err != nil {
		return err
	}
	n.keys = append(n.keys, key.quoted)
	n.items = append(n.items, child)
	return nil
}

type mapKey struct {
	value   reflect.Value
	text    string // used for sorting and to find declared names
	quoted  string // as written
	numeric bool
}

// addMapEntries appends the entries of map m to n in sorted key order, leaving
// out keys listed in skip (names declared by an enclosing struct).
func (e *encoder) addMapEntries(n *outNode, m reflect.Value, skip map[string]int, depth int) error {
	keys := make([]mapKey, 0, m.Len())
	numeric := e.canonical
	for it := m.MapRange(); it.Next(); {
		key, err := e.mapKey(it.Key(), n.flow)
		if err != nil {
			return err
		}
		key.value = it.Key()
		numeric = numeric && key.numeric
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if numeric {
			a, _ := strconv.ParseFloat(keys[i].text, 64)
			b, _ := strconv.ParseFloat(keys[j].text, 64)
			if a != b {
				return a < b
			}
		}
		if keys[i].text != keys[j].text {
			return keys[i].text < keys[j].text
		}
		return keys[i].quoted < keys[j].quoted
	})
	for i, key := range keys {
		if _, declared := skip[key.text]; declared {
			continue
		}
		if i > 0 && keys[i-1].quoted == key.quoted {
			return fmt.Errorf("yaml: two keys of %s are both written as %s", m.Type(), key.quoted)
		}
		child, err := e.build(m.MapIndex(key.value), depth+1, n.flow)
		if err != nil {
			return err
		}
		n.keys = append(n.keys, key.quoted)
		n.items = append(n.items, child)
	}
	return nil
}

// mapKey returns the text of a scalar map key.
func (e *encoder) mapKey(k reflect.Value, flow bool) (mapKey, error) {
	for k.Kind() == reflect.Interface && !k.IsNil() {
		k = k.Elem()
	}
	if !k.IsValid() || k.Kind() == reflect.Interface {
		if e.canonical {
			return mapKey{}, errors.New("yaml: canonical encoding does not support nil map keys")
		}
		return mapKey{text: "null", quoted: "null"}, nil
	}
	if !e.canonical {
		switch v := k.Interface().(type) {
		case time.Duration:
			return mapKey{text: v.String(), quoted: v.String()}, nil
		case time.Time:
			s := v.Format(time.RFC3339Nano)
			return mapKey{text: s, quoted: s}, nil
		}
	}
	if m, ok := e.marshalerOf(k, textMarshalerType); ok {
		b, err := m.Interface().(encoding.TextMarshaler).MarshalText()
		if err != nil {
			return mapKey{}, err
		}
		quoted, err := e.keyText(string(b), flow)
		return mapKey{text: string(b), quoted: quoted}, err
	}
	switch k.Kind() {
	case reflect.String:
		quoted, err := e.keyText(k.String(), flow)
		return mapKey{text: k.String(), quoted: quoted}, err
	case reflect.Bool:
		s := strconv.FormatBool(k.Bool())
		return mapKey{text: s, quoted: s}, nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64:
		s := e.formatNumberOrBool(k)
		return mapKey{text: s, quoted: s, numeric: true}, nil
	}
	return mapKey{}, fmt.Errorf("yaml: cannot encode a map key of type %s", k.Type())
}

func (e *encoder) formatNumberOrBool(v reflect.Value) string {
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
	if mantissa, exponent, ok := strings.Cut(s, "e"); ok && !e.canonical && !strings.Contains(mantissa, ".") {
		return mantissa + ".0e" + exponent // 1e+21 is text to this and many other readers
	}
	return s
}

// ---- strings ----

// stringNode returns s as a value.
func (e *encoder) stringNode(s string, flow bool) (*outNode, error) {
	if !flow && strings.IndexByte(s, '\n') >= 0 {
		if lines, header, ok := e.block(s); ok {
			return &outNode{kind: scalarNode, text: header, lines: lines}, nil
		}
	}
	text, err := e.stringText(s, flow, false)
	if err != nil {
		return nil, err
	}
	return scalarOut(text), nil
}

// keyText returns s as a mapping key, always on one line.
func (e *encoder) keyText(s string, flow bool) (string, error) { return e.stringText(s, flow, true) }

func (e *encoder) stringText(s string, flow, key bool) (string, error) {
	if e.canonical {
		return canonicalText(s)
	}
	if !utf8.ValidString(s) {
		return binaryText(s), nil
	}
	if !needsQuotes(s, flow) && strings.IndexByte(s, '\n') < 0 && (!key || s != "<<") {
		return s, nil
	}
	if e.quote == QuoteSingle && !needsEscape(s) {
		return "'" + strings.ReplaceAll(s, "'", "''") + "'", nil
	}
	return strconv.Quote(s), nil
}

// needsQuotes reports whether the default style quotes a string. Besides what
// must be quoted to keep its meaning this covers what golly has always quoted.
func needsQuotes(s string, flow bool) bool {
	if s == "" {
		return true
	}
	switch first := s[0]; first {
	case '*', '&', '[', ']', '{', '}', ',', '!', '|', '>', '%', '\'', '"', '@', '`', ' ':
		return true
	case '-', '?':
		if len(s) == 1 || s[1] == '\t' || first == '?' && s[1] == ' ' {
			return true
		}
	case '+', '.', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		if looksLikeNumber(s) || looksLikeTime(s) {
			return true
		}
	}
	switch s[len(s)-1] {
	case ':', ' ':
		return true
	}
	if strings.Trim(s, "\t") != s && strings.IndexByte(s, '\n') < 0 {
		return true
	}
	if s[0] == '-' && looksLikeNumber(s) || isReservedWord(s) || atLineStart(s) {
		return true
	}
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '#', '\\':
			return true
		case ':', '-':
			if i+1 < len(s) && (s[i+1] == ' ' || s[i+1] == '\t' && c == ':') {
				return true
			}
			if flow && c == ':' && (i+1 == len(s) || s[i+1] != '/') {
				return true
			}
		case '[', ']', '{', '}', ',', '\'', '"':
			if flow {
				return true
			}
		case '\n', '\t':
		default:
			if c < 0x20 || c == 0x7f {
				return true
			}
		}
	}
	return false
}

func isReservedWord(s string) bool {
	if len(s) > 5 {
		return false
	}
	if _, word := yamlWord(s); word {
		return true
	}
	_, isString := resolvePlain(s).(string)
	return !isString
}

func looksLikeNumber(s string) bool {
	if resolveNumber(s) != nil {
		return true
	}
	// Numbers that are too large are strings here, but perhaps not elsewhere.
	digits := strings.TrimLeft(s, "+-")
	if len(digits) < 16 && !strings.Contains(digits, "e") || len(s)-len(digits) > 1 {
		return false
	}
	if strings.Count(digits, ".") == 1 {
		_, err := strconv.ParseFloat(digits, 64)
		return errors.Is(err, strconv.ErrRange)
	}
	_, err := strconv.ParseUint(digits, 0, 64)
	return err == nil || errors.Is(err, strconv.ErrRange)
}

func looksLikeTime(s string) bool {
	if len(s) > len("2006-01-02T15:04:05.999999999+07:00") {
		return false
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02t15:04:05.999999999Z07:00", time.DateTime, time.DateOnly, "15:4"} {
		if _, err := time.Parse(layout, s); err == nil {
			return true
		}
	}
	return false
}

// needsEscape reports whether s can only be written between double quotes.
func needsEscape(s string) bool {
	for _, r := range s {
		if needsEscapeRune(r) {
			return true
		}
	}
	return false
}

// needsEscapeRune reports whether the canonical style escapes r.
func needsEscapeRune(r rune) bool {
	return r < 0x20 || r >= 0x7f && r <= 0x9f || r == 0x2028 || r == 0x2029 || r == 0xfeff
}

// block returns the lines and header of s as a literal block scalar, or false
// when it has to be quoted.
func (e *encoder) block(s string) (lines []string, header string, ok bool) {
	if !utf8.ValidString(s) {
		return nil, "", false
	}
	body := strings.TrimRight(s, "\n")
	if body == "" {
		return nil, "", false
	}
	if e.canonical {
		for _, r := range s {
			if r != '\n' && needsEscapeRune(r) {
				return nil, "", false
			}
		}
	} else if needsQuotes(s, false) || strings.TrimLeft(s, "\n")[0] == ' ' {
		return nil, "", false
	}
	lines = strings.Split(body, "\n")
	header = "|"
	if e.canonical {
		for _, l := range lines {
			if strings.HasSuffix(l, " ") {
				return nil, "", false
			}
		}
		if strings.TrimLeft(s, "\n")[0] == ' ' {
			header += "2"
		}
	}
	switch trailing := len(s) - len(body); trailing {
	case 0:
		header += "-"
	case 1:
	default:
		header += "+"
		for range trailing - 1 {
			lines = append(lines, "")
		}
	}
	return lines, header, true
}

// ---- canonical strings ----

var canonicalReserved = map[string]bool{
	"null": true, "true": true, "false": true, "yes": true, "no": true,
	"on": true, "off": true, "y": true, "n": true,
}

func canonicalPlain(s string) bool {
	if s == "" || s[len(s)-1] == ' ' || len(s) <= 5 && canonicalReserved[strings.ToLower(s)] {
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

// canonicalText returns s plain when that is safe, double-quoted otherwise.
func canonicalText(s string) (string, error) {
	if canonicalPlain(s) {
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
			case !needsEscapeRune(r):
				b.WriteRune(r)
			case r < 0x80:
				fmt.Fprintf(&b, `\x%02X`, r)
			default:
				fmt.Fprintf(&b, `\u%04X`, r)
			}
		}
	}
	b.WriteByte('"')
	return b.String(), nil
}

// ---- omitted fields ----

func isZero(v reflect.Value) bool {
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

// isEmpty reports whether `omitempty` leaves v out.
func (e *encoder) isEmpty(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		return v.IsNil()
	}
	if e.canonical {
		switch v.Kind() {
		case reflect.String, reflect.Slice, reflect.Map, reflect.Array:
			return v.Len() == 0
		case reflect.Struct:
			return isZero(v)
		}
		return v.IsZero()
	}
	if v.CanInterface() {
		if z, ok := v.Interface().(interface{ IsZero() bool }); ok {
			return z.IsZero()
		}
	}
	switch v.Kind() {
	case reflect.Slice, reflect.Map:
		return v.Len() == 0
	case reflect.Array:
		return false
	case reflect.Struct:
		for i := range v.NumField() {
			f := v.Field(i)
			if !v.Type().Field(i).IsExported() {
				if !f.IsZero() {
					return false
				}
			} else if !e.isEmpty(f) {
				return false
			}
		}
		return true
	}
	return v.IsZero()
}

// ---- writing ----

func (e *encoder) write(b *bytes.Buffer, n *outNode) {
	switch {
	case n.kind == scalarNode:
		e.writeScalar(b, n, e.indent, true)
	case n.oneLine():
		writeFlow(b, n)
		b.WriteByte('\n')
	default:
		if n.tag != "" {
			b.WriteString(strings.TrimSuffix(n.tag, " "))
			b.WriteByte('\n')
		}
		e.writeCollection(b, n, 0, false)
	}
}

// oneLine reports whether a collection is written as [...] or {...}.
func (n *outNode) oneLine() bool { return n.flow || len(n.items) == 0 }

func indentBy(b *bytes.Buffer, n int) {
	const spaces = "                                "
	for ; n > len(spaces); n -= len(spaces) {
		b.WriteString(spaces)
	}
	b.WriteString(spaces[:n])
}

// writeCollection writes a block collection at column indent. continued says
// that the position is there already.
func (e *encoder) writeCollection(b *bytes.Buffer, n *outNode, indent int, continued bool) {
	for i, item := range n.items {
		if i > 0 || !continued {
			indentBy(b, indent)
		}
		if n.kind == mapNode {
			b.WriteString(n.keys[i])
			b.WriteByte(':')
		} else {
			b.WriteByte('-')
		}
		e.writeValue(b, item, indent, n.kind == seqNode)
	}
}

// writeValue writes a value that follows "key:" or "-" on the same line.
func (e *encoder) writeValue(b *bytes.Buffer, n *outNode, indent int, inSeq bool) {
	step := e.indent
	if inSeq {
		step = 2
	} else if n.kind == seqNode {
		step = e.seqIndent
	}
	switch {
	case n.kind == scalarNode:
		b.WriteByte(' ')
		e.writeScalar(b, n, indent+step, !inSeq)
	case n.oneLine():
		b.WriteByte(' ')
		writeFlow(b, n)
		b.WriteByte('\n')
	case inSeq && n.tag == "":
		// "- " followed by the first line of the nested collection.
		b.WriteByte(' ')
		e.writeCollection(b, n, indent+step, true)
	default:
		if n.tag != "" {
			b.WriteByte(' ')
			b.WriteString(strings.TrimSuffix(n.tag, " "))
		}
		b.WriteByte('\n')
		e.writeCollection(b, n, indent+step, false)
	}
}

// writeScalar writes a scalar and its line break. The lines of a block scalar
// are indented by indent. Blank lines carry no spaces, except that the default
// style has always indented those inside a mapping value.
func (e *encoder) writeScalar(b *bytes.Buffer, n *outNode, indent int, inMap bool) {
	b.WriteString(n.text)
	b.WriteByte('\n')
	for i, l := range n.lines {
		if l != "" || inMap && !e.canonical && i < len(n.lines)-1 {
			indentBy(b, indent)
			b.WriteString(l)
		}
		b.WriteByte('\n')
	}
}

// writeFlow writes a node on the current line.
func writeFlow(b *bytes.Buffer, n *outNode) {
	if n.kind == scalarNode {
		b.WriteString(n.text)
		return
	}
	b.WriteString(n.tag)
	brackets := "[]"
	if n.kind == mapNode {
		brackets = "{}"
	}
	b.WriteByte(brackets[0])
	for i, item := range n.items {
		if i > 0 {
			b.WriteString(", ")
		}
		if n.kind == mapNode {
			b.WriteString(n.keys[i])
			b.WriteString(": ")
		}
		writeFlow(b, item)
	}
	b.WriteByte(brackets[1])
}
