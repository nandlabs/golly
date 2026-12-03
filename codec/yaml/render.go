package yaml

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
)

// This file turns parsed nodes back into text, for UnmarshalYAML([]byte) methods
// and for the text that MarshalYAML() ([]byte, error) methods return. Key order
// and the spelling of scalars are kept, comments and anchors are not, and
// aliases are replaced by what they refer to.

// render returns n as YAML text.
func (d *decoder) render(n *node) ([]byte, bool) {
	e := newEncoder(EncodeOptions{})
	out, ok := d.outNode(e, n, false, false)
	if !ok {
		return nil, false
	}
	var b bytes.Buffer
	e.write(&b, out)
	text := b.Bytes()
	for last := out; ; last = last.items[len(last.items)-1] {
		if last.kind == scalarNode && last.lines != nil {
			return text, true // the final line break is part of a block scalar
		}
		if last.kind == scalarNode || last.oneLine() {
			return bytes.TrimSuffix(text, []byte("\n")), true
		}
	}
}

// outNode converts n for output. flow says that it goes inside [] or {}, moved
// that it was written elsewhere and may contain characters that mean something
// there.
func (d *decoder) outNode(e *encoder, n *node, flow, moved bool) (*outNode, bool) {
	at := n
	if n.kind == aliasNode {
		n, moved = n.target, true
		defer d.leave()
		if !d.enter(at) || !d.enterAnchor(n, at) {
			return nil, false
		}
		defer delete(d.active, n)
	}
	// Every use of an alias copies its text, so long text counts for more.
	if moved && !d.spend(1+len(n.value)/32, at) {
		return nil, false
	}
	tag := tagText(n.tag)
	if n.kind == scalarNode {
		out := d.outScalar(e, n, flow, moved)
		if n.empty && tag != "" {
			out.text = ""
		}
		out.text = strings.TrimSuffix(tag+out.text, " ")
		return out, true
	}
	out := &outNode{kind: n.kind, flow: flow || n.flow, tag: tag}
	if n.kind == seqNode {
		out.items = make([]*outNode, len(n.items))
		for i, item := range n.items {
			o, ok := d.outNode(e, item, out.flow, moved)
			if !ok {
				return nil, false
			}
			out.items[i] = o
		}
		return out, true
	}
	for i := 0; i < len(n.items); i += 2 {
		key, ok := d.outNode(e, n.items[i], true, moved || n.items[i].kind != scalarNode)
		if !ok {
			return nil, false
		}
		value, ok := d.outNode(e, n.items[i+1], out.flow, moved)
		if !ok {
			return nil, false
		}
		var text bytes.Buffer
		writeFlow(&text, key)
		if k := targetNode(n.items[i]); k.empty && k.tag != "" {
			text.WriteByte(' ') // the ':' would be part of the tag
		}
		out.keys = append(out.keys, text.String())
		out.items = append(out.items, value)
	}
	return out, true
}

func (d *decoder) outScalar(e *encoder, n *node, flow, moved bool) *outNode {
	if n.empty || n.tag == "" && n.style == plainStyle && resolvePlain(n.value) == nil {
		return scalarOut("null")
	}
	if n.style == plainStyle && n.tag == "" && atLineStart(n.value) {
		return scalarOut(strconv.Quote(n.value))
	}
	if n.raw != "" && (n.style != plainStyle || !moved || !needsQuotes(n.value, flow)) {
		return scalarOut(n.raw)
	}
	if n.raw != "" {
		if _, isString := resolvePlain(n.value).(string); !isString {
			return scalarOut(n.raw)
		}
	}
	out, err := e.stringNode(n.value, flow)
	if err != nil { // only the canonical style has strings it cannot write
		panic(err)
	}
	return out
}

// atLineStart reports whether plain text means something else at the start of a line.
func atLineStart(s string) bool {
	return strings.HasPrefix(s, "\ufeff") ||
		(strings.HasPrefix(s, "---") || strings.HasPrefix(s, "...")) && (len(s) == 3 || s[3] == ' ' || s[3] == '\t')
}

// tagText returns a tag as written before a node, followed by a space.
func tagText(tag string) string {
	switch {
	case tag == "":
		return ""
	case strings.HasPrefix(tag, yamlTagPrefix) && isTagSuffix(tag[len(yamlTagPrefix):]):
		return "!!" + tag[len(yamlTagPrefix):] + " "
	case tag == "!" || tag[0] == '!' && isTagSuffix(tag[1:]):
		return tag + " "
	}
	var b strings.Builder
	b.WriteString("!<")
	for i := 0; i < len(tag); i++ {
		if c := tag[i]; c <= ' ' || c == '%' || c == '>' || c >= 0x7f {
			fmt.Fprintf(&b, "%%%02X", c)
		} else {
			b.WriteByte(c)
		}
	}
	b.WriteString("> ")
	return b.String()
}

func isTagSuffix(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && strings.IndexByte("-_.:/", c) < 0 {
			return false
		}
	}
	return s != ""
}

// binaryText returns a string that is not valid UTF-8 as a !!binary scalar.
func binaryText(s string) string {
	return fmt.Sprintf("!!binary %s", base64.StdEncoding.EncodeToString([]byte(s)))
}
