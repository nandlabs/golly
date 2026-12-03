package codec

import (
	"fmt"
	"reflect"
	"strings"
	"sync"
)

// yamlField describes one YAML key of a struct, after inline fields have been
// flattened. The naming rules mirror github.com/goccy/go-yaml so that the
// strict decoder and the canonical encoder agree with the underlying decoder:
// the `yaml` tag wins, then the `json` tag, then the lower-cased field name.
type yamlField struct {
	name      string
	index     []int
	typ       reflect.Type
	omitEmpty bool
	omitZero  bool
}

// yamlInlineMap is an `,inline` map field: it receives every key that is not
// declared by the struct itself.
type yamlInlineMap struct {
	index []int
	typ   reflect.Type
	// pos is the number of declared fields emitted before this inline map, so
	// the canonical encoder can place its entries in declaration order.
	pos int
}

type yamlStructInfo struct {
	fields     []yamlField
	byName     map[string]int
	inlineMaps []yamlInlineMap
}

var yamlStructCache sync.Map // reflect.Type -> *yamlStructInfo

func yamlTag(f reflect.StructField) string {
	if tag := f.Tag.Get("yaml"); tag != "" {
		return tag
	}
	return f.Tag.Get("json")
}

func yamlStructFields(t reflect.Type) (*yamlStructInfo, error) {
	if cached, ok := yamlStructCache.Load(t); ok {
		return cached.(*yamlStructInfo), nil
	}
	info := &yamlStructInfo{byName: map[string]int{}}
	if err := collectYamlFields(t, nil, info, map[reflect.Type]bool{}); err != nil {
		return nil, err
	}
	yamlStructCache.Store(t, info)
	return info, nil
}

func collectYamlFields(t reflect.Type, prefix []int, info *yamlStructInfo, visiting map[reflect.Type]bool) error {
	if visiting[t] {
		return fmt.Errorf("yaml: recursive inline struct %s", t)
	}
	visiting[t] = true
	defer delete(visiting, t)

	// First pass: this level's entries in declaration order. An entry with an
	// empty name is an inline struct, expanded in the second pass once every
	// name declared at this level is known (declared fields win over inlined).
	declared := map[string]bool{}
	var entries []yamlField
	var inlineMapAt []int // entry position of each inline map, in order
	var inlineMaps []yamlInlineMap
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if f.PkgPath != "" && !f.Anonymous {
			continue
		}
		tag := yamlTag(f)
		if tag == "-" {
			continue
		}
		opts := strings.Split(tag, ",")
		name := strings.ToLower(f.Name)
		if opts[0] != "" {
			name = opts[0]
		}
		yf := yamlField{name: name, index: appendIndex(prefix, i), typ: f.Type}
		inline := false
		for _, o := range opts[1:] {
			switch o {
			case "omitempty":
				yf.omitEmpty = true
			case "omitzero":
				yf.omitZero = true
			case "inline":
				inline = true
			}
		}
		if inline {
			ft := f.Type
			if ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			switch ft.Kind() {
			case reflect.Struct:
				yf.name = ""
				entries = append(entries, yf)
			case reflect.Map:
				inlineMapAt = append(inlineMapAt, len(entries))
				inlineMaps = append(inlineMaps, yamlInlineMap{index: yf.index, typ: ft})
			default:
				return fmt.Errorf("yaml: inline field %s.%s must be a struct or a map", t, f.Name)
			}
			continue
		}
		if declared[name] {
			return fmt.Errorf("yaml: duplicated struct field name %q in %s", name, t)
		}
		declared[name] = true
		entries = append(entries, yf)
	}

	add := func(f yamlField) {
		if _, dup := info.byName[f.name]; dup {
			return
		}
		info.byName[f.name] = len(info.fields)
		info.fields = append(info.fields, f)
	}
	next := 0
	flushMaps := func(entryPos int) {
		for next < len(inlineMaps) && inlineMapAt[next] <= entryPos {
			im := inlineMaps[next]
			im.pos = len(info.fields)
			info.inlineMaps = append(info.inlineMaps, im)
			next++
		}
	}
	for pos, e := range entries {
		flushMaps(pos)
		if e.name != "" {
			add(e)
			continue
		}
		ft := e.typ
		if ft.Kind() == reflect.Pointer {
			ft = ft.Elem()
		}
		sub := &yamlStructInfo{byName: map[string]int{}}
		if err := collectYamlFields(ft, e.index, sub, visiting); err != nil {
			return err
		}
		subMap := 0
		for i, sf := range sub.fields {
			for subMap < len(sub.inlineMaps) && sub.inlineMaps[subMap].pos <= i {
				im := sub.inlineMaps[subMap]
				im.pos = len(info.fields)
				info.inlineMaps = append(info.inlineMaps, im)
				subMap++
			}
			if !declared[sf.name] {
				add(sf)
			}
		}
		for ; subMap < len(sub.inlineMaps); subMap++ {
			im := sub.inlineMaps[subMap]
			im.pos = len(info.fields)
			info.inlineMaps = append(info.inlineMaps, im)
		}
	}
	flushMaps(len(entries))
	return nil
}

func appendIndex(prefix []int, i int) []int {
	idx := make([]int, len(prefix)+1)
	copy(idx, prefix)
	idx[len(prefix)] = i
	return idx
}

// fieldByIndex is reflect.Value.FieldByIndex that reports false instead of
// panicking when it meets a nil embedded pointer.
func fieldByIndex(v reflect.Value, index []int) (reflect.Value, bool) {
	for i, x := range index {
		if i > 0 && v.Kind() == reflect.Pointer {
			if v.IsNil() {
				return reflect.Value{}, false
			}
			v = v.Elem()
		}
		v = v.Field(x)
	}
	return v, true
}
