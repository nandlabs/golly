package codec

import (
	"encoding"
	"errors"
	"fmt"
	"io"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/ast"
	"github.com/goccy/go-yaml/parser"
	"github.com/goccy/go-yaml/token"
)

// YamlError is returned by the YAML codec in strict mode (see YamlStrict and
// YamlStrictSyntax). It locates the problem in the source document.
// When a read fails on more than one key, the returned error joins one
// YamlError per problem (use errors.As to get the first).
type YamlError struct {
	// Path is the key path of the offending node, such as $.spec.items[2].name.
	// It is empty when the path is not known.
	Path string
	// Line and Column are 1-based; zero when the position is not known.
	Line   int
	Column int
	// Msg describes the problem.
	Msg string
	// Err is the underlying decoder error, if any.
	Err error
}

func (e *YamlError) Error() string {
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

func (e *YamlError) Unwrap() error { return e.Err }

func newYamlError(tk *token.Token, path, format string, args ...interface{}) *YamlError {
	e := &YamlError{Path: path, Msg: fmt.Sprintf(format, args...)}
	if tk != nil && tk.Position != nil {
		e.Line, e.Column = tk.Position.Line, tk.Position.Column
	}
	return e
}

// wrapGoccyError turns an error from goccy/go-yaml into a *YamlError carrying
// the line and column, without the multi-line source excerpt goccy prints.
func wrapGoccyError(err error) error {
	if err == nil || err == io.EOF {
		return err
	}
	var ye *YamlError
	if errors.As(err, &ye) {
		return err
	}
	var ge yaml.Error
	if errors.As(err, &ge) {
		return newYamlErrorWrapping(ge.GetToken(), ge.GetMessage(), err)
	}
	return &YamlError{Msg: err.Error(), Err: err}
}

func newYamlErrorWrapping(tk *token.Token, msg string, err error) *YamlError {
	e := newYamlError(tk, "", "%s", msg)
	e.Err = err
	return e
}

// yamlStrictRead decodes the first document of r into v under the strict rules
// selected by strict (unknown keys, verbatim strings) and syntax (no anchors,
// aliases, tags or multi-document streams).
func yamlStrictRead(r io.Reader, v interface{}, strict, syntax bool) error {
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	file, err := parser.ParseBytes(data, 0)
	if err != nil {
		return wrapGoccyError(err)
	}
	if syntax && len(file.Docs) > 1 {
		var tk *token.Token
		if d := file.Docs[1]; d.Start != nil {
			tk = d.Start
		} else if d.Body != nil {
			tk = d.Body.GetToken()
		}
		return newYamlError(tk, "", "multi-document streams are not allowed")
	}
	if len(file.Docs) == 0 || file.Docs[0].Body == nil {
		return io.EOF
	}

	var target reflect.Type
	if rt := reflect.TypeOf(v); rt != nil && rt.Kind() == reflect.Pointer {
		target = rt.Elem()
	}
	c := newYamlStrictChecker(strict, syntax)
	body := c.walk(file.Docs[0].Body, target, "$")
	if len(c.errs) > 0 {
		return errors.Join(c.errs...)
	}

	// Unknown keys were checked above, with paths. goccy's own
	// DisallowUnknownField is not used: it panics on `,inline` map fields.
	var opts []yaml.DecodeOption
	if strict {
		opts = c.orderedUnmarshalers()
	}
	return wrapGoccyError(yaml.NodeToValue(body, v, opts...))
}

type yamlStrictChecker struct {
	strict bool
	syntax bool
	errs   []error

	// anchors maps anchor names to their (original) nodes, for ordered values.
	anchors map[string]ast.Node
	// orderedAnchors are anchors whose value became a yaml.MapSlice placeholder;
	// hiddenAnchors are anchors defined inside such a value. goccy cannot
	// resolve either for other targets, so reusing them there is an error.
	orderedAnchors map[string]bool
	hiddenAnchors  map[string]bool
	orderedValues  []interface{}
}

func newYamlStrictChecker(strict, syntax bool) *yamlStrictChecker {
	return &yamlStrictChecker{
		strict:         strict,
		syntax:         syntax,
		anchors:        map[string]ast.Node{},
		orderedAnchors: map[string]bool{},
		hiddenAnchors:  map[string]bool{},
	}
}

func (c *yamlStrictChecker) fail(tk *token.Token, path, format string, args ...interface{}) {
	c.errs = append(c.errs, newYamlError(tk, path, format, args...))
}

var (
	textUnmarshalerType = reflect.TypeOf((*encoding.TextUnmarshaler)(nil)).Elem()
	yamlUnmarshalerTyps = []reflect.Type{
		reflect.TypeOf((*yaml.BytesUnmarshaler)(nil)).Elem(),
		reflect.TypeOf((*yaml.BytesUnmarshalerContext)(nil)).Elem(),
		reflect.TypeOf((*yaml.InterfaceUnmarshaler)(nil)).Elem(),
		reflect.TypeOf((*yaml.InterfaceUnmarshalerContext)(nil)).Elem(),
		reflect.TypeOf((*yaml.NodeUnmarshaler)(nil)).Elem(),
		reflect.TypeOf((*yaml.NodeUnmarshalerContext)(nil)).Elem(),
		textUnmarshalerType,
	}
	timeType     = reflect.TypeOf(time.Time{})
	durationType = reflect.TypeOf(time.Duration(0))
)

// resolveYamlTarget strips pointers from t. It returns nil when nothing is
// known about the target (an interface, or no type at all) and opaque=true when
// the type decodes itself, in which case its content is left untouched.
func resolveYamlTarget(t reflect.Type) (base reflect.Type, opaque bool) {
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == nil || t.Kind() == reflect.Interface {
		return nil, false
	}
	if t == timeType || t == durationType || t == mapSliceType || t == mapItemType {
		return t, true
	}
	pt := reflect.PointerTo(t)
	for _, u := range yamlUnmarshalerTyps {
		if pt.Implements(u) {
			return t, true
		}
	}
	return t, false
}

// walk checks node against the target type t and returns the node to decode in
// its place: scalars bound for string targets are replaced by string nodes that
// keep the source text.
func (c *yamlStrictChecker) walk(node ast.Node, t reflect.Type, path string) ast.Node {
	if node == nil {
		return nil
	}
	base, opaque := resolveYamlTarget(t)
	if c.strict && (base == mapSliceType || base == mapItemType) {
		return c.orderedPlaceholder(node, base, path)
	}
	if opaque {
		// The type decodes itself; only enforce the syntax rules below it.
		base = nil
	}
	switch n := node.(type) {
	case *ast.AnchorNode:
		if c.syntax {
			c.fail(n.GetToken(), path, "anchors are not allowed")
		}
		c.anchors[anchorName(n)] = n.Value
		n.Value = c.walk(n.Value, t, path)
		return n
	case *ast.AliasNode:
		if c.syntax {
			c.fail(n.GetToken(), path, "aliases are not allowed")
		}
		switch name := aliasName(n); {
		case c.orderedAnchors[name]:
			c.fail(n.GetToken(), path, "anchor %q holds a yaml.MapSlice value and cannot be reused for another type", name)
		case c.hiddenAnchors[name]:
			c.fail(n.GetToken(), path, "anchor %q is defined inside a yaml.MapSlice value and cannot be used outside it", name)
		}
		return n
	case *ast.TagNode:
		if c.syntax {
			c.fail(n.GetToken(), path, "tags are not allowed")
		}
		switch v := n.Value.(type) {
		case *ast.MappingNode, *ast.MappingValueNode, *ast.SequenceNode:
			n.Value = c.walk(n.Value, t, path)
		case *ast.NullNode:
			// `!!str null` is the string "null".
			if c.strict && isStrTag(n) {
				if tk := v.GetToken(); tk != nil && tk.Value != "" {
					cp := *tk
					cp.Type = token.StringType
					return &ast.StringNode{BaseNode: v.BaseNode, Token: &cp, Value: tk.Value}
				}
			}
		default:
			// `!!str 007` is the string "007" whatever the target; goccy would
			// resolve the number first. Other tags are explicit typing and are
			// left alone.
			if c.strict && isStrTag(n) {
				return verbatimStringNode(v)
			}
		}
		return n
	case *ast.MappingNode:
		for _, mv := range n.Values {
			c.walkPair(mv, base, opaque, path)
		}
		return n
	case *ast.MappingValueNode:
		c.walkPair(n, base, opaque, path)
		return n
	case *ast.SequenceNode:
		var elem reflect.Type
		if base != nil && (base.Kind() == reflect.Slice || base.Kind() == reflect.Array) {
			elem = base.Elem()
		}
		for i, item := range n.Values {
			n.Values[i] = c.walk(item, elem, path+"["+strconv.Itoa(i)+"]")
		}
		return n
	}
	if base != nil && base.Kind() == reflect.String {
		return verbatimStringNode(node)
	}
	return node
}

func (c *yamlStrictChecker) walkPair(mv *ast.MappingValueNode, base reflect.Type, opaque bool, path string) {
	if mv != nil {
		unwrapExplicitKey(mv)
	}
	if mv == nil {
		return
	}
	if _, ok := mv.Key.(*ast.MergeKeyNode); ok {
		if c.syntax {
			c.fail(mv.Key.GetToken(), path, "merge keys are not allowed")
		}
		mv.Value = c.walk(mv.Value, nil, path)
		return
	}
	key, keyOK := yamlKeyText(mv.Key)
	childPath := path
	if keyOK {
		childPath = yamlChildPath(path, key)
	}
	if !keyOK {
		// A complex key (mapping, sequence, anchor, tag...): check its syntax only.
		if k, ok := c.walk(mv.Key, nil, path).(ast.MapKeyNode); ok {
			mv.Key = k
		}
		mv.Value = c.walk(mv.Value, nil, childPath)
		return
	}

	var valueType reflect.Type
	switch {
	case opaque || base == nil:
		// Unknown target: walk only for the syntax rules.
	case base.Kind() == reflect.Struct:
		mv.Key = verbatimKeyNode(mv.Key)
		info, err := yamlStructFields(base)
		if err != nil {
			c.fail(mv.Key.GetToken(), childPath, "%v", err)
			return
		}
		if i, ok := info.byName[key]; ok {
			valueType = info.fields[i].typ
		} else if len(info.inlineMaps) > 0 {
			valueType = info.inlineMaps[0].typ.Elem()
		} else if c.strict {
			c.fail(mv.Key.GetToken(), childPath, "unknown field %q in %s", key, base)
		}
	case base.Kind() == reflect.Map:
		if kb, _ := resolveYamlTarget(base.Key()); kb != nil && kb.Kind() == reflect.String {
			mv.Key = verbatimKeyNode(mv.Key)
		}
		valueType = base.Elem()
	}
	mv.Value = c.walk(mv.Value, valueType, childPath)
}

func isStrTag(n *ast.TagNode) bool {
	return n.Start != nil && n.Start.Value == string(token.StringTag)
}

// unwrapExplicitKey turns an explicit scalar key (`? key`) into the plain key
// it stands for, so it is checked and decoded like any other key.
func unwrapExplicitKey(mv *ast.MappingValueNode) {
	if mk, ok := mv.Key.(*ast.MappingKeyNode); ok {
		if inner, ok := mk.Value.(ast.MapKeyNode); ok {
			if _, scalar := yamlKeyText(inner); scalar {
				mv.Key = inner
			}
		}
	}
}

// yamlKeyText returns the text of a scalar mapping key.
func yamlKeyText(k ast.MapKeyNode) (string, bool) {
	switch n := k.(type) {
	case *ast.StringNode:
		return n.Value, true
	case *ast.IntegerNode, *ast.FloatNode, *ast.BoolNode, *ast.NullNode, *ast.InfinityNode, *ast.NanNode:
		if tk := n.GetToken(); tk != nil {
			return tk.Value, true
		}
	}
	return "", false
}

// verbatimStringNode returns a string node holding the source text of a plain
// scalar that would otherwise be resolved to a number or a boolean. Strings and
// nulls are returned unchanged: a null still decodes to the zero value.
func verbatimStringNode(node ast.Node) ast.Node {
	var b *ast.BaseNode
	switch n := node.(type) {
	case *ast.IntegerNode:
		b = n.BaseNode
	case *ast.FloatNode:
		b = n.BaseNode
	case *ast.BoolNode:
		b = n.BaseNode
	case *ast.InfinityNode:
		b = n.BaseNode
	case *ast.NanNode:
		b = n.BaseNode
	default:
		return node
	}
	tk := node.GetToken()
	if tk == nil {
		return node
	}
	cp := *tk
	cp.Type = token.StringType
	if b == nil {
		b = &ast.BaseNode{}
	}
	return &ast.StringNode{BaseNode: b, Token: &cp, Value: tk.Value}
}

func verbatimKeyNode(k ast.MapKeyNode) ast.MapKeyNode {
	if s, ok := verbatimStringNode(k).(ast.MapKeyNode); ok {
		return s
	}
	return k
}

var yamlPathIdent = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

func yamlChildPath(parent, key string) string {
	if yamlPathIdent.MatchString(key) {
		return parent + "." + key
	}
	return parent + "[" + strconv.Quote(key) + "]"
}
