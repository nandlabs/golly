package yaml

import (
	"context"
	"encoding"
	"reflect"
	"sync"
	"time"
)

// Marshaler is implemented by types that are written as another value.
type Marshaler interface {
	MarshalYAML() (any, error)
}

// MarshalerContext is Marshaler with a context.
type MarshalerContext interface {
	MarshalYAML(context.Context) (any, error)
}

// BytesMarshaler is implemented by types that write themselves as YAML text.
type BytesMarshaler interface {
	MarshalYAML() ([]byte, error)
}

// BytesMarshalerContext is BytesMarshaler with a context.
type BytesMarshalerContext interface {
	MarshalYAML(context.Context) ([]byte, error)
}

// Unmarshaler is implemented by types that decode themselves. The function
// decodes the YAML value into what its argument points to, and may be called
// more than once.
type Unmarshaler interface {
	UnmarshalYAML(unmarshal func(any) error) error
}

// UnmarshalerContext is Unmarshaler with a context.
type UnmarshalerContext interface {
	UnmarshalYAML(ctx context.Context, unmarshal func(any) error) error
}

// BytesUnmarshaler is implemented by types that decode themselves from YAML
// text. Aliases are written out in the text they receive.
type BytesUnmarshaler interface {
	UnmarshalYAML([]byte) error
}

// BytesUnmarshalerContext is BytesUnmarshaler with a context.
type BytesUnmarshalerContext interface {
	UnmarshalYAML(context.Context, []byte) error
}

// MapItem is one entry of a MapSlice. On its own it stands for a mapping with a
// single key.
type MapItem struct {
	Key, Value any
}

// MapSlice is a mapping that keeps the order of its keys.
type MapSlice []MapItem

// ToMap returns the entries as a map. Keys that cannot be map keys are left out.
func (s MapSlice) ToMap() map[any]any {
	m := make(map[any]any, len(s))
	for _, item := range s {
		if k := reflect.ValueOf(item.Key); !k.IsValid() || k.Comparable() {
			m[item.Key] = item.Value
		}
	}
	return m
}

// special says how a type is encoded and decoded when not by its kind.
type special uint8

const (
	byKind special = iota
	isTime
	isDuration
	isMapSlice
	isMapItem
	bytesMethodContext
	bytesMethod
	valueMethodContext
	valueMethod
	textMethod
	unsupportedMethod // an UnmarshalYAML method that cannot be called
)

var (
	timeType     = reflect.TypeFor[time.Time]()
	durationType = reflect.TypeFor[time.Duration]()
	mapSliceType = reflect.TypeFor[MapSlice]()
	anyType      = reflect.TypeFor[any]()
	anyMapType   = reflect.TypeFor[map[string]any]()

	decodeMethods = []struct {
		iface reflect.Type
		how   special
	}{
		{reflect.TypeFor[BytesUnmarshalerContext](), bytesMethodContext},
		{reflect.TypeFor[BytesUnmarshaler](), bytesMethod},
		{reflect.TypeFor[UnmarshalerContext](), valueMethodContext},
		{reflect.TypeFor[Unmarshaler](), valueMethod},
	}
	textUnmarshalerType = reflect.TypeFor[encoding.TextUnmarshaler]()
)

// isMapItemType recognizes MapItem, and the types of that name and shape in
// other YAML packages: programs written for those keep their key order.
func isMapItemType(t reflect.Type) bool {
	return t.Kind() == reflect.Struct && t.Name() == "MapItem" && t.NumField() == 2 &&
		t.Field(0).Name == "Key" && t.Field(0).Type == anyType &&
		t.Field(1).Name == "Value" && t.Field(1).Type == anyType
}

func isMapSliceType(t reflect.Type) bool {
	return t.Kind() == reflect.Slice && t.Name() == "MapSlice" && isMapItemType(t.Elem())
}

var decodeSpecials sync.Map // reflect.Type -> special

// decodeSpecial says how values of type t are decoded.
func decodeSpecial(t reflect.Type) special {
	if t.PkgPath() == "" && t.Kind() != reflect.Struct {
		return byKind // an unnamed type has no methods
	}
	if how, ok := decodeSpecials.Load(t); ok {
		return how.(special)
	}
	how := findDecodeSpecial(t)
	decodeSpecials.Store(t, how)
	return how
}

func findDecodeSpecial(t reflect.Type) special {
	if t.Kind() == reflect.Interface {
		return byKind
	}
	pt := reflect.PointerTo(t)
	for _, m := range decodeMethods {
		if pt.Implements(m.iface) {
			return m.how
		}
	}
	if m, ok := pt.MethodByName("UnmarshalYAML"); ok {
		// A method that takes the syntax tree of another YAML package used to be
		// called. Decoding such a type by its kind would silently give another
		// result. Other signatures have never been called.
		for i := 1; i < m.Type.NumIn(); i++ {
			if in := m.Type.In(i); in.Kind() == reflect.Interface && in.Name() == "Node" {
				return unsupportedMethod
			}
		}
	}
	switch {
	case t == timeType:
		return isTime
	case t == durationType:
		return isDuration
	case isMapSliceType(t):
		return isMapSlice
	case isMapItemType(t):
		return isMapItem
	case pt.Implements(textUnmarshalerType):
		return textMethod
	}
	return byKind
}
