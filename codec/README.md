## Codec

Codec provides a unified interface for interacting with multiple formats along with validation

---

- [Installation](#installation)
- [Supported Formats](#supported--formats)
- [Codec](#codec-usage)
    - [Supported Formats](#supported--formats)
- [Examples](#examples)
  - [Basic Example](#basic-example)
  - [Advanced Example](#advanced-example)
  - [Validation Example](#validation-example)
  - [Strict YAML](#strict-yaml)
  - [YAML output and limits](#yaml-output-and-limits)

---

### Installation

```bash
go get oss.nandlabs.io/golly/codec
```

### Usage

It comes with a simple usage as explained below, just import the package, and you are good to go.

### Codec Usage

#### Supported  Formats

| Format |  Status   |
|:-------|:---------:|
| JSON   | Completed |
| YAML   | Completed |
| XML    | Completed |

### Examples

#### Advanced Example

1. JSON Codec - Encode struct
```go
package main

import (
  "bytes"
  "fmt"
  codec "oss.nandlabs.io/golly/codec"
)

type Message struct {
  Name string `json:"name"`
  Body string `json:"body"`
  Time int64  `json:"time"`
}

func main() {
  m := Message{"TestUser", "Hello", 123124124}
  
  cd, _ := codec.Get("application/json", nil)
  buf := new(bytes.Buffer)
  if err := cd.Write(m, buf); err != nil {
    fmt.Errorf("error in write: %d", err)
  }
  // use buf in the application
}
```

#### Validation Example

```go
package main

import(
  "bytes"
  "fmt"
  codec "oss.nandlabs.io/golly/codec"
)

//Message - add validations for the fields, codec internally validates the struct
type Message struct {
  Name string `json:"name" constraints:"min-length=5"`
  Body string `json:"body" constraints:"max-length=50"`
  Time int64  `json:"time" constraints:"min=10"`
}

func main() {
  m := Message{"TestUser", "Hello", 123124124}
  c, _ := codec.Get("application/json", nil)
  buf := new(bytes.Buffer)
  if err := c.Write(m, buf); err != nil {
    fmt.Errorf("error in write: %d", err)
  }
}
```

#### Strict YAML

The YAML codec has opt-in options for callers that need exact round-trips.
All are `bool` and default to `false`.

| Option             | Effect                                                                                                                                                                                 |
|:-------------------|:---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| `YamlStrict`       | Read rejects keys the target struct does not declare (with key path, line and column), and a plain scalar decoded into a `string` keeps its source text: `code: 007` gives `"007"`, not `"7"`. A `yaml.MapSlice` target keeps key order and key text. |
| `YamlStrictSyntax` | Read rejects anchors, aliases, merge keys, tags and multi-document streams.                                                                                                           |
| `YamlCanonical`    | Write emits canonical YAML: struct field order, sorted map keys, `yaml.MapSlice` in slice order, multi-line strings as literal blocks (`\|-`, `\|`, `\|+`), fixed two-space layout and quoting rules that never change. |

In every mode, errors are `*codec.YamlError` values with `Path`, `Line` and `Column`.
A `null` value still decodes to the zero value, and `interface{}` targets are decoded as usual.

Use `yaml.MapSlice` (from [`oss.nandlabs.io/golly/codec/yaml`](yaml/README.md)) where key order is data, such as table columns.
Under `YamlStrict`, every key below a `MapSlice` is kept as written (`007:` stays `"007"`) and nested mappings are `MapSlice` too; scalar values are resolved as for `interface{}`.
`YamlCanonical` writes it in slice order, with every key written as a string (`0` as `"0"`), so a decoded document re-encodes to the same bytes:

```go
cols := yaml.MapSlice{{Key: "zeta", Value: 1}, {Key: "alpha", Value: "a\nb"}}
// zeta: 1
// alpha: |-
//   a
//   b
```

A multi-line string is written as a literal block unless it cannot be one (a line ending in a space, a tab or another control character, or no non-empty line); it is then double-quoted.

```go
package main

import (
  "errors"
  "fmt"

  codec "oss.nandlabs.io/golly/codec"
)

type Config struct {
  Code    string `yaml:"code"`
  Version string `yaml:"version"`
}

func main() {
  c := codec.YamlCodec()
  c.SetOption(codec.YamlStrict, true)
  c.SetOption(codec.YamlStrictSyntax, true)
  c.SetOption(codec.YamlCanonical, true)

  var cfg Config
  err := c.DecodeString("code: 007\nversion: 1.0\n", &cfg)
  fmt.Println(cfg.Code, cfg.Version, err) // 007 1.0 <nil>

  err = c.DecodeString("code: a\nverison: 1\n", &cfg)
  var ye *codec.YamlError
  if errors.As(err, &ye) {
    fmt.Println(ye.Path, ye.Line, ye.Column) // $.verison 2 1
  }

  out, _ := c.EncodeToString(cfg)
  fmt.Print(out) // code: "007"\nversion: "1.0"\n
}
```

#### YAML output and limits

| Option                | Type   | Effect                                                                                                             |
|:----------------------|:-------|:-------------------------------------------------------------------------------------------------------------------|
| `YamlIndent`          | `int`  | Spaces by which Write indents mappings, from 2 to 9. The default is 2.                                             |
| `YamlIndentSequences` | `bool` | Write indents sequences below their key.                                                                           |
| `YamlDocumentStart`   | `bool` | Write begins with `---`.                                                                                           |
| `YamlQuoteSingle`     | `bool` | Write uses single quotes for strings that need quotes, except those that need escape sequences.                    |
| `YamlMaxDepth`        | `int`  | How deep a document that is read may be nested. The default is 1,000.                                              |
| `YamlMaxExpansion`    | `int`  | How many values merge keys and aliases may add while reading. The default grows with the size of the document.     |

The output options cannot be combined with `YamlCanonical`.

The codec reads the first document of a stream. To read or write several documents, use [`codec/yaml`](yaml/README.md) directly; it also describes struct tags, custom types and how values are resolved.
