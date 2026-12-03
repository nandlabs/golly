// Package yaml reads and writes YAML 1.2 with the standard library only.
//
// Unmarshal and Marshal use the default rules. Decode and Encode take options:
// strict decoding, limits for untrusted input, canonical output and output
// styles. Decoder and Encoder work on streams of documents.
//
// Struct fields are named by their yaml tag, or else by their name in lower
// case. The tag options are omitempty, inline and flow.
//
// Types can decode and encode themselves with the methods of the interfaces
// Unmarshaler and Marshaler and their variants, or with encoding.TextUnmarshaler
// and encoding.TextMarshaler.
//
// All problems found in a document are reported as *Error, with the path, line
// and column. Decoding never panics, whatever the input.
package yaml
