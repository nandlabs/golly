## YAML

Package `yaml` reads and writes YAML 1.2. It uses only the Go standard library. Most applications use it through [`codec`](../README.md); use it directly for ordered maps, streams of documents and the options below.

```go
import "oss.nandlabs.io/golly/codec/yaml"
```

### Functions

| Function | Purpose |
|:---|:---|
| `Unmarshal`, `Marshal` | Default rules. `Unmarshal` leaves the value unchanged for empty input. |
| `Decode`, `Encode` | With options. `Decode` reads the first document and returns `io.EOF` if there is none. |
| `NewDecoder`, `NewEncoder` | Streams, one document per call |
| `DecodeAll`, `EncodeAll` | All documents of a stream, into or from a slice |

### Reading

| `DecodeOptions` | Effect |
|:---|:---|
| `Strict` | Rejects keys the struct does not declare, keeps the source text of plain scalars in strings (`007` stays `"007"`), reports all errors, and changes the target only when there is none |
| `StrictSyntax` | Rejects anchors, aliases, merge keys and tags. `Decode` also rejects more than one document. |
| `MaxDepth` | How deep collections may be nested. The default is 1,000. |
| `MaxExpansion` | How many values merge keys and aliases may add. The default grows with the size of the document. |

A value decoded into `any` gets one of these types:

| YAML | Go |
|:---|:---|
| `12`, `0x1F`, `0o17`, `017`, `0b11`, `1_000` | `uint64` |
| `-12` | `int64` |
| `1.5`, `.inf`, `.nan` | `float64` |
| `true`, `false` | `bool` |
| `null`, `~`, nothing | `nil` |
| A mapping | `map[string]any` |
| A sequence | `[]any` |
| Everything else, including `yes`, `1e3` and `2001-12-14` | `string` |

`yes`, `no`, `on`, `off`, `y` and `n` are accepted where the target is a `bool`. Files in UTF-16 are read when they start with a byte order mark.

Errors are `*yaml.Error` values with `Path`, `Line` and `Column`:

```
yaml: line 4, column 5: $.columns[0].cod: unknown field "cod" in main.Column
```

### Writing

| `EncodeOptions` | Effect |
|:---|:---|
| `Canonical` | A fixed style that gives the same bytes for the same data. It cannot be combined with the other options. |
| `Indent` | Spaces by which mappings are indented, from 2 to 9. The default is 2. |
| `IndentSequences` | Indents sequences below their key |
| `DocumentStart` | Begins every document with `---` |
| `Quote` | `QuoteDouble` (the default) or `QuoteSingle`. Strings that need escape sequences always get double quotes. |

Strings that are not valid UTF-8 are written as `!!binary` and read back unchanged. The canonical style returns an error for them.

### Struct tags

```go
type Config struct {
  Name   string            `yaml:"name"`
  Notes  string            `yaml:"notes,omitempty"` // left out when empty
  Ports  []int             `yaml:"ports,flow"`      // ports: [80, 443]
  Common `yaml:",inline"`                           // its fields belong to Config
  Rest   map[string]string `yaml:",inline"`         // keys no field declares
  Secret string            `yaml:"-"`               // ignored
}
```

### Ordered maps

`MapSlice` keeps the order of keys, when reading and when writing. With `Strict`, mappings inside it are `MapSlice` values too, and all keys are strings as written. `MapItem` is one entry.

### Custom types

| Method | Called with, or returns |
|:---|:---|
| `UnmarshalYAML(func(any) error) error` | A function that decodes the value into another one |
| `UnmarshalYAML([]byte) error` | The value as YAML text |
| `MarshalYAML() (any, error)` | The value to write instead |
| `MarshalYAML() ([]byte, error)` | The YAML text to write |

Each may also take a `context.Context` as its first argument. `encoding.TextUnmarshaler` and `encoding.TextMarshaler` are supported as well.

### Differences from the YAML specification

- `{a:1}`, without a space after the colon, means `a` = 1.
- The closing `]` or `}` of a collection that spans lines may be at the column of its parent.
- `[-]` contains the string `-`.
- `1e3` is text unless the target is a number, and `017` is octal.
- In `any`, mapping keys become strings.

The package is tested against the [YAML test suite](https://github.com/yaml/yaml-test-suite). The remaining exceptions are listed in [suite_test.go](suite_test.go) with their reasons.

### Not supported

Reading or keeping comments, a public syntax tree, and writing anchors and aliases: shared data is written out in full.
