package codec

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/ast"
	"github.com/goccy/go-yaml/token"
)

// Under YamlStrict, a yaml.MapSlice or yaml.MapItem target is built here from
// the parsed document, not by goccy/go-yaml: goccy would hand a custom
// unmarshaler a re-printed copy of the node, and its printer corrupts escaped
// strings ("é" and the like). The strict walker replaces the node with a
// placeholder token, and a per-call custom unmarshaler swaps the placeholder
// for the value built here.
//
// Inside an ordered value every key keeps its source text as a string, nested
// mappings are yaml.MapSlice too, sequences are []interface{} and scalars are
// resolved as for interface{} targets (a `!!str` scalar keeps its text).

const orderedPlaceholderPrefix = "golly-yaml-ordered-"

const orderedMaxDepth = 10000

func anchorName(n *ast.AnchorNode) string {
	if n.Name == nil || n.Name.GetToken() == nil {
		return ""
	}
	return n.Name.GetToken().Value
}

func aliasName(n *ast.AliasNode) string {
	if n.Value == nil || n.Value.GetToken() == nil {
		return ""
	}
	return n.Value.GetToken().Value
}

// orderedPlaceholder builds the ordered value of node for a MapSlice or
// MapItem target and returns the node goccy decodes in its place.
func (c *yamlStrictChecker) orderedPlaceholder(node ast.Node, typ reflect.Type, path string) ast.Node {
	switch n := node.(type) {
	case *ast.NullNode:
		return node // goccy sets nil / the zero value
	case *ast.AnchorNode:
		if c.syntax {
			c.fail(n.GetToken(), path, "anchors are not allowed")
		}
		name := anchorName(n)
		c.anchors[name] = n.Value
		c.orderedAnchors[name] = true
		n.Value = c.orderedPlaceholder(n.Value, typ, path)
		return n
	}
	v, ok := c.ordered(node, path, 0)
	if !ok {
		return node
	}
	if v == nil {
		return node
	}
	ms, isMap := v.(yaml.MapSlice)
	if !isMap {
		c.fail(node.GetToken(), path, "a %s needs a mapping", typ)
		return node
	}
	var value interface{} = ms
	if typ == mapItemType {
		if len(ms) != 1 {
			c.fail(node.GetToken(), path, "a yaml.MapItem needs a mapping with exactly one key, got %d", len(ms))
			return node
		}
		value = ms[0]
	}
	id := orderedPlaceholderPrefix + strconv.Itoa(len(c.orderedValues))
	c.orderedValues = append(c.orderedValues, value)
	tk := &token.Token{Type: token.StringType, Value: id, Origin: id}
	if src := node.GetToken(); src != nil {
		tk.Position = src.Position
	}
	return &ast.StringNode{BaseNode: &ast.BaseNode{}, Token: tk, Value: id}
}

// ordered converts node into an ordered value. ok is false when an error was
// recorded.
func (c *yamlStrictChecker) ordered(node ast.Node, path string, depth int) (interface{}, bool) {
	if depth > orderedMaxDepth {
		c.fail(node.GetToken(), path, "document nested too deeply (cyclic alias?)")
		return nil, false
	}
	switch n := node.(type) {
	case nil:
		return nil, true
	case *ast.NullNode:
		return nil, true
	case *ast.AnchorNode:
		if c.syntax {
			c.fail(n.GetToken(), path, "anchors are not allowed")
		}
		name := anchorName(n)
		c.anchors[name] = n.Value
		c.hiddenAnchors[name] = true
		return c.ordered(n.Value, path, depth+1)
	case *ast.AliasNode:
		if c.syntax {
			c.fail(n.GetToken(), path, "aliases are not allowed")
		}
		target, found := c.anchors[aliasName(n)]
		if !found {
			c.fail(n.GetToken(), path, "unknown anchor %q", aliasName(n))
			return nil, false
		}
		return c.ordered(target, path, depth+1)
	case *ast.TagNode:
		if c.syntax {
			c.fail(n.GetToken(), path, "tags are not allowed")
		}
		switch v := n.Value.(type) {
		case *ast.MappingNode, *ast.MappingValueNode, *ast.SequenceNode, *ast.AnchorNode, *ast.AliasNode:
			return c.ordered(v, path, depth+1)
		}
		if isStrTag(n) {
			if tk := n.Value.GetToken(); tk != nil {
				if s, ok := verbatimStringNode(n.Value).(*ast.StringNode); ok {
					return s.Value, true
				}
				return tk.Value, true
			}
			return "", true
		}
		return c.orderedScalar(n, path)
	case *ast.MappingNode:
		return c.orderedMapping(n.Values, path, depth)
	case *ast.MappingValueNode:
		return c.orderedMapping([]*ast.MappingValueNode{n}, path, depth)
	case *ast.SequenceNode:
		out := make([]interface{}, 0, len(n.Values))
		for i, item := range n.Values {
			v, ok := c.ordered(item, path+"["+strconv.Itoa(i)+"]", depth+1)
			if !ok {
				return nil, false
			}
			out = append(out, v)
		}
		return out, true
	}
	return c.orderedScalar(node, path)
}

func (c *yamlStrictChecker) orderedScalar(node ast.Node, path string) (interface{}, bool) {
	var v interface{}
	if err := yaml.NodeToValue(node, &v); err != nil {
		e := newYamlErrorWrapping(node.GetToken(), err.Error(), err)
		e.Path = path
		c.errs = append(c.errs, e)
		return nil, false
	}
	return v, true
}

// orderedKey returns the source text of a scalar key, looking through an
// anchor or a tag on it.
func (c *yamlStrictChecker) orderedKey(k ast.Node, path string) (string, bool) {
	switch n := k.(type) {
	case *ast.AnchorNode:
		if c.syntax {
			c.fail(n.GetToken(), path, "anchors are not allowed")
		}
		c.anchors[anchorName(n)] = n.Value
		c.hiddenAnchors[anchorName(n)] = true
		return c.orderedKey(n.Value, path)
	case *ast.TagNode:
		if c.syntax {
			c.fail(n.GetToken(), path, "tags are not allowed")
		}
		return c.orderedKey(n.Value, path)
	case ast.MapKeyNode:
		if text, ok := yamlKeyText(n); ok {
			return text, true
		}
	}
	c.fail(k.GetToken(), path, "complex mapping keys are not supported in a yaml.MapSlice")
	return "", false
}

// orderedMapping builds a yaml.MapSlice in document order. Merge keys (<<)
// insert the merged pairs at their position; as YAML specifies, explicit keys
// win over merged ones, and earlier merged mappings win over later ones.
func (c *yamlStrictChecker) orderedMapping(pairs []*ast.MappingValueNode, path string, depth int) (interface{}, bool) {
	for _, mv := range pairs {
		unwrapExplicitKey(mv)
	}
	explicit := map[string]bool{}
	for _, mv := range pairs {
		if _, merge := mv.Key.(*ast.MergeKeyNode); merge {
			continue
		}
		if text, ok := yamlKeyText(mv.Key); ok {
			explicit[text] = true
		}
	}
	out := yaml.MapSlice{}
	seen := map[string]bool{}
	for _, mv := range pairs {
		if _, merge := mv.Key.(*ast.MergeKeyNode); merge {
			if c.syntax {
				c.fail(mv.Key.GetToken(), path, "merge keys are not allowed")
			}
			merged, ok := c.ordered(mv.Value, path, depth+1)
			if !ok {
				return nil, false
			}
			sources := []interface{}{merged}
			if list, isList := merged.([]interface{}); isList {
				sources = list
			}
			for _, src := range sources {
				ms, isMap := src.(yaml.MapSlice)
				if !isMap {
					c.fail(mv.Value.GetToken(), path, "a merge key needs a mapping or a sequence of mappings")
					return nil, false
				}
				for _, item := range ms {
					key, _ := item.Key.(string)
					if explicit[key] || seen[key] {
						continue
					}
					seen[key] = true
					out = append(out, item)
				}
			}
			continue
		}
		key, ok := c.orderedKey(mv.Key, path)
		if !ok {
			return nil, false
		}
		childPath := yamlChildPath(path, key)
		v, ok := c.ordered(mv.Value, childPath, depth+1)
		if !ok {
			return nil, false
		}
		seen[key] = true
		out = append(out, yaml.MapItem{Key: key, Value: v})
	}
	return out, true
}

// orderedUnmarshalers returns the custom unmarshalers that swap placeholders
// for the values built by orderedPlaceholder.
func (c *yamlStrictChecker) orderedUnmarshalers() []yaml.DecodeOption {
	lookup := func(b []byte) (interface{}, error) {
		s := strings.TrimSpace(string(b))
		if !strings.HasPrefix(s, orderedPlaceholderPrefix) {
			return nil, fmt.Errorf("yaml: unexpected ordered value %q", s)
		}
		i, err := strconv.Atoi(strings.TrimPrefix(s, orderedPlaceholderPrefix))
		if err != nil || i < 0 || i >= len(c.orderedValues) {
			return nil, fmt.Errorf("yaml: unexpected ordered value %q", s)
		}
		return c.orderedValues[i], nil
	}
	return []yaml.DecodeOption{
		yaml.CustomUnmarshaler[yaml.MapSlice](func(dst *yaml.MapSlice, b []byte) error {
			v, err := lookup(b)
			if err != nil {
				return err
			}
			ms, ok := v.(yaml.MapSlice)
			if !ok {
				return fmt.Errorf("yaml: ordered value is %T, not yaml.MapSlice", v)
			}
			*dst = ms
			return nil
		}),
		yaml.CustomUnmarshaler[yaml.MapItem](func(dst *yaml.MapItem, b []byte) error {
			v, err := lookup(b)
			if err != nil {
				return err
			}
			item, ok := v.(yaml.MapItem)
			if !ok {
				return fmt.Errorf("yaml: ordered value is %T, not yaml.MapItem", v)
			}
			*dst = item
			return nil
		}),
	}
}
