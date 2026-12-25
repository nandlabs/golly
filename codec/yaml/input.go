package yaml

import (
	"encoding/binary"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// decodeText returns data as UTF-8 text. UTF-16 input is recognized by its byte
// order mark. Text without one is taken as UTF-8.
func decodeText(data []byte) (string, error) {
	if len(data) < 2 {
		return string(data), nil
	}
	var order binary.ByteOrder
	switch {
	case data[0] == 0xff && data[1] == 0xfe:
		order = binary.LittleEndian
	case data[0] == 0xfe && data[1] == 0xff:
		order = binary.BigEndian
	default:
		return string(data), nil
	}
	if len(data)%2 != 0 {
		return "", &Error{Msg: "invalid UTF-16 text: odd number of bytes"}
	}
	var b strings.Builder
	b.Grow(len(data) / 2)
	for i := 2; i < len(data); i += 2 {
		r := rune(order.Uint16(data[i:]))
		if utf16.IsSurrogate(r) {
			low := rune(0)
			if i+3 < len(data) {
				low = rune(order.Uint16(data[i+2:]))
			}
			if r = utf16.DecodeRune(r, low); r == utf8.RuneError {
				return "", &Error{Msg: "invalid UTF-16 text: unpaired surrogate"}
			}
			i += 2
		}
		b.WriteRune(r)
	}
	return b.String(), nil
}
