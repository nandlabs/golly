package yaml

import (
	"fmt"
	"reflect"
	"strings"
	"sync"
)

// structField describes one YAML key of a struct, after inline fields have been
// flattened. The `yaml` tag names the key, then the `json` tag, then the
// lower-cased field name.
type structField struct {
	name      string
	index     []int
	typ       reflect.Type
	omitEmpty bool
	omitZero  bool
	flow      bool // written as [...] or {...} in the default style
}

// inlineMap is an `,inline` map field: it receives every key that is not
// declared by the struct itself.
type inlineMap struct {
	index []int
	typ   reflect.Type
	// pos is the number of declared fields emitted before this inline map, so
	// the canonical encoder can place its entries in declaration order.
	pos int
}

type structInfo struct {
	fields     []structField
	byName     map[string]int
	inlineMaps []inlineMap
	// inlinePtrs are the inline fields of pointer type, outer ones first. They
	// are allocated when the struct is decoded.
	inlinePtrs [][]int
}

var structCache sync.Map // reflect.Type -> *structInfo

func fieldTag(f reflect.StructField) string {
	if tag := f.Tag.Get("yaml"); tag != "" {
		return tag
	}
	return f.Tag.Get("json")
}

func structFields(t reflect.Type) (*structInfo, error) {
	if cached, ok := structCache.Load(t); ok {
		return cached.(*structInfo), nil
	}
	info := &structInfo{byName: map[string]int{}}
	if err := collectFields(t, nil, info, map[reflect.Type]bool{}); err != nil {
		return nil, err
	}
	structCache.Store(t, info)
	return info, nil
}

func collectFields(t reflect.Type, prefix []int, info *structInfo, visiting map[reflect.Type]bool) error {
	if visiting[t] {
		return fmt.Errorf("yaml: recursive inline struct %s", t)
	}
	visiting[t] = true
	defer delete(visiting, t)

	// First pass: this level's entries in declaration order. An entry with an
	// empty name is an inline struct, expanded in the second pass once every
	// name declared at this level is known (declared fields win over inlined).
	declared := map[string]bool{}
	var entries []structField
	var inlineMapAt []int // entry position of each inline map, in order
	var inlineMaps []inlineMap
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if f.PkgPath != "" && !f.Anonymous {
			continue
		}
		tag := fieldTag(f)
		if tag == "-" {
			continue
		}
		opts := strings.Split(tag, ",")
		name := strings.ToLower(f.Name)
		if opts[0] != "" {
			name = opts[0]
		}
		yf := structField{name: name, index: appendIndex(prefix, i), typ: f.Type}
		inline := false
		for _, o := range opts[1:] {
			switch o {
			case "omitempty":
				yf.omitEmpty = true
			case "omitzero":
				yf.omitZero = true
			case "flow":
				yf.flow = true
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
				inlineMaps = append(inlineMaps, inlineMap{index: yf.index, typ: ft})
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

	add := func(f structField) {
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
			info.inlinePtrs = append(info.inlinePtrs, e.index)
		}
		sub := &structInfo{byName: map[string]int{}}
		if err := collectFields(ft, e.index, sub, visiting); err != nil {
			return err
		}
		info.inlinePtrs = append(info.inlinePtrs, sub.inlinePtrs...)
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
