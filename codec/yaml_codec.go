package codec

import (
	"bytes"
	"io"
	"reflect"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/ast"
	"github.com/goccy/go-yaml/parser"
	"oss.nandlabs.io/golly/ioutils"
)

// YAML codec options, set with Codec.SetOption or passed to Get. All are bool
// and default to false.
const (
	// YamlStrict makes Read strict:
	//   - keys that the target struct does not declare are rejected, with the
	//     key path (such as $.spec.items[2].name) and the line and column;
	//   - a plain scalar decoded into a string keeps its source text, so
	//     `code: 007` gives "007" and `version: 1.0` gives "1.0" instead of
	//     being resolved to a number first (null still decodes to "");
	//   - a scalar tagged `!!str` is always the string of its source text
	//     (`!!str 007` is "007", `!!str null` is "null"), for any target;
	//   - errors are *YamlError values carrying line and column;
	//   - a yaml.MapSlice or yaml.MapItem target keeps the document's key
	//     order: every key below it keeps its source text as a string, and
	//     nested mappings become yaml.MapSlice too.
	// Targets of type interface{} carry no type information and are decoded
	// as usual. Read decodes the first document of the stream.
	YamlStrict = "YamlStrict"
	// YamlStrictSyntax makes Read reject anchors, aliases, merge keys, tags and
	// multi-document streams. It can be combined with YamlStrict or used alone.
	YamlStrictSyntax = "YamlStrictSyntax"
	// YamlCanonical makes Write produce canonical YAML: struct fields in
	// declaration order, sorted map keys, yaml.MapSlice in slice order,
	// multi-line strings as literal block scalars, two-space block style and
	// fixed quoting rules that do not depend on the YAML library version (see
	// yaml_canonical.go for the exact rules). Its output
	// decodes back to the same value with YamlStrict, and re-encoding a decoded
	// canonical document gives the same bytes.
	YamlCanonical = "YamlCanonical"
)

var yamlmimeTypes = []string{ioutils.MimeTextYAML}

type yamlRW struct {
	options map[string]interface{}
}

func (y *yamlRW) boolOption(key string) bool {
	return boolOption(y.options, key)
}

// Write encodes the given value v into YAML format and writes it to the provided io.Writer w.
// With the YamlCanonical option the output follows fixed canonical rules.
// It returns an error if the encoding process fails.
//
// Parameters:
//
//	v - The value to be encoded into YAML format.
//	w - The io.Writer where the encoded YAML data will be written.
//
// Returns:
//
//	error - An error if the encoding process fails, otherwise nil.
func (y *yamlRW) Write(v interface{}, w io.Writer) error {
	if y.boolOption(YamlCanonical) {
		b, err := encodeCanonicalYAML(v)
		if err != nil {
			return err
		}
		_, err = w.Write(b)
		return err
	}
	encoder := yaml.NewEncoder(w)
	return encoder.Encode(v)
}

// Read reads YAML-encoded data from the provided io.Reader and decodes it into the provided interface{}.
// The YamlStrict and YamlStrictSyntax options enable strict decoding.
// It returns an error if the decoding process fails.
//
// Parameters:
//   - r: An io.Reader from which the YAML data will be read.
//   - v: A pointer to the value where the decoded data will be stored.
//
// Returns:
//   - error: An error if the decoding process fails, otherwise nil.
func (y *yamlRW) Read(r io.Reader, v interface{}) error {
	if rv := reflect.ValueOf(v); rv.Kind() == reflect.Pointer && !rv.IsNil() && rv.Elem().Kind() == reflect.Pointer {
		return y.readIntoPointer(r, rv.Elem())
	}
	return y.read(r, v)
}

// readIntoPointer decodes into p, a pointer the caller passed by address
// (Read(r, &p)). goccy/go-yaml does not handle that shape: it leaves a nil p
// untouched without an error, and mis-decodes nested pointer fields when p is
// set. So p is handled here, as encoding/json does: a null document sets it to
// nil; otherwise each pointer level gets a new value and the document is
// decoded into the innermost one. On error p keeps its previous value.
func (y *yamlRW) readIntoPointer(r io.Reader, p reflect.Value) error {
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	if isNullYAMLDocument(data) {
		p.Set(reflect.Zero(p.Type()))
		return nil
	}
	fresh := reflect.New(p.Type().Elem())
	inner := fresh
	for inner.Elem().Kind() == reflect.Pointer {
		inner.Elem().Set(reflect.New(inner.Elem().Type().Elem()))
		inner = inner.Elem()
	}
	if err := y.read(bytes.NewReader(data), inner.Interface()); err != nil {
		return err
	}
	p.Set(fresh)
	return nil
}

// isNullYAMLDocument reports whether the first document of data is a null.
func isNullYAMLDocument(data []byte) bool {
	file, err := parser.ParseBytes(data, 0)
	if err != nil || len(file.Docs) == 0 {
		return false
	}
	_, null := file.Docs[0].Body.(*ast.NullNode)
	return null
}

func (y *yamlRW) read(r io.Reader, v interface{}) error {
	strict, syntax := y.boolOption(YamlStrict), y.boolOption(YamlStrictSyntax)
	if strict || syntax {
		return yamlStrictRead(r, v, strict, syntax)
	}
	decoder := yaml.NewDecoder(r)
	return decoder.Decode(v)
}

// MimeTypes returns a slice of strings representing the MIME types
// that are supported by the yamlRW codec.
func (y *yamlRW) MimeTypes() []string {
	return yamlmimeTypes
}
