package yaml

import (
	"context"
	"encoding"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	maxErrors = 100
	// The expansion budget when DecodeOptions.MaxExpansion is zero: a fixed part
	// and a part for each byte of the document.
	expansionBase    = 100_000
	expansionPerByte = 10
)

// DecodeOptions change how documents are decoded. The zero value is what
// Unmarshal uses.
type DecodeOptions struct {
	// Strict reports mapping keys that the target struct does not declare, and
	// keeps the source text of plain scalars decoded into strings: 007 stays
	// "007". Mappings inside a MapSlice become MapSlices with string keys. All
	// errors are reported, not only the first, and the target is changed only
	// when there is none.
	Strict bool
	// StrictSyntax rejects anchors, aliases, merge keys and tags. Decode then
	// also rejects input with more than one document.
	StrictSyntax bool
	// MaxDepth limits how deep collections may be nested. Zero means 1,000.
	MaxDepth int
	// MaxExpansion limits how many nodes merge keys and aliases may add in
	// total where they have to be written out. Zero means a limit that grows
	// with the size of the document.
	MaxExpansion int
}

// Unmarshal decodes the first document of data into the value v points to. Empty
// input leaves it unchanged.
func Unmarshal(data []byte, v any) error {
	err := Decode(data, v, DecodeOptions{})
	if err == io.EOF {
		return nil
	}
	return err
}

// Decode decodes the first document of data into the value v points to. It
// returns io.EOF when there is no document. Later documents are only checked
// for syntax errors.
func Decode(data []byte, v any, o DecodeOptions) error {
	target, err := targetOf(v)
	if err != nil {
		return err
	}
	text, err := decodeText(data)
	if err != nil {
		return err
	}
	p := newParser(text, o.MaxDepth)
	first, err := p.next()
	if err != nil {
		return err
	}
	if first == nil {
		return io.EOF
	}
	for doc := first; doc != nil; {
		if doc, err = p.next(); err != nil {
			return err
		}
		if doc != nil && o.StrictSyntax {
			return p.errorAt(doc.off, "multi-document streams are not allowed")
		}
	}
	return decodeDocument(p, first, target, o)
}

// DecodeAll decodes every document of data into the slice v points to. The slice
// is replaced, and changed only when there is no error.
func DecodeAll(data []byte, v any, o DecodeOptions) error {
	target, err := targetOf(v)
	if err != nil {
		return err
	}
	if target.Kind() != reflect.Slice {
		return fmt.Errorf("yaml: DecodeAll needs a pointer to a slice, got %T", v)
	}
	text, err := decodeText(data)
	if err != nil {
		return err
	}
	p := newParser(text, o.MaxDepth)
	all := reflect.MakeSlice(target.Type(), 0, 0)
	for {
		doc, err := p.next()
		if err != nil {
			return err
		}
		if doc == nil {
			target.Set(all)
			return nil
		}
		item := reflect.New(target.Type().Elem()).Elem()
		if err := decodeDocument(p, doc, item, o); err != nil {
			return err
		}
		all = reflect.Append(all, item)
	}
}

// Decoder reads a stream of documents.
type Decoder struct {
	r    io.Reader
	o    DecodeOptions
	p    *parser
	done error
}

// NewDecoder returns a Decoder that reads from r. The input is read completely
// on the first call of Decode, but each document is parsed only when asked for.
func NewDecoder(r io.Reader, o DecodeOptions) *Decoder {
	return &Decoder{r: r, o: o}
}

// Decode decodes the next document into the value v points to. It returns io.EOF
// after the last document. After a value of the wrong type the next call goes on
// with the next document; a syntax error ends the stream.
func (d *Decoder) Decode(v any) error {
	if d.done != nil {
		return d.done
	}
	target, err := targetOf(v)
	if err != nil {
		return err
	}
	if d.p == nil {
		data, readErr := io.ReadAll(d.r)
		if readErr != nil {
			d.done = readErr
			return readErr
		}
		text, textErr := decodeText(data)
		if textErr != nil {
			d.done = textErr
			return textErr
		}
		d.p = newParser(text, d.o.MaxDepth)
	}
	doc, err := d.p.next()
	if err == nil && doc == nil {
		err = io.EOF
	}
	if err != nil {
		d.done = err
		return err
	}
	return decodeDocument(d.p, doc, target, d.o)
}

func targetOf(v any) (reflect.Value, error) {
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		return reflect.Value{}, fmt.Errorf("yaml: decoding needs a non-nil pointer, got %T", v)
	}
	return rv.Elem(), nil
}

func decodeDocument(p *parser, doc *document, target reflect.Value, o DecodeOptions) error {
	d := newDecoder(p, doc, o)
	if o.StrictSyntax {
		d.checkSyntax(doc.root)
		if len(d.errs) > 0 {
			return errors.Join(d.errs...)
		}
	}
	// Decoded aside when the target must only change on success.
	v, aside := target, target.Kind() == reflect.Pointer || o.Strict
	if target.Kind() == reflect.Pointer {
		v = reflect.New(target.Type()).Elem()
	} else if o.Strict {
		v = reflect.New(target.Type()).Elem()
		v.Set(target)
	}
	d.decode(doc.root, v)
	switch len(d.errs) {
	case 0:
		if aside {
			target.Set(v)
		}
		return nil
	case 1:
		if !o.Strict {
			return d.errs[0]
		}
	}
	return errors.Join(d.errs...)
}

// decoder decodes one document.
type decoder struct {
	src    *source
	strict bool
	errs   []error
	stop   bool // no further errors are wanted
	path   []pathStep
	budget int

	// depth counts nested values. It can exceed the depth of the document where
	// anchors refer to other anchors.
	depth, maxDepth int

	// via is the innermost alias being followed. A problem with the node it
	// refers to is reported at the alias.
	via *node

	// issued holds errors given to an UnmarshalYAML method, which may return them.
	issued []*Error

	// memo holds the values decoded from anchored nodes, so that each is decoded
	// once per type however often it is used.
	memo map[memoKey]reflect.Value
	// active holds the anchored nodes being decoded, to find ones that contain
	// themselves.
	active map[*node]bool
	merged map[*node]*entries
}

type memoKey struct {
	n *node
	t reflect.Type
}

type pathStep struct {
	key   string
	index int // -1 for a mapping key
}

func (d *decoder) fail(n *node, format string, args ...any) {
	d.failWith(n, nil, format, args...)
}

func (d *decoder) failWith(n *node, cause error, format string, args ...any) {
	if d.stop {
		return
	}
	if d.via != nil && d.via.target == n {
		n = d.via
	}
	e := d.src.errorAt(n.off, format, args...)
	e.Path = d.pathText()
	e.Err = cause
	d.addError(e)
}

func (d *decoder) addError(err error) {
	if d.stop {
		return
	}
	d.errs = append(d.errs, err)
	d.stop = !d.strict || len(d.errs) >= maxErrors
}

func (d *decoder) pathText() string {
	var b strings.Builder
	b.WriteByte('$')
	for _, s := range d.path {
		switch {
		case s.index >= 0:
			b.WriteString("[" + strconv.Itoa(s.index) + "]")
		case isPathName(s.key):
			b.WriteString("." + s.key)
		default:
			b.WriteString("[" + strconv.Quote(s.key) + "]")
		}
	}
	return b.String()
}

func isPathName(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && c != '_' && c != '-' {
			return false
		}
	}
	return s != ""
}

func newDecoder(p *parser, doc *document, o DecodeOptions) *decoder {
	d := &decoder{src: &p.source, strict: o.Strict, budget: o.MaxExpansion, maxDepth: p.maxDepth}
	if d.budget <= 0 {
		d.budget = expansionBase + expansionPerByte*(doc.end-doc.off)
	}
	return d
}

// enter counts one more level of nesting. Every call is followed by leave.
func (d *decoder) enter(n *node) bool {
	d.depth++
	if d.depth > d.maxDepth {
		d.fail(n, "nested more than %d levels deep", d.maxDepth)
		d.stop = true
	}
	return !d.stop
}

func (d *decoder) leave() { d.depth-- }

func (d *decoder) pushKey(key string) { d.path = append(d.path, pathStep{key, -1}) }
func (d *decoder) pushIndex(i int)    { d.path = append(d.path, pathStep{index: i}) }
func (d *decoder) pop()               { d.path = d.path[:len(d.path)-1] }

// checkSyntax enforces StrictSyntax.
func (d *decoder) checkSyntax(n *node) {
	if n.anchor != "" {
		d.fail(n, "anchors are not allowed")
	}
	if n.tag != "" {
		d.fail(n, "tags are not allowed")
	}
	switch n.kind {
	case aliasNode:
		d.fail(n, "aliases are not allowed")
	case seqNode:
		for i, item := range n.items {
			d.pushIndex(i)
			d.checkSyntax(item)
			d.pop()
		}
	case mapNode:
		for i := 0; i < len(n.items); i += 2 {
			key := n.items[i]
			if isMergeKey(key) {
				d.fail(key, "merge keys are not allowed")
				d.checkSyntax(n.items[i+1])
				continue
			}
			d.checkSyntax(key)
			d.pushKey(key.value)
			d.checkSyntax(n.items[i+1])
			d.pop()
		}
	}
}

// ---- anchors, aliases and merge keys ----

// enterAnchor marks an anchored node as being decoded. It returns false, after
// reporting it, when that is the case already.
func (d *decoder) enterAnchor(n, at *node) bool {
	if d.active[n] {
		d.fail(at, "anchor %q contains itself", n.anchor)
		return false
	}
	if d.active == nil {
		d.active = map[*node]bool{}
	}
	d.active[n] = true
	return true
}

// decode decodes n into v, which must be settable.
func (d *decoder) decode(n *node, v reflect.Value) {
	defer d.leave()
	if !d.enter(n) {
		return
	}
	target := targetNode(n)
	if n.kind == aliasNode {
		outer := d.via
		d.via = n
		defer func() { d.via = outer }()
	}
	if target.anchor == "" || isNull(target) {
		d.decodeNode(target, v)
		return
	}
	// A struct or pointer that holds values already is decoded over them, so its
	// result cannot be shared.
	shared := true
	switch v.Kind() {
	case reflect.Interface:
	case reflect.Struct, reflect.Pointer, reflect.Array:
		shared = v.IsZero()
	default:
		shared = decodeSpecial(v.Type()) == byKind || v.IsZero()
	}
	key := memoKey{target, v.Type()}
	if shared {
		if known, ok := d.memo[key]; ok {
			v.Set(known)
			return
		}
	}
	if !d.enterAnchor(target, n) {
		return
	}
	d.decodeNode(target, v)
	delete(d.active, target)
	if shared {
		if d.memo == nil {
			d.memo = map[memoKey]reflect.Value{}
		}
		known := reflect.New(v.Type()).Elem()
		known.Set(v)
		d.memo[key] = known
	}
}

func isMergeKey(n *node) bool {
	return n.kind == scalarNode && n.style == plainStyle && n.value == "<<" && (n.tag == "" || n.tag == tagMerge)
}

// entries are the entries of a mapping with its merge keys replaced by what they
// bring in.
type entries struct {
	items    []*node // alternating keys and values
	isMerged []bool  // for each entry, whether it comes from a merge; nil for none
}

// merged reports whether the i-th entry comes from a merge.
func (e *entries) merged(i int) bool { return i < len(e.isMerged) && e.isMerged[i] }

// entriesOf returns the entries of a mapping. A key written in the mapping wins
// over a merged one, and a mapping merged earlier over a later one.
func (d *decoder) entriesOf(m *node) (*entries, bool) {
	merge := false
	for i := 0; i < len(m.items); i += 2 {
		if isMergeKey(m.items[i]) {
			merge = true
			break
		}
	}
	if !merge {
		return &entries{items: m.items}, true
	}
	if known, ok := d.merged[m]; ok {
		return known, known != nil
	}
	if d.merged == nil {
		d.merged = map[*node]*entries{}
	}
	d.merged[m] = nil // in case of an error
	out := &entries{}
	seen := map[string]bool{}
	for i := 0; i < len(m.items); i += 2 {
		if k := scalarOf(m.items[i]); k != nil && !isMergeKey(m.items[i]) {
			seen[keyID(k)] = true
		}
	}
	for i := 0; i < len(m.items); i += 2 {
		if !isMergeKey(m.items[i]) {
			out.items = append(out.items, m.items[i], m.items[i+1])
			out.isMerged = append(out.isMerged, false)
			continue
		}
		sources := []*node{m.items[i+1]}
		if from := targetNode(sources[0]); from.kind == seqNode {
			sources = from.items
		}
		for _, src := range sources {
			if !d.mergeFrom(src, out, seen) {
				return nil, false
			}
		}
	}
	d.merged[m] = out
	return out, true
}

func (d *decoder) mergeFrom(src *node, out *entries, seen map[string]bool) bool {
	from := targetNode(src)
	if from.kind != mapNode {
		d.fail(src, "a merge key needs a mapping or a sequence of mappings")
		return false
	}
	if from.anchor != "" {
		if !d.enterAnchor(from, src) {
			return false
		}
		defer delete(d.active, from)
	}
	defer d.leave()
	if !d.enter(src) {
		return false
	}
	entries, ok := d.entriesOf(from)
	if !ok || !d.spend(len(entries.items)/2, src) {
		return false
	}
	for i := 0; i < len(entries.items); i += 2 {
		if k := scalarOf(entries.items[i]); k != nil {
			id := keyID(k)
			if seen[id] {
				continue
			}
			seen[id] = true
		}
		out.items = append(out.items, entries.items[i], entries.items[i+1])
		out.isMerged = append(out.isMerged, true)
	}
	return true
}

// spend takes n nodes from the expansion budget.
func (d *decoder) spend(n int, at *node) bool {
	d.budget -= n
	if d.budget < 0 {
		d.fail(at, "merge keys and aliases expand to too many values")
		d.stop = true
		return false
	}
	return true
}

func targetNode(n *node) *node {
	if n.kind == aliasNode {
		return n.target
	}
	return n
}

// scalarOf returns the scalar n is or refers to, nil for a collection.
func scalarOf(n *node) *node {
	if n = targetNode(n); n.kind == scalarNode {
		return n
	}
	return nil
}

// ---- values ----

func describe(n *node) string {
	switch n.kind {
	case seqNode:
		return "a sequence"
	case mapNode:
		return "a mapping"
	}
	text := n.value
	if len(text) > 40 {
		text = text[:37] + "..."
	}
	return strconv.Quote(text)
}

func (d *decoder) mismatch(n *node, v reflect.Value) {
	d.fail(n, "cannot decode %s into %s", describe(n), v.Type())
}

// scalar resolves a scalar node and reports an invalid tag.
func (d *decoder) scalar(n *node) (any, bool) {
	v, err := resolve(n, d.strict)
	if err != nil {
		d.fail(n, "%v", err)
		return nil, false
	}
	return v, true
}

// isNull reports whether n is null. Null never reaches a custom unmarshaler.
func isNull(n *node) bool {
	if n.kind != scalarNode || n.style != plainStyle {
		return n.kind == scalarNode && n.tag == tagNull && n.value == ""
	}
	switch n.tag {
	case "", tagNull:
		return resolvePlain(n.value) == nil
	case "!", tagStr, tagInt, tagFloat, tagBool, tagBinary, tagTimestamp:
		return false
	}
	return n.empty
}

// checkTag rejects a collection with the tag of a scalar type.
func (d *decoder) checkTag(n *node) bool {
	if n.kind == scalarNode || !isScalarTag(n.tag) {
		return true
	}
	d.fail(n, "a !!%s cannot be %s", strings.TrimPrefix(n.tag, yamlTagPrefix), describe(n))
	return false
}

func (d *decoder) decodeNode(n *node, v reflect.Value) {
	null := isNull(n)
	if v.Kind() == reflect.Pointer {
		if null {
			v.SetZero()
			return
		}
		// A new value, so that what the old pointer points to never changes.
		fresh := reflect.New(v.Type().Elem())
		if !v.IsNil() {
			fresh.Elem().Set(v.Elem())
		}
		d.decodeNode(n, fresh.Elem())
		v.Set(fresh)
		return
	}
	if null {
		return
	}
	if !d.checkTag(n) {
		return
	}
	if how := decodeSpecial(v.Type()); how != byKind {
		d.decodeSpecial(how, n, v)
		return
	}
	switch v.Kind() {
	case reflect.Interface:
		if v.NumMethod() != 0 {
			d.mismatch(n, v)
			return
		}
		d.setAny(v, d.anyValue(n))
	case reflect.Struct:
		if n.kind != mapNode {
			d.mismatch(n, v)
			return
		}
		d.decodeStruct(n, v)
	case reflect.Map:
		if n.kind != mapNode {
			d.mismatch(n, v)
			return
		}
		d.decodeMap(n, v)
	case reflect.Slice, reflect.Array:
		d.decodeList(n, v)
	default:
		if n.kind != scalarNode {
			d.mismatch(n, v)
			return
		}
		d.decodeScalar(n, v)
	}
}

func (d *decoder) decodeList(n *node, v reflect.Value) {
	if n.kind == scalarNode && n.tag == tagBinary && v.Type().Elem().Kind() == reflect.Uint8 {
		value, ok := d.scalar(n)
		if !ok {
			return
		}
		b := value.([]byte)
		if v.Kind() == reflect.Slice {
			v.SetBytes(b)
			return
		}
		if len(b) > v.Len() {
			d.fail(n, "%d bytes do not fit in %s", len(b), v.Type())
			return
		}
		v.SetZero()
		reflect.Copy(v, reflect.ValueOf(b))
		return
	}
	if n.kind != seqNode {
		d.mismatch(n, v)
		return
	}
	list := v
	if v.Kind() == reflect.Slice {
		list = reflect.MakeSlice(v.Type(), len(n.items), len(n.items))
	} else {
		if len(n.items) > v.Len() {
			d.fail(n, "%d values do not fit in %s", len(n.items), v.Type())
			return
		}
		v.SetZero()
	}
	for i, item := range n.items {
		d.pushIndex(i)
		d.decode(item, list.Index(i))
		d.pop()
		if d.stop {
			break
		}
	}
	if v.Kind() == reflect.Slice {
		v.Set(list)
	}
}

func (d *decoder) decodeMap(n *node, v reflect.Value) {
	t := v.Type()
	entries, ok := d.entriesOf(n)
	if !ok {
		return
	}
	if t == anyMapType {
		m := make(map[string]any, len(entries.items)/2)
		d.fillAnyMap(m, entries, false)
		v.Set(reflect.ValueOf(m))
		return
	}
	m := reflect.MakeMapWithSize(t, len(entries.items)/2)
	for i := 0; i < len(entries.items) && !d.stop; i += 2 {
		d.mapEntry(m, entries.items[i], entries.items[i+1])
	}
	v.Set(m)
}

// mapEntry decodes one entry into the map m.
func (d *decoder) mapEntry(m reflect.Value, key, value *node) {
	k := reflect.New(m.Type().Key()).Elem()
	errs := len(d.errs)
	d.pushKey(keyLabel(key))
	defer d.pop()
	if kn := targetNode(key); kn.kind != scalarNode {
		d.fail(key, "%s cannot be a key of %s", describe(kn), m.Type())
		return
	}
	d.decode(key, k)
	if len(d.errs) > errs {
		return
	}
	if !k.Comparable() {
		d.fail(key, "%s cannot be a key of %s", describe(targetNode(key)), m.Type())
		return
	}
	if m.MapIndex(k).IsValid() {
		d.fail(key, "mapping key %q has the same value as an earlier key", keyLabel(key))
		return
	}
	e := reflect.New(m.Type().Elem()).Elem()
	d.decode(value, e)
	m.SetMapIndex(k, e)
}

// keyLabel names a key in a path.
func keyLabel(key *node) string {
	if k := scalarOf(key); k != nil {
		return k.value
	}
	return "?"
}

// fillAnyMap adds entries to a map[string]any. A null key is "" in a map of that
// type and, nested, "null" in an any.
func (d *decoder) fillAnyMap(m map[string]any, entries *entries, nested bool) {
	for i := 0; i < len(entries.items) && !d.stop; i += 2 {
		key, ok := d.stringKey(entries.items[i], nested)
		if !ok {
			continue
		}
		d.pushKey(keyLabel(entries.items[i]))
		if _, dup := m[key]; dup {
			d.fail(entries.items[i], "mapping key %q has the same value as an earlier key", keyLabel(entries.items[i]))
		} else {
			m[key] = d.any(entries.items[i+1])
		}
		d.pop()
	}
}

// stringKey returns a key as text.
func (d *decoder) stringKey(key *node, nested bool) (string, bool) {
	k := scalarOf(key)
	if k == nil {
		d.fail(key, "%s cannot be a key here", describe(targetNode(key)))
		return "", false
	}
	if isNull(k) {
		if nested {
			return "null", true
		}
		return "", true
	}
	if d.strict && !nested && k.tag == "" {
		return k.value, true
	}
	v, ok := d.scalar(k)
	return textOf(v), ok
}

// any decodes n into the type that fits it best.
func (d *decoder) any(n *node) any {
	if n.anchor != "" || n.kind == aliasNode {
		var v any
		d.decode(n, reflect.ValueOf(&v).Elem())
		return v
	}
	return d.anyValue(n)
}

// anyValue is any for a node whose anchor has been dealt with.
func (d *decoder) anyValue(n *node) any {
	if !d.checkTag(n) {
		return nil
	}
	switch n.kind {
	case seqNode:
		list := make([]any, len(n.items))
		for i, item := range n.items {
			d.pushIndex(i)
			list[i] = d.any(item)
			d.pop()
			if d.stop {
				break
			}
		}
		return list
	case mapNode:
		entries, ok := d.entriesOf(n)
		if !ok {
			return nil
		}
		m := make(map[string]any, len(entries.items)/2)
		d.fillAnyMap(m, entries, true)
		return m
	}
	v, _ := d.scalar(n)
	return v
}

// ---- structs ----

func (d *decoder) decodeStruct(n *node, v reflect.Value) {
	info, err := structFields(v.Type())
	if err != nil {
		d.fail(n, "%v", err)
		return
	}
	for _, index := range info.inlinePtrs {
		// A pointer to an unexported struct cannot be set; a key for it fails below.
		if f, ok := fieldByIndex(v, index); ok && f.IsNil() && f.CanSet() {
			f.Set(reflect.New(f.Type().Elem()))
		}
	}
	entries, ok := d.entriesOf(n)
	if !ok {
		return
	}
	var rest reflect.Value // the inline map, once there is a key for it
	for i := 0; i < len(entries.items) && !d.stop; i += 2 {
		key, value := entries.items[i], entries.items[i+1]
		index, known := d.fieldFor(info, key)
		if !known {
			switch {
			case len(info.inlineMaps) > 0:
				if !rest.IsValid() {
					rest = d.newInlineMap(v, info.inlineMaps[0])
				}
				if rest.IsValid() {
					d.mapEntry(rest, key, value)
				}
			case d.strict && !entries.merged(i/2):
				d.pushKey(keyLabel(key))
				d.fail(key, "unknown field %q in %s", keyLabel(key), v.Type())
				d.pop()
			}
			continue
		}
		d.pushKey(info.fields[index].name)
		if f, ok := fieldByIndex(v, info.fields[index].index); ok && f.CanSet() {
			d.decode(value, f)
		} else {
			d.fail(key, "field %q of %s cannot be set", info.fields[index].name, v.Type())
		}
		d.pop()
	}
}

// fieldFor finds the field a key names, by its text as written or else by its
// value.
func (d *decoder) fieldFor(info *structInfo, key *node) (int, bool) {
	k := scalarOf(key)
	if k == nil {
		return 0, false
	}
	if i, ok := info.byName[k.value]; ok {
		return i, true
	}
	if d.strict || k.style != plainStyle {
		return 0, false
	}
	v, err := resolve(k, false)
	if _, isString := v.(string); err != nil || isString {
		return 0, false
	}
	i, ok := info.byName[textOf(v)]
	return i, ok
}

func (d *decoder) newInlineMap(v reflect.Value, im inlineMap) reflect.Value {
	f, ok := fieldByIndex(v, im.index)
	if !ok || !f.CanSet() {
		return reflect.Value{}
	}
	m := reflect.MakeMap(im.typ)
	if f.Kind() == reflect.Pointer {
		p := reflect.New(im.typ)
		p.Elem().Set(m)
		f.Set(p)
	} else {
		f.Set(m)
	}
	return m
}

// ---- scalars ----

func (d *decoder) decodeScalar(n *node, v reflect.Value) {
	if v.Kind() == reflect.String {
		if s, ok := d.text(n); ok {
			v.SetString(s)
		}
		return
	}
	value, ok := d.scalar(n)
	if !ok {
		return
	}
	switch v.Kind() {
	case reflect.Bool:
		b, isBool := value.(bool)
		if s, isString := value.(string); isString && n.style == plainStyle && n.tag == "" {
			b, isBool = yamlWord(s)
		}
		if !isBool {
			d.mismatch(n, v)
			return
		}
		v.SetBool(b)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		d.setInt(n, value, v)
	case reflect.Float32, reflect.Float64:
		f, ok := toFloat(value)
		if !ok {
			d.mismatch(n, v)
			return
		}
		if v.Kind() == reflect.Float32 && !math.IsInf(f, 0) {
			// Rounded once from the text if possible, not a second time from f.
			if _, decimal := value.(float64); decimal && n.tag == "" {
				if once, err := strconv.ParseFloat(strings.ReplaceAll(n.value, "_", ""), 32); err == nil {
					f = once
				}
			}
			if math.IsInf(float64(float32(f)), 0) {
				d.fail(n, "%s is out of range for %s", describe(n), v.Type())
				return
			}
		}
		v.SetFloat(f)
	default:
		d.fail(n, "cannot decode into %s", v.Type())
	}
}

// text returns a scalar as a string target receives it.
func (d *decoder) text(n *node) (string, bool) {
	if d.strict && n.tag == "" {
		return n.value, true
	}
	v, ok := d.scalar(n)
	if n.tag == tagTimestamp {
		return n.value, ok
	}
	return textOf(v), ok
}

// setInt stores an integer. Strings and floats are accepted when they are
// integers in value, as "8080" and 1.0 are.
func (d *decoder) setInt(n *node, value any, v reflect.Value) {
	if s, ok := value.(string); ok {
		value = parseDecimal(s)
	}
	if f, ok := value.(float64); ok {
		if f != math.Trunc(f) || math.IsInf(f, 0) {
			d.mismatch(n, v)
			return
		}
		value = exactInt(f)
	}
	signed := v.CanInt()
	inRange := false
	switch i := value.(type) {
	case uint64:
		if signed {
			if inRange = i <= math.MaxInt64 && !v.OverflowInt(int64(i)); inRange {
				v.SetInt(int64(i))
			}
		} else if inRange = !v.OverflowUint(i); inRange {
			v.SetUint(i)
		}
	case int:
		d.setInt(n, int64(i), v)
		return
	case int64:
		switch {
		case i >= 0:
			d.setInt(n, uint64(i), v)
			return
		case signed:
			if inRange = !v.OverflowInt(i); inRange {
				v.SetInt(i)
			}
		}
	case float64: // integral, but too large
	default:
		d.mismatch(n, v)
		return
	}
	if !inRange {
		d.fail(n, "%s is out of range for %s", describe(n), v.Type())
	}
}

// parseDecimal returns the number a string holds as uint64, int64 or float64,
// and nil when it holds none.
func parseDecimal(s string) any {
	if strings.HasPrefix(s, "_") {
		return nil
	}
	s = strings.ReplaceAll(s, "_", "")
	if u, err := strconv.ParseUint(strings.TrimPrefix(s, "+"), 10, 64); err == nil {
		return u
	}
	i, err := strconv.ParseInt(s, 10, 64)
	if err == nil {
		return i
	}
	f, floatErr := strconv.ParseFloat(s, 64)
	if floatErr != nil {
		return nil
	}
	if errors.Is(err, strconv.ErrRange) && exactInt(f) != any(f) {
		return math.MaxFloat64 // close to a limit, where f is rounded into range
	}
	return f
}

func toFloat(value any) (float64, bool) {
	switch v := value.(type) {
	case float64:
		return v, true
	case uint64:
		return float64(v), true
	case int64:
		return float64(v), true
	case int:
		return float64(v), true
	case string:
		if strings.HasPrefix(v, "_") {
			return 0, false
		}
		f, err := strconv.ParseFloat(strings.ReplaceAll(v, "_", ""), 64)
		return f, err == nil
	}
	return 0, false
}

// ---- types with their own rules ----

func (d *decoder) decodeSpecial(how special, n *node, v reflect.Value) {
	switch how {
	case isMapSlice:
		if n.kind != mapNode {
			d.mismatch(n, v)
			return
		}
		if s, ok := d.ordered(n, v.Type()); ok {
			v.Set(s)
		}
	case isMapItem:
		if n.kind != mapNode {
			d.mismatch(n, v)
			return
		}
		s, ok := d.ordered(n, reflect.SliceOf(v.Type()))
		if !ok {
			return
		}
		if s.Len() == 0 && !d.strict {
			v.SetZero()
			return
		}
		if s.Len() != 1 {
			d.fail(n, "a %s needs a mapping with exactly one key, got %d", v.Type(), s.Len())
			return
		}
		v.Set(s.Index(0))
	case bytesMethod, bytesMethodContext:
		text, ok := d.render(n)
		if !ok {
			return
		}
		var err error
		if how == bytesMethod {
			err = v.Addr().Interface().(BytesUnmarshaler).UnmarshalYAML(text)
		} else {
			err = v.Addr().Interface().(BytesUnmarshalerContext).UnmarshalYAML(context.Background(), text)
		}
		d.methodError(n, err)
	case valueMethod, valueMethodContext:
		unmarshal := func(target any) error { return d.nested(n, target) }
		var err error
		if how == valueMethod {
			err = v.Addr().Interface().(Unmarshaler).UnmarshalYAML(unmarshal)
		} else {
			err = v.Addr().Interface().(UnmarshalerContext).UnmarshalYAML(context.Background(), unmarshal)
		}
		d.methodError(n, err)
	case unsupportedMethod:
		d.fail(n, "the UnmarshalYAML method of %s has an unsupported signature", v.Type())
	default:
		d.decodeText(how, n, v)
	}
}

// decodeText handles the types that are written as one string.
func (d *decoder) decodeText(how special, n *node, v reflect.Value) {
	if n.kind != scalarNode {
		d.mismatch(n, v)
		return
	}
	value, ok := d.scalar(n)
	if !ok {
		return
	}
	s, isString := value.(string)
	switch how {
	case isTime:
		t, ok := value.(time.Time)
		if isString {
			if t, ok = parseTime(s); s == "" {
				ok = true
			}
		}
		if !ok {
			d.mismatch(n, v)
			return
		}
		v.Set(reflect.ValueOf(t))
	case isDuration:
		dur, err := time.ParseDuration(s)
		if !isString || err != nil {
			d.mismatch(n, v)
			return
		}
		v.SetInt(int64(dur))
	case textMethod:
		text, _ := d.text(n)
		d.methodError(n, v.Addr().Interface().(encoding.TextUnmarshaler).UnmarshalText([]byte(text)))
	}
}

// methodError reports an error returned by a method of the target type.
func (d *decoder) methodError(n *node, err error) {
	if err == nil {
		return
	}
	var known *Error
	if errors.As(err, &known) && slices.Contains(d.issued, known) {
		d.addError(err) // it says where already
		return
	}
	d.failWith(n, err, "%v", err)
}

// nested decodes n for an UnmarshalYAML method. Errors go to the method, which
// may handle them.
func (d *decoder) nested(n *node, target any) error {
	v, err := targetOf(target)
	if err != nil {
		return err
	}
	outer, stop := d.errs, d.stop
	d.errs, d.stop = nil, false
	d.decodeNode(n, v)
	errs := d.errs
	d.errs, d.stop = outer, stop || d.budget < 0
	for _, err := range errs {
		var e *Error
		if errors.As(err, &e) {
			d.issued = append(d.issued, e)
		}
	}
	if len(errs) == 1 {
		return errs[0]
	}
	return errors.Join(errs...)
}

// ordered decodes a mapping into a new slice of type t, a MapSlice or a slice of
// MapItem. In strict mode keys are their source text and mappings inside it are
// ordered too.
func (d *decoder) ordered(n *node, t reflect.Type) (reflect.Value, bool) {
	entries, ok := d.entriesOf(n)
	if !ok {
		return reflect.Value{}, false
	}
	s := reflect.MakeSlice(t, len(entries.items)/2, len(entries.items)/2)
	for i := 0; i < len(entries.items) && !d.stop; i += 2 {
		key, value := entries.items[i], entries.items[i+1]
		item := s.Index(i / 2)
		k := scalarOf(key)
		if k == nil {
			d.fail(key, "%s cannot be a key of %s", describe(targetNode(key)), t)
			continue
		}
		d.pushKey(k.value)
		if d.strict {
			item.Field(0).Set(reflect.ValueOf(k.value))
			d.setAny(item.Field(1), d.orderedValue(value, t))
		} else {
			d.setAny(item.Field(0), d.any(key))
			d.setAny(item.Field(1), d.any(value))
		}
		d.pop()
	}
	return s, true
}

func (d *decoder) setAny(v reflect.Value, value any) {
	if value != nil {
		v.Set(reflect.ValueOf(value))
	}
}

// orderedValue is any with mappings as type t.
func (d *decoder) orderedValue(n *node, t reflect.Type) any {
	if t.Name() == "" { // below a MapItem
		t = mapSliceOf(t)
	}
	defer d.leave()
	if !d.enter(n) {
		return nil
	}
	at := n
	n = targetNode(n)
	if !d.checkTag(n) {
		return nil
	}
	if n.kind == scalarNode {
		v, _ := d.scalar(n)
		return v
	}
	key := memoKey{n, t}
	if n.anchor != "" {
		if known, ok := d.memo[key]; ok {
			return known.Interface()
		}
		if !d.enterAnchor(n, at) {
			return nil
		}
		defer delete(d.active, n)
	}
	var value reflect.Value
	if n.kind == mapNode {
		s, ok := d.ordered(n, t)
		if !ok {
			return nil
		}
		value = s
	} else {
		list := make([]any, len(n.items))
		for i, item := range n.items {
			d.pushIndex(i)
			list[i] = d.orderedValue(item, t)
			d.pop()
			if d.stop {
				break
			}
		}
		value = reflect.ValueOf(list)
	}
	if n.anchor != "" {
		if d.memo == nil {
			d.memo = map[memoKey]reflect.Value{}
		}
		d.memo[key] = value
	}
	return value.Interface()
}

// mapSliceOf returns the MapSlice type for mappings below a MapItem: golly's own
// for golly's MapItem, otherwise the slice type itself.
func mapSliceOf(t reflect.Type) reflect.Type {
	if t.Elem() == mapSliceType.Elem() {
		return mapSliceType
	}
	return t
}
