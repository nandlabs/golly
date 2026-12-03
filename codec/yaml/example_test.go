package yaml_test

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"oss.nandlabs.io/golly/codec/yaml"
)

type server struct {
	Name string   `yaml:"name"`
	Code string   `yaml:"code"`
	Tags []string `yaml:"tags,omitempty,flow"`
}

func Example() {
	var s server
	if err := yaml.Unmarshal([]byte("name: web\ntags:\n- a\n- b\n"), &s); err != nil {
		fmt.Println(err)
	}
	out, _ := yaml.Marshal(s)
	fmt.Print(string(out))
	// Output:
	// name: web
	// code: ""
	// tags: [a, b]
}

func ExampleDecode_strict() {
	var s server
	err := yaml.Decode([]byte("name: web\ncode: 007\n"), &s, yaml.DecodeOptions{Strict: true})
	fmt.Println(s.Code, err)

	err = yaml.Decode([]byte("name: web\ncoed: 007\n"), &s, yaml.DecodeOptions{Strict: true})
	var e *yaml.Error
	if errors.As(err, &e) {
		fmt.Println(e.Path, e.Line, e.Column)
	}
	fmt.Println(err)
	// Output:
	// 007 <nil>
	// $.coed 2 1
	// yaml: line 2, column 1: $.coed: unknown field "coed" in yaml_test.server
}

func ExampleDecoder() {
	d := yaml.NewDecoder(strings.NewReader("name: a\n---\nname: b\n"), yaml.DecodeOptions{})
	for {
		var s server
		err := d.Decode(&s)
		if err == io.EOF {
			break
		}
		if err != nil {
			fmt.Println(err)
			return
		}
		fmt.Println(s.Name)
	}
	// Output:
	// a
	// b
}

func ExampleEncoder() {
	e := yaml.NewEncoder(os.Stdout, yaml.EncodeOptions{IndentSequences: true, Quote: yaml.QuoteSingle})
	_ = e.Encode(map[string]any{"list": []string{"a", "#b"}})
	_ = e.Encode(yaml.MapSlice{{Key: "z", Value: 1}, {Key: "a", Value: 2}})
	// Output:
	// list:
	//   - a
	//   - '#b'
	// ---
	// z: 1
	// a: 2
}
