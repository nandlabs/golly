package yaml

import (
	"encoding/json"
	"io"
	"os"
	"testing"
)

func loadRows(t *testing.T, name string) [][]string {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	var rows [][]string
	if err := json.Unmarshal(data, &rows); err != nil {
		t.Fatal(err)
	}
	return rows
}

func compatDecode(target, doc string) (out string) {
	p := compatTargets[target]()
	switch err := Decode([]byte(doc), p, DecodeOptions{}); err {
	case nil:
		return compatDump(p)
	case io.EOF:
		return "EOF"
	default:
		return "error"
	}
}

func compatEncode(v any) string {
	out, err := Marshal(v)
	if err != nil {
		return "error"
	}
	return string(out)
}

// loadChanges returns the results that deliberately differ from the recorded
// ones. Each row names the case, its result now and the reason.
func loadChanges(t *testing.T, name string) map[string][]string {
	changes := map[string][]string{}
	for _, r := range loadRows(t, name) {
		changes[r[0]+"\x00"+r[1]] = r[2:]
	}
	return changes
}

// TestCompatDecode checks that decoding gives what it gave in golly v1.9.0,
// except for the cases in compat-decode-changes.json.
func TestCompatDecode(t *testing.T) {
	changes := loadChanges(t, "compat-decode-changes.json")
	recorded := loadRows(t, "compat-decode.json")
	for _, r := range recorded {
		id := r[0] + "\x00" + r[1]
		want, why := r[2], "unchanged"
		if c, ok := changes[id]; ok {
			want, why = c[0], c[1]
			delete(changes, id)
		}
		if got := compatDecode(r[0], r[1]); got != want {
			t.Errorf("%q into %s (%s):\n got %s\nwant %s", r[1], r[0], why, got, want)
		}
	}
	for id := range changes {
		t.Errorf("change for an unknown case: %q", id)
	}
}

// TestCompatEncode does the same for the default output style.
func TestCompatEncode(t *testing.T) {
	changes := loadChanges(t, "compat-encode-changes.json")
	recorded := map[string]string{}
	for _, r := range loadRows(t, "compat-encode.json") {
		recorded[r[0]] = r[1]
	}
	compatEncodeCases(func(name string, v any) {
		want, why := recorded[name], "unchanged"
		if c, ok := changes[name+"\x00"]; ok {
			want, why = c[0], c[1]
			delete(changes, name+"\x00")
		}
		if got := compatEncode(v); got != want {
			t.Errorf("%s (%s):\n got %q\nwant %q", name, why, got, want)
		}
	})
	for id := range changes {
		t.Errorf("change for an unknown case: %q", id)
	}
}
