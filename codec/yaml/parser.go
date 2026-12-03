package yaml

import (
	"strings"
)

const defaultMaxDepth = 1000

// parser turns YAML text into nodes by recursive descent. There is no separate
// token stage: what a character means depends on indentation and context, which
// the parsing functions know. Content is never parsed twice, with one exception
// noted at splitAdjacentValue. An implicit mapping key is parsed as an ordinary
// node first; it becomes a key when a ':' follows on the same line.
//
// Functions that parse a block node leave the position either just after the
// content or at the start of the line holding the next content.
type parser struct {
	source
	pos       int
	lineStart int
	depth     int
	maxDepth  int
	anchors   map[string]*node
	handles   map[string]string // %TAG handles of the current document
}

type document struct {
	root          *node
	off, end      int // where it starts and ends
	explicitStart bool
	explicitEnd   bool
}

// parseFailure carries a syntax error up to next, which is the only place that
// recovers it. Any other panic is a bug and is not caught.
type parseFailure struct{ err *Error }

func newParser(text string, maxDepth int) *parser {
	if maxDepth <= 0 {
		maxDepth = defaultMaxDepth
	}
	if strings.IndexByte(text, '\r') >= 0 {
		text = strings.ReplaceAll(text, "\r\n", "\n")
		text = strings.ReplaceAll(text, "\r", "\n")
	}
	return &parser{source: source{text: strings.TrimPrefix(text, "\ufeff")}, maxDepth: maxDepth}
}

func (p *parser) fail(off int, format string, args ...any) {
	panic(parseFailure{p.errorAt(off, format, args...)})
}

func (p *parser) enter() {
	p.depth++
	if p.depth > p.maxDepth {
		p.fail(p.pos, "nested more than %d levels deep", p.maxDepth)
	}
}

func (p *parser) leave() { p.depth-- }

// ---- character tests ----

func isBlank(c byte) bool { return c == ' ' || c == '\t' }

func isFlowIndicator(c byte) bool {
	return c == ',' || c == '[' || c == ']' || c == '{' || c == '}'
}

func (p *parser) eof() bool { return p.pos >= len(p.text) }

// is reports whether the character at i is c.
func (p *parser) is(i int, c byte) bool { return i < len(p.text) && p.text[i] == c }

func (p *parser) breakOrEnd(i int) bool { return i >= len(p.text) || p.text[i] == '\n' }

func (p *parser) blankOrEnd(i int) bool {
	return i >= len(p.text) || p.text[i] == '\n' || isBlank(p.text[i])
}

func (p *parser) flowIndicatorAt(i int) bool { return i < len(p.text) && isFlowIndicator(p.text[i]) }

// indicator reports whether c followed by white space is at the position.
func (p *parser) indicator(c byte) bool { return p.is(p.pos, c) && p.blankOrEnd(p.pos+1) }

// docMarker reports whether the current line starts with "---" or "...".
func (p *parser) docMarker() bool {
	rest := p.text[p.lineStart:]
	return (strings.HasPrefix(rest, "---") || strings.HasPrefix(rest, "...")) && p.blankOrEnd(p.lineStart+3)
}

func (p *parser) commentStart() bool {
	return p.is(p.pos, '#') && (p.pos == p.lineStart || isBlank(p.text[p.pos-1]))
}

// ---- white space ----

type mark struct{ pos, lineStart int }

func (p *parser) mark() mark     { return mark{p.pos, p.lineStart} }
func (p *parser) reset(m mark)   { p.pos, p.lineStart = m.pos, m.lineStart }
func (p *parser) toLineStart()   { p.pos = p.lineStart }
func (p *parser) newline()       { p.pos++; p.lineStart = p.pos }
func (p *parser) skipBlanks()    { p.pos = p.afterBlanks(p.pos) }
func (p *parser) skipToLineEnd() { p.pos = p.lineEnd(p.pos) }

func (p *parser) afterBlanks(i int) int {
	for i < len(p.text) && isBlank(p.text[i]) {
		i++
	}
	return i
}

func (p *parser) lineEnd(i int) int {
	if n := strings.IndexByte(p.text[i:], '\n'); n >= 0 {
		return i + n
	}
	return len(p.text)
}

// indent returns the number of leading spaces of the current line. Tabs never
// count as indentation.
func (p *parser) indent() int {
	i := p.lineStart
	for p.is(i, ' ') {
		i++
	}
	return i - p.lineStart
}

// skip moves to the next content, past white space, comments and line breaks.
// fresh reports whether that content is the first on its line, tab whether a
// tab precedes it there.
func (p *parser) skip() (fresh, tab bool) {
	fresh = p.pos == p.lineStart
	for {
		start := p.pos
		p.skipBlanks()
		tab = strings.IndexByte(p.text[start:p.pos], '\t') >= 0
		if p.commentStart() {
			p.skipToLineEnd()
		}
		if p.eof() || p.text[p.pos] != '\n' {
			return fresh, tab
		}
		p.newline()
		fresh = true
	}
}

// endOfLine requires nothing but a comment on the rest of the line.
func (p *parser) endOfLine(what string) {
	p.skipBlanks()
	if !p.breakOrEnd(p.pos) && !p.commentStart() {
		p.fail(p.pos, "unexpected content after %s", what)
	}
}

// ---- stream ----

// next parses the next document. It returns nil at the end of the stream.
func (p *parser) next() (doc *document, err error) {
	defer func() {
		if r := recover(); r != nil {
			f, ok := r.(parseFailure)
			if !ok {
				panic(r)
			}
			doc, err = nil, f.err
			p.pos = len(p.text)
			p.lineStart = p.pos
		}
	}()
	p.anchors = map[string]*node{}
	p.handles = nil
	p.depth = 0
	doc = &document{}
	version, directives := false, false
	for {
		if p.pos == p.lineStart && strings.HasPrefix(p.text[p.pos:], "\ufeff") {
			p.pos += len("\ufeff")
			p.lineStart = p.pos
		}
		p.skip()
		if p.eof() {
			if directives {
				p.fail(p.pos, "a directive must be followed by a document starting with '---'")
			}
			return nil, nil
		}
		doc.off = p.pos
		if p.pos == p.lineStart {
			if p.text[p.pos] == '%' {
				directives = true
				p.directive(&version)
				continue
			}
			if p.docMarker() {
				end := p.text[p.pos] == '.'
				p.pos += 3
				if !end {
					doc.explicitStart = true
					break
				}
				if directives {
					p.fail(doc.off, "a directive must be followed by a document starting with '---'")
				}
				p.endOfLine("the document end marker")
				continue
			}
		}
		if directives {
			p.fail(p.pos, "a directive must be followed by a document starting with '---'")
		}
		p.toLineStart()
		break
	}
	doc.root = p.blockNode(-1, false, false)
	fresh, tab := p.skip()
	if !p.eof() {
		if !fresh || !p.docMarker() {
			p.failStray(tab)
		}
		doc.explicitEnd = p.text[p.lineStart] == '.'
		p.toLineStart()
	}
	doc.end = p.pos
	return doc, nil
}

// failStray reports content that does not belong to the node before it.
func (p *parser) failStray(tab bool) {
	if tab {
		p.fail(p.pos, "tabs cannot be used for indentation")
	}
	if p.indicator(':') {
		p.fail(p.pos, "a mapping value is not allowed here")
	}
	p.fail(p.pos, "unexpected content: check the indentation, or quote the value")
}

func (p *parser) directive(version *bool) {
	off := p.pos
	line := p.text[p.pos:p.lineEnd(p.pos)]
	p.skipToLineEnd()
	if i := strings.Index(line, " #"); i >= 0 {
		line = line[:i]
	}
	fields := strings.Fields(line)
	switch fields[0] {
	case "%YAML":
		if *version {
			p.fail(off, "duplicate %%YAML directive")
		}
		*version = true
		if len(fields) != 2 || !validVersion(fields[1]) {
			p.fail(off, "invalid %%YAML directive")
		}
		if !strings.HasPrefix(fields[1], "1.") {
			p.fail(off, "unsupported YAML version %s", fields[1])
		}
	case "%TAG":
		if len(fields) != 3 || !validHandle(fields[1]) {
			p.fail(off, "invalid %%TAG directive")
		}
		if _, dup := p.handles[fields[1]]; dup {
			p.fail(off, "duplicate %%TAG directive for %s", fields[1])
		}
		if p.handles == nil {
			p.handles = map[string]string{}
		}
		p.handles[fields[1]] = fields[2]
	}
}

func validVersion(s string) bool {
	major, minor, ok := strings.Cut(s, ".")
	return ok && allDigits(major) && allDigits(minor)
}

func allDigits(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

func validHandle(s string) bool {
	if s == "!" || s == "!!" {
		return true
	}
	return len(s) > 2 && s[0] == '!' && s[len(s)-1] == '!' && strings.IndexFunc(s[1:len(s)-1], func(r rune) bool {
		return r != '-' && (r < '0' || r > '9') && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z')
	}) < 0
}

// ---- node properties ----

// props are the anchor and the tag written before a node.
type props struct {
	holder *node // registered under the anchor name; nil without an anchor
	tag    string
	off    int
	set    bool
}

// parseProps reads the properties on the current line and the blanks after them.
func (p *parser) parseProps(flow bool) props {
	pr := props{off: p.pos, set: true}
	for !p.eof() {
		off := p.pos
		switch p.text[p.pos] {
		case '&':
			if pr.holder != nil {
				p.fail(off, "a value cannot have two anchors")
			}
			p.pos++
			name := p.anchorName()
			if name == "" {
				p.fail(off, "an anchor needs a name")
			}
			// Registered before its content is parsed, so that an alias inside
			// the content is recognized as referring to itself.
			pr.holder = &node{anchor: name, off: off}
			p.anchors[name] = pr.holder
		case '!':
			if pr.tag != "" {
				p.fail(off, "a value cannot have two tags")
			}
			pr.tag = p.parseTag()
		default:
			return pr
		}
		if !p.blankOrEnd(p.pos) && (!flow || !p.flowIndicatorAt(p.pos)) {
			p.fail(p.pos, "expected a space after the anchor or tag")
		}
		p.skipBlanks()
	}
	return pr
}

func (p *parser) anchorName() string {
	start := p.pos
	for !p.blankOrEnd(p.pos) && !isFlowIndicator(p.text[p.pos]) {
		p.pos++
	}
	return p.text[start:p.pos]
}

const yamlTagPrefix = "tag:yaml.org,2002:"

func (p *parser) parseTag() string {
	off := p.pos
	if strings.HasPrefix(p.text[p.pos:], "!<") {
		end := strings.IndexAny(p.text[p.pos:], "> \t\n")
		if end <= 2 || p.text[p.pos+end] != '>' {
			p.fail(off, "invalid verbatim tag")
		}
		tag, ok := unescapeURI(p.text[p.pos+2 : p.pos+end])
		if !ok {
			p.fail(off, "invalid escape in tag %s", p.text[p.pos:p.pos+end+1])
		}
		p.pos += end + 1
		return tag
	}
	start := p.pos
	for !p.blankOrEnd(p.pos) && !isFlowIndicator(p.text[p.pos]) {
		p.pos++
	}
	text := p.text[start:p.pos]
	if text == "!" {
		return "!"
	}
	handle, suffix := "!", text[1:]
	if i := strings.IndexByte(suffix, '!'); i >= 0 {
		handle, suffix = text[:i+2], suffix[i+1:]
	}
	if suffix == "" || strings.IndexByte(suffix, '!') >= 0 {
		p.fail(off, "invalid tag %s", text)
	}
	prefix, ok := p.handles[handle]
	if !ok {
		switch handle {
		case "!":
			prefix = "!"
		case "!!":
			prefix = yamlTagPrefix
		default:
			p.fail(off, "unknown tag handle %s", handle)
		}
	}
	decoded, ok := unescapeURI(suffix)
	if !ok {
		p.fail(off, "invalid escape in tag %s", text)
	}
	return prefix + decoded
}

func unescapeURI(s string) (string, bool) {
	if strings.IndexByte(s, '%') < 0 {
		return s, true
	}
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] != '%' {
			out = append(out, s[i])
			continue
		}
		if i+2 >= len(s) {
			return "", false
		}
		hi, lo := hexValue(s[i+1]), hexValue(s[i+2])
		if hi < 0 || lo < 0 {
			return "", false
		}
		out = append(out, byte(hi<<4|lo))
		i += 2
	}
	return string(out), true
}

// merge combines the properties of one node written on two lines.
func (p *parser) merge(a, b props) props {
	if !a.set {
		return b
	}
	if !b.set {
		return a
	}
	if a.holder != nil && b.holder != nil {
		p.fail(b.off, "a value cannot have two anchors")
	}
	if a.tag != "" && b.tag != "" {
		p.fail(b.off, "a value cannot have two tags")
	}
	if a.holder == nil {
		a.holder = b.holder
	}
	if a.tag == "" {
		a.tag = b.tag
	}
	return a
}

// apply gives n the properties pr and returns the node to use.
func (p *parser) apply(pr props, n *node) *node {
	if !pr.set {
		return n
	}
	if n.kind == aliasNode {
		p.fail(pr.off, "an alias cannot have an anchor or a tag")
	}
	n.tag = pr.tag
	if pr.holder == nil {
		return n
	}
	name := pr.holder.anchor
	*pr.holder = *n
	pr.holder.anchor = name
	return pr.holder
}

func (p *parser) emptyNode(pr props, off int) *node {
	return p.apply(pr, &node{kind: scalarNode, empty: true, off: off})
}

func (p *parser) alias() *node {
	off := p.pos
	p.pos++
	name := p.anchorName()
	if name == "" {
		p.fail(off, "an alias needs a name")
	}
	target, ok := p.anchors[name]
	if !ok {
		p.fail(off, "unknown anchor %q", name)
	}
	return &node{kind: aliasNode, value: name, target: target, off: off}
}

// ---- block nodes ----

// blockNode parses a node indented by more than n. compact allows a block
// collection to start on the current line, as after "- ". seqSame allows a
// sequence indented by exactly n, as below a mapping key.
func (p *parser) blockNode(n int, compact, seqSame bool) *node {
	p.enter()
	defer p.leave()
	start := p.pos
	var outer props
	for {
		fresh, tab := p.skip()
		if p.eof() {
			return p.emptyNode(outer, start)
		}
		if fresh {
			ind := p.indent()
			sameSeq := seqSame && ind == n && !tab && p.indicator('-')
			if p.docMarker() || ind <= n && !sameSeq {
				p.toLineStart()
				return p.emptyNode(outer, start)
			}
		}
		blockOK := fresh || compact
		col := p.pos - p.lineStart
		collection := func() {
			if !blockOK {
				if p.indicator('-') {
					p.fail(p.pos, "a sequence entry is not allowed here")
				}
				p.fail(p.pos, "a mapping value is not allowed here")
			}
			if tab {
				p.fail(p.pos, "tabs cannot be used for indentation")
			}
		}
		if p.indicator('-') {
			collection()
			return p.apply(outer, p.blockSeq(col))
		}
		if p.indicator('?') || p.indicator(':') {
			collection()
			return p.apply(outer, p.blockMap(col, nil))
		}
		var line props // properties on the same line as the content
		if c := p.text[p.pos]; c == '&' || c == '!' {
			line = p.parseProps(false)
			if p.breakOrEnd(p.pos) || p.commentStart() {
				outer = p.merge(outer, line)
				compact = false
				continue
			}
			if p.indicator('-') || p.indicator('?') {
				p.fail(p.pos, "a block collection must start on the line after its anchor or tag")
			}
			if p.indicator(':') {
				collection()
				return p.apply(outer, p.blockMap(col, p.emptyNode(line, p.pos)))
			}
		}
		if c := p.text[p.pos]; c == '|' || c == '>' {
			return p.apply(p.merge(outer, line), p.blockScalar(n))
		}
		content, isKey := p.inline(n)
		if isKey {
			collection()
			return p.apply(outer, p.blockMap(col, p.apply(line, content)))
		}
		return p.apply(p.merge(outer, line), content)
	}
}

// inline parses an alias, a quoted or plain scalar or a flow collection. When
// it is an implicit key, isKey is true and the position is at the ':'.
func (p *parser) inline(n int) (nd *node, isKey bool) {
	start := p.mark()
	switch p.text[p.pos] {
	case '*':
		nd = p.alias()
	case '"', '\'':
		nd = p.quoted()
	case '[':
		nd = p.flowSeq()
	case '{':
		nd = p.flowMap()
	default:
		var colon, multi bool
		nd, colon, multi = p.plain(n, false)
		if colon && multi {
			p.fail(p.pos, "a mapping value is not allowed here: the key must be on one line")
		}
		return nd, colon
	}
	p.skipBlanks()
	if p.indicator(':') {
		if p.lineStart != start.lineStart {
			p.fail(start.pos, "a mapping key must be on one line")
		}
		return nd, true
	}
	p.endOfLine("the value")
	return nd, false
}

// nextEntry moves to the next entry of a block collection at column col. It
// returns false, at the start of a line, when the collection has ended.
func (p *parser) nextEntry(col int) bool {
	fresh, tab := p.skip()
	if p.eof() {
		return false
	}
	if !fresh {
		p.failStray(false)
	}
	ind := p.indent()
	if p.docMarker() || ind < col {
		p.toLineStart()
		return false
	}
	if tab || ind > col {
		p.failStray(tab)
	}
	return true
}

func (p *parser) blockSeq(col int) *node {
	seq := &node{kind: seqNode, off: p.pos}
	for {
		p.pos++
		seq.items = append(seq.items, p.blockNode(col, true, false))
		if !p.nextEntry(col) {
			return seq
		}
		if !p.indicator('-') {
			// A key of the enclosing mapping, at the same column.
			p.toLineStart()
			return seq
		}
	}
}

// blockMap parses the entries at column col. first is the first key when it
// has been parsed already; the position is then at its ':'.
func (p *parser) blockMap(col int, first *node) *node {
	m := &node{kind: mapNode, off: p.pos}
	if first != nil {
		m.off = first.off
	}
	var keys keySet
	for {
		key := first
		first = nil
		var value *node
		if key == nil && p.indicator('?') {
			p.pos++
			key = p.blockNode(col, true, true)
			value = p.explicitValue(col)
		} else {
			if key == nil {
				key = p.blockKey(col)
			}
			p.pos++ // ':'
			value = p.blockNode(col, false, true)
		}
		keys.add(p, key)
		m.items = append(m.items, key, value)
		if !p.nextEntry(col) {
			return m
		}
	}
}

// explicitValue parses the ": value" line that may follow a "? key" line.
func (p *parser) explicitValue(col int) *node {
	m := p.mark()
	fresh, tab := p.skip()
	if p.eof() || !fresh || tab || p.docMarker() || p.indent() != col || !p.indicator(':') {
		p.reset(m)
		return p.emptyNode(props{}, m.pos)
	}
	p.pos++
	return p.blockNode(col, true, true)
}

// blockKey parses an implicit key and stops at its ':'.
func (p *parser) blockKey(col int) *node {
	if p.indicator(':') {
		return p.emptyNode(props{}, p.pos)
	}
	if p.indicator('-') {
		p.fail(p.pos, "a sequence entry is not allowed inside a mapping")
	}
	var line props
	if c := p.text[p.pos]; c == '&' || c == '!' {
		line = p.parseProps(false)
		if p.indicator(':') {
			return p.emptyNode(line, p.pos)
		}
		if p.breakOrEnd(p.pos) || p.commentStart() {
			p.fail(line.off, "expected a mapping key after the anchor or tag")
		}
	}
	off := p.pos
	key, isKey := p.inline(col)
	if !isKey {
		p.fail(off, "expected a mapping key followed by ':'")
	}
	return p.apply(line, key)
}

// keySet finds duplicate scalar keys in one mapping.
type keySet struct {
	few  []*node
	many map[string]*node
}

func (s *keySet) add(p *parser, key *node) {
	if key.kind != scalarNode {
		return
	}
	var prev *node
	if s.many == nil {
		for _, k := range s.few {
			if k.value == key.value && k.empty == key.empty {
				prev = k
				break
			}
		}
		s.few = append(s.few, key)
		if len(s.few) > 8 {
			s.many = make(map[string]*node, 32)
			for _, k := range s.few {
				s.many[keyID(k)] = k
			}
		}
	} else {
		id := keyID(key)
		prev = s.many[id]
		s.many[id] = key
	}
	if prev != nil {
		line, _ := p.position(prev.off)
		p.fail(key.off, "mapping key %q is already defined on line %d", key.value, line)
	}
}

func keyID(n *node) string {
	if n.empty {
		return "\x00"
	}
	return n.value + " "
}

// ---- flow collections ----

// flowSkip moves to the next content inside a flow collection opened at open.
func (p *parser) flowSkip(open int) {
	fresh, _ := p.skip()
	if p.eof() {
		p.fail(open, "missing closing %q", closing(p.text[open]))
	}
	if fresh && p.docMarker() {
		p.fail(p.pos, "a document marker is not allowed inside %q", closing(p.text[open]))
	}
}

func closing(open byte) string {
	if open == '[' {
		return "]"
	}
	return "}"
}

// flowColon reports whether a ':' separating key and value is at the position.
// After a quoted or bracketed key no space is needed.
func (p *parser) flowColon(adjacent bool) bool {
	return p.is(p.pos, ':') && (adjacent || p.blankOrEnd(p.pos+1) || isFlowIndicator(p.text[p.pos+1]))
}

func allowsAdjacentValue(key *node) bool {
	return key.kind == seqNode || key.kind == mapNode ||
		key.kind == scalarNode && (key.style == singleQuotedStyle || key.style == doubleQuotedStyle)
}

// flowValue parses the rest of an entry whose key has been parsed, with the
// position at the ':'.
func (p *parser) flowValue(open int) *node {
	p.pos++
	p.flowSkip(open)
	if c := p.text[p.pos]; c == ',' || c == ']' || c == '}' {
		return p.emptyNode(props{}, p.pos)
	}
	return p.flowNode(open)
}

// flowExplicit parses "? key : value".
func (p *parser) flowExplicit(open int) (key, value *node) {
	p.pos++
	p.flowSkip(open)
	if c := p.text[p.pos]; c == ',' || c == ']' || c == '}' || p.flowColon(false) {
		key = p.emptyNode(props{}, p.pos)
	} else {
		key = p.flowNode(open)
		p.flowSkip(open)
	}
	if p.flowColon(allowsAdjacentValue(key)) {
		return key, p.flowValue(open)
	}
	return key, p.emptyNode(props{}, p.pos)
}

// flowNext moves past the ',' after an entry. It returns false past the closing
// bracket.
func (p *parser) flowNext(open int) bool {
	p.flowSkip(open)
	end := closing(p.text[open])[0]
	switch p.text[p.pos] {
	case ',':
		p.pos++
		p.flowSkip(open)
		if p.text[p.pos] != end {
			return true
		}
		fallthrough
	case end:
		p.pos++
		return false
	}
	p.fail(p.pos, "expected ',' or %q", string(end))
	return false
}

func (p *parser) flowSeq() *node {
	open := p.pos
	seq := &node{kind: seqNode, flow: true, off: open}
	p.pos++
	p.flowSkip(open)
	if p.text[p.pos] == ']' {
		p.pos++
		return seq
	}
	for {
		start := p.mark()
		if p.indicator('?') {
			key, value := p.flowExplicit(open)
			seq.items = append(seq.items, &node{kind: mapNode, flow: true, off: start.pos, items: []*node{key, value}})
		} else {
			var item *node
			if p.flowColon(false) {
				item = p.emptyNode(props{}, p.pos)
			} else {
				item = p.flowNode(open)
				p.flowSkip(open)
			}
			if p.flowColon(allowsAdjacentValue(item)) {
				if p.lineStart != start.lineStart {
					p.fail(start.pos, "a mapping key inside [] must be on one line (is a ']' missing?)")
				}
				item = &node{kind: mapNode, flow: true, off: start.pos, items: []*node{item, p.flowValue(open)}}
			}
			seq.items = append(seq.items, item)
		}
		if !p.flowNext(open) {
			return seq
		}
	}
}

func (p *parser) flowMap() *node {
	open := p.pos
	m := &node{kind: mapNode, flow: true, off: open}
	p.pos++
	p.flowSkip(open)
	if p.text[p.pos] == '}' {
		p.pos++
		return m
	}
	var keys keySet
	for {
		var key, value *node
		switch {
		case p.indicator('?'):
			key, value = p.flowExplicit(open)
		case p.flowColon(false):
			key = p.emptyNode(props{}, p.pos)
			value = p.flowValue(open)
		default:
			key = p.flowNode(open)
			after := p.mark()
			p.flowSkip(open)
			switch {
			case p.flowColon(allowsAdjacentValue(key)):
				value = p.flowValue(open)
			case p.splitAdjacentValue(key, after):
				value = p.flowValue(open)
			default:
				value = p.emptyNode(props{}, p.pos)
			}
		}
		keys.add(p, key)
		m.items = append(m.items, key, value)
		if !p.flowNext(open) {
			return m
		}
	}
}

// splitAdjacentValue handles {a:1}. YAML reads it as the single key "a:1", but
// golly has always read it as a = 1, so a plain key without a value is split at
// its first ':' (except in "://", as in a URL). The position moves back to that
// ':' and the value is parsed from there.
func (p *parser) splitAdjacentValue(key *node, after mark) bool {
	if key.kind != scalarNode || key.style != plainStyle || key.raw == "" {
		return false
	}
	i := strings.IndexByte(key.raw, ':')
	if i <= 0 || strings.HasPrefix(key.raw[i:], "://") {
		return false
	}
	p.reset(mark{key.off + i, after.lineStart})
	key.value = strings.TrimRight(key.raw[:i], " \t")
	key.raw = key.value
	return true
}

// flowNode parses one node inside a flow collection.
func (p *parser) flowNode(open int) *node {
	p.enter()
	defer p.leave()
	var pr props
	if c := p.text[p.pos]; c == '&' || c == '!' {
		pr = p.parseProps(true)
		p.flowSkip(open)
		if c := p.text[p.pos]; c == ',' || c == ']' || c == '}' || p.flowColon(false) {
			return p.emptyNode(pr, p.pos)
		}
		if c := p.text[p.pos]; c == '&' || c == '!' {
			pr = p.merge(pr, p.parseProps(true))
			p.flowSkip(open)
		}
	}
	var nd *node
	switch p.text[p.pos] {
	case '*':
		nd = p.alias()
	case '"', '\'':
		nd = p.quoted()
	case '[':
		nd = p.flowSeq()
	case '{':
		nd = p.flowMap()
	default:
		nd, _, _ = p.plain(-1, true)
	}
	return p.apply(pr, nd)
}
