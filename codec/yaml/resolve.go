package yaml

import (
	"encoding/base64"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// The standard tags that give a scalar its type.
const (
	tagStr       = yamlTagPrefix + "str"
	tagInt       = yamlTagPrefix + "int"
	tagFloat     = yamlTagPrefix + "float"
	tagBool      = yamlTagPrefix + "bool"
	tagNull      = yamlTagPrefix + "null"
	tagBinary    = yamlTagPrefix + "binary"
	tagTimestamp = yamlTagPrefix + "timestamp"
	tagMerge     = yamlTagPrefix + "merge"
)

func isScalarTag(tag string) bool {
	switch tag {
	case tagStr, tagInt, tagFloat, tagBool, tagNull, tagBinary, tagTimestamp:
		return true
	}
	return false
}

// resolvePlain returns the value of an untagged plain scalar: nil, a bool, a
// uint64, an int64 for negative numbers, a float64, or the string itself.
// Numbers may contain '_'; a float needs a '.', so 1e3 is a string.
func resolvePlain(s string) any {
	if s == "" {
		return nil
	}
	switch c := s[0]; {
	case c >= '0' && c <= '9', c == '-', c == '+', c == '.':
		if v := resolveNumber(s); v != nil {
			return v
		}
	case c == '~', c == 'n', c == 'N', c == 't', c == 'T', c == 'f', c == 'F':
		switch s {
		case "~", "null", "Null", "NULL":
			return nil
		case "true", "True", "TRUE":
			return true
		case "false", "False", "FALSE":
			return false
		}
	}
	return s
}

// resolveNumber returns nil when s is not a number.
func resolveNumber(s string) any {
	switch s {
	case ".inf", ".Inf", ".INF":
		return math.Inf(1)
	case "-.inf", "-.Inf", "-.INF":
		return math.Inf(-1)
	case ".nan", ".NaN", ".NAN":
		return math.NaN()
	}
	negative := s[0] == '-'
	digits := s
	if negative || s[0] == '+' {
		digits = s[1:]
	}
	if digits == "" || (digits[0] < '0' || digits[0] > '9') && digits[0] != '.' {
		return nil
	}
	if strings.IndexByte(digits, '_') >= 0 {
		digits = strings.ReplaceAll(digits, "_", "")
	}
	base := 10
	switch {
	case strings.HasPrefix(digits, "0x"):
		base, digits = 16, digits[2:]
	case strings.HasPrefix(digits, "0o"):
		base, digits = 8, digits[2:]
	case strings.HasPrefix(digits, "0b"):
		base, digits = 2, digits[2:]
	case strings.IndexByte(digits, '.') >= 0:
		f, err := strconv.ParseFloat(digits, 64)
		if err != nil {
			return nil
		}
		if negative {
			f = -f
		}
		return f
	case len(digits) > 1 && digits[0] == '0':
		base = 8
	}
	if digits == "" || digits[0] == '+' || digits[0] == '-' {
		return nil
	}
	u, err := strconv.ParseUint(digits, base, 64)
	if err != nil {
		return nil
	}
	if !negative {
		return u
	}
	if u > 1<<63 {
		return nil
	}
	return -int64(u)
}

// yamlWord returns the boolean meant by the YAML 1.1 words yes, no, on, off, y
// and n. They are plain strings in YAML 1.2, so they only count where a bool is
// expected.
func yamlWord(s string) (value, ok bool) {
	switch s {
	case "yes", "Yes", "YES", "on", "On", "ON", "y", "Y":
		return true, true
	case "no", "No", "NO", "off", "Off", "OFF", "n", "N":
		return false, true
	}
	return false, false
}

// resolve returns the Go value of a scalar, as decoded into an any. strict keeps
// the source text of scalars tagged !!str.
func resolve(n *node, strict bool) (any, error) {
	switch n.tag {
	case "":
		if n.style == plainStyle {
			return resolvePlain(n.value), nil
		}
		return n.value, nil
	case tagStr:
		if n.style != plainStyle || strict {
			return n.value, nil
		}
		return textOf(resolvePlain(n.value)), nil
	case tagInt:
		v := resolvePlain(n.value)
		if f, ok := v.(float64); ok && f == math.Trunc(f) {
			v = exactInt(f)
		}
		switch v.(type) {
		case uint64, int64:
			if i, err := strconv.Atoi(textOf(v)); err == nil {
				return i, nil
			}
			return v, nil // too large for an int
		}
	case tagFloat:
		switch f := resolvePlain(n.value).(type) {
		case float64:
			return f, nil
		case uint64:
			return float64(f), nil
		case int64:
			return float64(f), nil
		case string:
			if f, err := strconv.ParseFloat(f, 64); err == nil {
				return f, nil
			}
		}
	case tagBool:
		if b, ok := resolvePlain(n.value).(bool); ok {
			return b, nil
		}
		if b, ok := yamlWord(n.value); ok {
			return b, nil
		}
		if n.value == "1" || n.value == "0" {
			return n.value == "1", nil
		}
	case tagNull:
		if resolvePlain(n.value) == nil {
			return nil, nil
		}
	case tagBinary:
		text := strings.Map(func(r rune) rune {
			if r == ' ' || r == '\n' || r == '\t' {
				return -1
			}
			return r
		}, n.value)
		if b, err := base64.StdEncoding.DecodeString(text); err == nil {
			return b, nil
		}
	case tagTimestamp:
		if t, ok := parseTime(n.value); ok {
			return t, nil
		}
	default: // "!" and application tags
		if n.empty && n.tag != "!" {
			return nil, nil
		}
		return n.value, nil
	}
	return nil, fmt.Errorf("%q is not a valid !!%s", n.value, strings.TrimPrefix(n.tag, yamlTagPrefix))
}

// exactInt returns the integral float f as a uint64 or int64, or f itself when
// it does not fit.
func exactInt(f float64) any {
	if f == 0 {
		return uint64(0) // also for -0
	}
	digits := strconv.FormatFloat(f, 'f', 0, 64)
	if u, err := strconv.ParseUint(digits, 10, 64); err == nil {
		return u
	}
	if i, err := strconv.ParseInt(digits, 10, 64); err == nil {
		return i
	}
	return f
}

// textOf returns a resolved scalar as a string target receives it: numbers in
// decimal, null as "".
func textOf(v any) string {
	switch v := v.(type) {
	case nil:
		return ""
	case string:
		return v
	case uint64:
		return strconv.FormatUint(v, 10)
	case int64:
		return strconv.FormatInt(v, 10)
	case bool:
		return strconv.FormatBool(v)
	case []byte:
		return string(v)
	case time.Time:
		return v.Format(time.RFC3339Nano)
	}
	return fmt.Sprint(v)
}

var timeLayouts = []string{
	"2006-1-2T15:4:5.999999999Z07:00",
	"2006-1-2t15:4:5.999999999Z07:00",
	"2006-1-2 15:4:5.999999999",
	"2006-1-2",
}

func parseTime(s string) (time.Time, bool) {
	for _, layout := range timeLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}
