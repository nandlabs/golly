package codec

import (
	"io"

	"oss.nandlabs.io/golly/codec/yaml"
	"oss.nandlabs.io/golly/ioutils"
)

// YamlError is returned by the YAML codec. It locates the problem in the source
// document. When a read fails on more than one key, as it can with YamlStrict,
// the returned error joins one YamlError per problem (use errors.As to get the
// first).
type YamlError = yaml.Error

// YAML codec options, set with Codec.SetOption or passed to Get. They are bool
// and default to false, unless noted otherwise. A value of another type is
// ignored.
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
	// fixed quoting rules (see codec/yaml/encode.go for the exact rules). Its
	// output decodes back to the same value with YamlStrict, and re-encoding a
	// decoded canonical document gives the same bytes. It cannot be combined
	// with the output options below.
	YamlCanonical = "YamlCanonical"
	// YamlMaxDepth (int) limits how deep the document may be nested. The default
	// is 1,000.
	YamlMaxDepth = "YamlMaxDepth"
	// YamlMaxExpansion (int) limits how many values merge keys and aliases may
	// add where they have to be written out. The default grows with the input.
	YamlMaxExpansion = "YamlMaxExpansion"
	// YamlIndent (int, from 2 to 9) is the number of spaces by which Write
	// indents mappings. The default is 2.
	YamlIndent = "YamlIndent"
	// YamlIndentSequences makes Write indent sequences below their key.
	YamlIndentSequences = "YamlIndentSequences"
	// YamlDocumentStart makes Write begin with "---".
	YamlDocumentStart = "YamlDocumentStart"
	// YamlQuoteSingle makes Write use single quotes for strings that need
	// quotes, except those that need escape sequences.
	YamlQuoteSingle = "YamlQuoteSingle"
)

var yamlmimeTypes = []string{ioutils.MimeTextYAML}

type yamlRW struct {
	options map[string]interface{}
}

func (y *yamlRW) boolOption(key string) bool {
	return boolOption(y.options, key)
}

func (y *yamlRW) intOption(key string) int {
	n, _ := y.options[key].(int)
	return n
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
	o := yaml.EncodeOptions{
		Canonical:       y.boolOption(YamlCanonical),
		Indent:          y.intOption(YamlIndent),
		IndentSequences: y.boolOption(YamlIndentSequences),
		DocumentStart:   y.boolOption(YamlDocumentStart),
	}
	if y.boolOption(YamlQuoteSingle) {
		o.Quote = yaml.QuoteSingle
	}
	return yaml.NewEncoder(w, o).Encode(v)
}

// Read reads YAML-encoded data from the provided io.Reader and decodes it into the provided interface{}.
// The YamlStrict and YamlStrictSyntax options enable strict decoding.
// It returns an error if the decoding process fails, and io.EOF if there is no document.
//
// Parameters:
//   - r: An io.Reader from which the YAML data will be read.
//   - v: A pointer to the value where the decoded data will be stored.
//
// Returns:
//   - error: An error if the decoding process fails, otherwise nil.
func (y *yamlRW) Read(r io.Reader, v interface{}) error {
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	return yaml.Decode(data, v, yaml.DecodeOptions{
		Strict:       y.boolOption(YamlStrict),
		StrictSyntax: y.boolOption(YamlStrictSyntax),
		MaxDepth:     y.intOption(YamlMaxDepth),
		MaxExpansion: y.intOption(YamlMaxExpansion),
	})
}

// MimeTypes returns a slice of strings representing the MIME types
// that are supported by the yamlRW codec.
func (y *yamlRW) MimeTypes() []string {
	return yamlmimeTypes
}
