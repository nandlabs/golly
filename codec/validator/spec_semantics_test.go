package validator_test

import (
	"testing"

	"oss.nandlabs.io/golly/codec/validator"
	"oss.nandlabs.io/golly/data"
)

// Bounds follow JSON Schema and XML Schema: min/max (minimum/maximum,
// minInclusive/maxInclusive) and min-length/max-length are inclusive;
// exclusiveMin/exclusiveMax are strict. Length counts characters.

type age int

func TestNumericBoundsFollowSchemaSpecs(t *testing.T) {
	sv := validator.NewStructValidator()
	type bounds struct {
		Min   int     `constraints:"min=10"`
		Max   int     `constraints:"max=50"`
		XMin  int     `constraints:"exclusiveMin=10"`
		XMax  int     `constraints:"exclusiveMax=50"`
		I8    int8    `constraints:"min=-5"`
		U     uint    `constraints:"max=7"`
		U16   uint16  `constraints:"min=1"`
		F32   float32 `constraints:"exclusiveMax=1.5"`
		F64   float64 `constraints:"min=0.25"`
		Named age     `constraints:"min=18"`
		Ptr   *int    `constraints:"max=3"`
	}
	three, four := 3, 4
	valid := bounds{Min: 10, Max: 50, XMin: 11, XMax: 49, I8: -5, U: 7, U16: 1, F32: 1.25, F64: 0.25, Named: 18, Ptr: &three}
	if err := sv.Validate(valid); err != nil {
		t.Fatalf("values on inclusive bounds rejected: %v", err)
	}
	cases := []struct {
		name string
		mut  func(*bounds)
		want string
	}{
		{"min below", func(b *bounds) { b.Min = 9 }, "min value validation failed for field Min"},
		{"max above", func(b *bounds) { b.Max = 51 }, "max value validation failed for field Max"},
		{"exclusiveMin on bound", func(b *bounds) { b.XMin = 10 }, "exclusive min validation failed for field XMin"},
		{"exclusiveMax on bound", func(b *bounds) { b.XMax = 50 }, "exclusive max validation failed for field XMax"},
		{"int8 below", func(b *bounds) { b.I8 = -6 }, "min value validation failed for field I8"},
		{"uint above", func(b *bounds) { b.U = 8 }, "max value validation failed for field U"},
		{"uint16 below", func(b *bounds) { b.U16 = 0 }, "min value validation failed for field U16"},
		{"float32 exclusiveMax on bound", func(b *bounds) { b.F32 = 1.5 }, "exclusive max validation failed for field F32"},
		{"float64 below", func(b *bounds) { b.F64 = 0.2 }, "min value validation failed for field F64"},
		{"named int type below", func(b *bounds) { b.Named = 17 }, "min value validation failed for field Named"},
		{"pointer above", func(b *bounds) { b.Ptr = &four }, "max value validation failed for field Ptr"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := valid
			tc.mut(&b)
			err := sv.Validate(b)
			if err == nil || err.Error() != tc.want {
				t.Errorf("got %v, want %q", err, tc.want)
			}
		})
	}
	nilPtr := valid
	nilPtr.Ptr = nil
	if err := sv.Validate(nilPtr); err != nil {
		t.Errorf("nil pointer is absent, not checked: %v", err)
	}
	type badParam struct {
		N int8 `constraints:"min=300"`
	}
	if err := sv.Validate(badParam{}); err == nil || err.Error() != "invalid constraint checkMin with value '300' for field N" {
		t.Errorf("out-of-range bound: got %v", err)
	}
}

func TestLengthBoundsFollowSchemaSpecs(t *testing.T) {
	sv := validator.NewStructValidator()
	type lengths struct {
		Name string  `constraints:"min-length=5"`
		Code string  `constraints:"max-length=4"`
		Opt  *string `constraints:"min-length=2"`
	}
	cases := []struct {
		name string
		v    lengths
		want string
	}{
		{"exactly min and max", lengths{Name: "abcde", Code: "abcd"}, ""},
		{"one below min", lengths{Name: "abcd", Code: "ab"}, "min-length validation failed for field Name"},
		{"one above max", lengths{Name: "abcdef", Code: "abcde"}, "max-length validation failed for field Code"},
		// Characters, not bytes: "héllo" is 5 characters (6 bytes), "日本語の" 4 (12 bytes).
		{"multi-byte min", lengths{Name: "héllo", Code: "ab"}, ""},
		{"multi-byte max", lengths{Name: "abcde", Code: "日本語の"}, ""},
		{"multi-byte max above", lengths{Name: "abcde", Code: "日本語の本"}, "max-length validation failed for field Code"},
		{"emoji counts once", lengths{Name: "ab😀de", Code: "😀😀😀😀"}, ""},
		{"nil pointer is absent", lengths{Name: "abcde", Code: "a", Opt: nil}, ""},
		{"pointer checked", lengths{Name: "abcde", Code: "a", Opt: strPtr("x")}, "min-length validation failed for field Opt"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := sv.Validate(tc.v)
			got := ""
			if err != nil {
				got = err.Error()
			}
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func strPtr(s string) *string { return &s }

func TestJSONSchemaLengthCountsCharacters(t *testing.T) {
	minL, maxL := 5, 4
	schema := &data.Schema{
		Type: "object",
		Properties: map[string]*data.Schema{
			"name": {Type: "string", MinLength: &minL},
			"code": {Type: "string", MaxLength: &maxL},
		},
	}
	cs, err := validator.CompileSchema(schema)
	if err != nil {
		t.Fatal(err)
	}
	if err := cs.Validate(map[string]any{"name": "héllo", "code": "日本語の"}); err != nil {
		t.Errorf("5 and 4 characters rejected: %v", err)
	}
	if err := cs.Validate(map[string]any{"name": "héll", "code": "日本語の本"}); err == nil {
		t.Error("4 and 5 characters accepted")
	}
}
