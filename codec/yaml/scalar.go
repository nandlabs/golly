package yaml

import (
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// plain parses an unquoted scalar. In block context its continuation lines must
// be indented by more than n. colon reports that it stopped at a ':' that makes
// it a key, multi that it spans several lines.
func (p *parser) plain(n int, flow bool) (nd *node, colon, multi bool) {
	start := p.pos
	p.checkPlainStart(flow)
	end, colon := p.plainLine(flow)
	nd = &node{kind: scalarNode, off: start, value: p.text[start:end]}
	nd.raw = nd.value
	if colon || !p.breakOrEnd(p.pos) {
		return nd, colon, false
	}
	var buf []byte
	for !p.eof() {
		last := p.mark()
		breaks := 0
		for !p.eof() && p.text[p.pos] == '\n' {
			p.newline()
			breaks++
			p.skipBlanks()
		}
		if p.eof() || p.docMarker() || !flow && p.indent() <= n || p.text[p.pos] == '#' ||
			flow && (isFlowIndicator(p.text[p.pos]) || p.flowColon(false)) || !flow && p.indicator(':') {
			p.reset(last)
			break
		}
		if !multi {
			buf = append(buf, nd.value...)
			multi = true
		}
		buf = appendFold(buf, breaks)
		from := p.pos
		end, colon = p.plainLine(flow)
		buf = append(buf, p.text[from:end]...)
		if colon || !p.breakOrEnd(p.pos) {
			break
		}
	}
	if multi {
		nd.value = string(buf)
		nd.raw = ""
	}
	return nd, colon, multi
}

func (p *parser) checkPlainStart(flow bool) {
	c := p.text[p.pos]
	switch c {
	case '-', '?', ':':
		if c == '-' && flow && p.flowIndicatorAt(p.pos+1) {
			return // [cat, -] is not valid YAML, but clear
		}
		if p.blankOrEnd(p.pos+1) || flow && isFlowIndicator(p.text[p.pos+1]) {
			p.fail(p.pos, "unexpected %q", string(c))
		}
	case ',', '[', ']', '{', '}', '#', '&', '*', '!', '|', '>', '\'', '"', '%', '@', '`':
		p.fail(p.pos, "a plain value cannot start with %q: quote it", string(c))
	}
}

// plainLine scans the part of a plain scalar on the current line and returns
// its end. The position is left at the character that stopped it, or at the end
// when that is the end of the line or a comment.
func (p *parser) plainLine(flow bool) (end int, colon bool) {
	i := p.pos
	end = i
	for ; i < len(p.text); i++ {
		c := p.text[i]
		switch {
		case isBlank(c):
			continue
		case c == '\n':
			p.pos = i
			return end, false
		case c == '#' && i > p.pos && isBlank(p.text[i-1]):
			p.pos = i
			return end, false
		case c == ':' && (p.blankOrEnd(i+1) || flow && isFlowIndicator(p.text[i+1])):
			p.pos = i
			return end, true
		case flow && isFlowIndicator(c):
			p.pos = i
			return end, false
		}
		end = i + 1
	}
	p.pos = i
	return end, false
}

// appendFold appends what a run of line breaks inside a flow scalar stands for:
// one break is a space, each further one a line break.
func appendFold(buf []byte, breaks int) []byte {
	if breaks == 1 {
		return append(buf, ' ')
	}
	return appendBreaks(buf, breaks-1)
}

func appendBreaks(buf []byte, n int) []byte {
	for ; n > 0; n-- {
		buf = append(buf, '\n')
	}
	return buf
}

// quoted parses a single- or double-quoted scalar.
func (p *parser) quoted() *node {
	start := p.mark()
	quote := p.text[p.pos]
	nd := &node{kind: scalarNode, style: singleQuotedStyle, off: start.pos}
	stop := "'\n"
	if quote == '"' {
		nd.style = doubleQuotedStyle
		stop = "\"\\\n"
	}
	p.pos++
	var buf []byte
	keep := 0 // blanks before this point were escaped and are not trimmed
	for {
		i := strings.IndexAny(p.text[p.pos:], stop)
		if i < 0 {
			p.fail(start.pos, "missing closing quote %s", string(quote))
		}
		chunk := p.text[p.pos : p.pos+i]
		p.pos += i
		switch c := p.text[p.pos]; {
		case c == '\n':
			buf = p.foldQuoted(append(buf, chunk...), keep, start.pos)
			keep = len(buf)
		case c == '\\':
			buf = p.escape(append(buf, chunk...), start.pos)
			keep = len(buf)
		case quote == '\'' && p.is(p.pos+1, '\''):
			buf = append(append(buf, chunk...), '\'')
			p.pos += 2
		default:
			p.pos++
			if buf == nil {
				nd.value = chunk
			} else {
				nd.value = string(append(buf, chunk...))
			}
			if p.lineStart == start.lineStart {
				nd.raw = p.text[start.pos:p.pos]
			}
			return nd
		}
	}
}

// foldQuoted folds the line breaks at the position, dropping the blanks around
// them.
func (p *parser) foldQuoted(buf []byte, keep, open int) []byte {
	for len(buf) > keep && isBlank(buf[len(buf)-1]) {
		buf = buf[:len(buf)-1]
	}
	return appendFold(buf, p.quotedBreaks(open))
}

// quotedBreaks skips line breaks and leading blanks inside a quoted scalar and
// returns the number of breaks.
func (p *parser) quotedBreaks(open int) int {
	breaks := 0
	for !p.eof() && p.text[p.pos] == '\n' {
		p.newline()
		breaks++
		if p.docMarker() {
			p.fail(open, "missing closing quote before the document marker")
		}
		p.skipBlanks()
	}
	return breaks
}

var simpleEscapes = [256]string{
	'0': "\x00", 'a': "\a", 'b': "\b", 't': "\t", '\t': "\t", 'n': "\n", 'v': "\v", 'f': "\f", 'r': "\r",
	'e': "\x1b", ' ': " ", '"': "\"", '/': "/", '\\': "\\", 'N': "\u0085", '_': "\u00a0", 'L': "\u2028", 'P': "\u2029",
}

// escape appends what the escape sequence at the position stands for.
func (p *parser) escape(buf []byte, open int) []byte {
	off := p.pos
	p.pos++
	if p.eof() {
		p.fail(open, "missing closing quote \"")
	}
	c := p.text[p.pos]
	if c == '\n' { // an escaped line break joins the lines
		return appendBreaks(buf, p.quotedBreaks(open)-1)
	}
	p.pos++
	if s := simpleEscapes[c]; s != "" {
		return append(buf, s...)
	}
	digits := 0
	switch c {
	case 'x':
		digits = 2
	case 'u':
		digits = 4
	case 'U':
		digits = 8
	default:
		p.fail(off, "unknown escape sequence \\%s", firstRune(p.text[p.pos-1:]))
	}
	r := p.hex(off, digits)
	if digits == 4 && utf16.IsSurrogate(r) && strings.HasPrefix(p.text[p.pos:], `\u`) {
		p.pos += 2
		r = utf16.DecodeRune(r, p.hex(off, 4)) // as JSON writes characters above U+FFFF
		if r == utf8.RuneError {
			p.fail(off, "invalid surrogate pair")
		}
	}
	if !utf8.ValidRune(r) {
		p.fail(off, "invalid character code in escape sequence")
	}
	return utf8.AppendRune(buf, r)
}

func firstRune(s string) string {
	_, n := utf8.DecodeRuneInString(s)
	return s[:n]
}

func (p *parser) hex(off, digits int) rune {
	var v uint32
	for i := 0; i < digits; i++ {
		d := -1
		if !p.eof() {
			d = hexValue(p.text[p.pos])
		}
		if d < 0 {
			p.fail(off, "expected %d hexadecimal digits", digits)
		}
		v = v<<4 | uint32(d)
		p.pos++
	}
	if v > utf8.MaxRune {
		p.fail(off, "invalid character code in escape sequence")
	}
	return rune(v)
}

func hexValue(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}

// blockScalar parses a literal (|) or folded (>) scalar whose parent is
// indented by n. The position is left at the start of the line after it.
func (p *parser) blockScalar(n int) *node {
	nd := &node{kind: scalarNode, style: literalStyle, off: p.pos}
	if p.text[p.pos] == '>' {
		nd.style = foldedStyle
	}
	p.pos++
	chomp := byte(0)
	indent := -1
	for ; !p.blankOrEnd(p.pos); p.pos++ {
		switch c := p.text[p.pos]; {
		case (c == '-' || c == '+') && chomp == 0:
			chomp = c
		case c >= '1' && c <= '9' && indent < 0:
			indent = max(n, 0) + int(c-'0')
		default:
			p.fail(p.pos, "invalid block scalar header")
		}
	}
	p.endOfLine("the block scalar header")
	p.skipToLineEnd()
	if !p.eof() {
		p.newline()
	}
	if indent < 0 {
		indent = p.detectIndent(n)
	}

	var buf []byte
	blank := 0        // blank lines since the last content
	content := false  // any content so far
	broken := false   // the last content line ended with a line break
	prevMore := false // the last content line was more indented
	for !p.eof() {
		i := p.pos
		for i-p.lineStart < indent && p.is(i, ' ') {
			i++
		}
		if p.breakOrEnd(i) {
			if i >= len(p.text) {
				if i > p.lineStart {
					blank++
				}
				p.pos = i
				break
			}
			blank++
			p.pos = i
			p.newline()
			continue
		}
		if i-p.lineStart < indent || indent == 0 && p.docMarker() {
			if !content && p.breakOrEnd(p.afterBlanks(i)) {
				p.fail(i, "tabs cannot be used for indentation")
			}
			break
		}
		end := p.lineEnd(i)
		more := isBlank(p.text[i])
		switch {
		case !content:
			buf = appendBreaks(buf, blank)
		case nd.style == foldedStyle && !more && !prevMore:
			buf = appendFold(buf, blank+1)
		default:
			buf = appendBreaks(buf, blank+1)
		}
		buf = append(buf, p.text[i:end]...)
		content, prevMore, blank = true, more, 0
		p.pos = end
		broken = end < len(p.text)
		if broken {
			p.newline()
		}
	}
	switch {
	case chomp == '+' && content && broken:
		buf = appendBreaks(buf, blank+1)
	case chomp == '+':
		buf = appendBreaks(buf, blank)
	case chomp == 0 && content && broken:
		buf = append(buf, '\n')
	}
	nd.value = string(buf)
	return nd
}

// detectIndent finds the indentation of a block scalar from its first line that
// is not blank.
func (p *parser) detectIndent(n int) int {
	widest := 0
	for line := p.pos; line < len(p.text); {
		i := line
		for p.is(i, ' ') {
			i++
		}
		width := i - line
		if !p.breakOrEnd(i) {
			if width <= n {
				break
			}
			if widest > width {
				p.fail(line, "a blank line is indented more than the block scalar it belongs to")
			}
			return width
		}
		widest = max(widest, width)
		line = i + 1
	}
	return max(widest, n+1)
}
