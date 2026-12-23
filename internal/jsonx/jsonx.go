// Package jsonx provides allocation-free helpers for validating and scanning
// JSON bytes. Callers treat a false result as a fallback signal and let
// encoding/json decide, so the hot path stays fast without drifting from its
// semantics.
package jsonx

import (
	"bytes"
	"encoding/binary"
	"math/bits"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

const (
	lo = 0x0101010101010101
	hi = 0x8080808080808080
	// maxDepth mirrors encoding/json's nesting limit. depth counts containers
	// already open, so callers inside manually parsed objects pass depth 1.
	maxDepth = 10000
)

// SkipSpace returns the first index at or after i that is not JSON whitespace.
func SkipSpace(b []byte, i int) int {
	for i < len(b) {
		c := b[i]
		if c > ' ' {
			return i
		}
		switch c {
		case ' ', '\t', '\n', '\r':
			i++
		default:
			return i
		}
	}
	return i
}

// ScanString validates the JSON string that starts at b[i] (which must be a
// double quote) and returns the index just past its closing quote. The scan
// advances monotonically, so escape-heavy strings stay linear.
func ScanString(b []byte, i int) (int, bool) {
	if i >= len(b) || b[i] != '"' {
		return i, false
	}
	i++
	for {
		for i+8 <= len(b) {
			w := binary.LittleEndian.Uint64(b[i:])
			ctrl := (w - lo*0x20) & ^w & hi
			x := w ^ (lo * '\\')
			bs := (x - lo) & ^x & hi
			q := w ^ (lo * '"')
			quote := (q - lo) & ^q & hi
			mask := ctrl | bs | quote
			if mask == 0 {
				i += 8
				continue
			}
			i += bits.TrailingZeros64(mask) >> 3
			break
		}
		if i >= len(b) {
			return i, false
		}
		switch c := b[i]; {
		case c == '"':
			return i + 1, true
		case c == '\\':
			i++
			if i >= len(b) {
				return i, false
			}
			switch b[i] {
			case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
				i++
			case 'u':
				if i+4 >= len(b) ||
					!isHex(b[i+1]) || !isHex(b[i+2]) ||
					!isHex(b[i+3]) || !isHex(b[i+4]) {
					return i, false
				}
				i += 5
			default:
				return i, false
			}
		case c < 0x20:
			return i, false
		default:
			i++
		}
	}
}

// ScanSimpleString scans a JSON string whose content has no escapes and no
// non-ASCII bytes. It returns the content bounds and the index after the
// closing quote; false means the caller should use ScanString instead.
func ScanSimpleString(b []byte, i int) (contentStart, contentEnd, end int, ok bool) {
	if i >= len(b) || b[i] != '"' {
		return 0, 0, i, false
	}
	contentStart = i + 1
	for j := contentStart; j < len(b); j++ {
		c := b[j]
		switch {
		case c == '"':
			return contentStart, j, j + 1, true
		case c == '\\' || c >= utf8.RuneSelf || c < 0x20:
			return 0, 0, i, false
		}
	}
	return 0, 0, i, false
}

// SkipValue validates the JSON value starting at b[i] and returns the index
// just past it. b[i] must be the first byte of the value, not whitespace.
// depth is the number of enclosing arrays or objects already open at the call
// site (0 for a top-level value).
func SkipValue(b []byte, i, depth int) (int, bool) {
	return skipValue(b, i, depth)
}

func skipValue(b []byte, i, depth int) (int, bool) {
	if i >= len(b) {
		return i, false
	}
	switch b[i] {
	case '"':
		return ScanString(b, i)
	case '{':
		if depth >= maxDepth {
			return i, false
		}
		i = SkipSpace(b, i+1)
		if i < len(b) && b[i] == '}' {
			return i + 1, true
		}
		for {
			if i >= len(b) || b[i] != '"' {
				return i, false
			}
			var ok bool
			i, ok = ScanString(b, i)
			if !ok {
				return i, false
			}
			i = SkipSpace(b, i)
			if i >= len(b) || b[i] != ':' {
				return i, false
			}
			i = SkipSpace(b, i+1)
			i, ok = skipValue(b, i, depth+1)
			if !ok {
				return i, false
			}
			i = SkipSpace(b, i)
			if i >= len(b) {
				return i, false
			}
			switch b[i] {
			case ',':
				i = SkipSpace(b, i+1)
			case '}':
				return i + 1, true
			default:
				return i, false
			}
		}
	case '[':
		if depth >= maxDepth {
			return i, false
		}
		i = SkipSpace(b, i+1)
		if i < len(b) && b[i] == ']' {
			return i + 1, true
		}
		for {
			var ok bool
			i, ok = skipValue(b, i, depth+1)
			if !ok {
				return i, false
			}
			i = SkipSpace(b, i)
			if i >= len(b) {
				return i, false
			}
			switch b[i] {
			case ',':
				i = SkipSpace(b, i+1)
			case ']':
				return i + 1, true
			default:
				return i, false
			}
		}
	case 't':
		return literal(b, i, "true")
	case 'f':
		return literal(b, i, "false")
	case 'n':
		return literal(b, i, "null")
	default:
		return skipNumber(b, i)
	}
}

// FoldEqual reports whether the ASCII key equals lower, ignoring ASCII case.
// lower must contain only lowercase ASCII bytes.
func FoldEqual(key []byte, lower string) bool {
	if len(key) != len(lower) {
		return false
	}
	for i := 0; i < len(key); i++ {
		c := key[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lower[i] {
			return false
		}
	}
	return true
}

// AppendUnquoted appends the decoded JSON string at b[i:] to dst and returns
// the new slice and the index just past the closing quote. Invalid UTF-8 is
// coerced to U+FFFD exactly as encoding/json does.
func AppendUnquoted(b []byte, i int, dst []byte) ([]byte, int, bool) {
	end, ok := ScanString(b, i)
	if !ok {
		return dst, i, false
	}
	dst = appendUnquoted(dst, b[i+1:end-1])
	return dst, end, true
}

// AppendUnquotedToken appends the decoded content of b[start:end], a JSON
// string token that has already been validated by ScanString.
func AppendUnquotedToken(b []byte, start, end int, dst []byte) []byte {
	return appendUnquoted(dst, b[start+1:end-1])
}

func appendUnquoted(dst, raw []byte) []byte {
	for len(raw) > 0 {
		if idx := bytes.IndexByte(raw, '\\'); idx < 0 {
			return appendUTF8(dst, raw)
		} else {
			dst = appendUTF8(dst, raw[:idx])
			raw = raw[idx+1:]
		}
		if len(raw) == 0 {
			return dst
		}
		c := raw[0]
		raw = raw[1:]
		switch c {
		case '"', '\\', '/':
			dst = append(dst, c)
		case 'b':
			dst = append(dst, '\b')
		case 'f':
			dst = append(dst, '\f')
		case 'n':
			dst = append(dst, '\n')
		case 'r':
			dst = append(dst, '\r')
		case 't':
			dst = append(dst, '\t')
		case 'u':
			r := rune(hex4(raw))
			raw = raw[4:]
			if utf16.IsSurrogate(r) {
				if len(raw) >= 6 && raw[0] == '\\' && raw[1] == 'u' {
					if dec := utf16.DecodeRune(r, rune(hex4(raw[2:]))); dec != unicode.ReplacementChar {
						dst = utf8.AppendRune(dst, dec)
						raw = raw[6:]
						continue
					}
				}
				r = unicode.ReplacementChar
			}
			dst = utf8.AppendRune(dst, r)
		}
	}
	return dst
}

// appendUTF8 appends s, replacing invalid UTF-8 bytes with U+FFFD.
func appendUTF8(dst, s []byte) []byte {
	if asciiBytes(s) {
		return append(dst, s...)
	}
	if utf8.Valid(s) {
		return append(dst, s...)
	}
	for len(s) > 0 {
		r, size := utf8.DecodeRune(s)
		dst = utf8.AppendRune(dst, r)
		s = s[size:]
	}
	return dst
}

func asciiBytes(b []byte) bool {
	i := 0
	for ; i+8 <= len(b); i += 8 {
		if binary.LittleEndian.Uint64(b[i:])&hi != 0 {
			return false
		}
	}
	for ; i < len(b); i++ {
		if b[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

func literal(b []byte, i int, want string) (int, bool) {
	end := i + len(want)
	if end > len(b) {
		return i, false
	}
	for k := 0; k < len(want); k++ {
		if b[i+k] != want[k] {
			return i, false
		}
	}
	return end, true
}

func skipNumber(b []byte, i int) (int, bool) {
	if i < len(b) && b[i] == '-' {
		i++
	}
	if i >= len(b) {
		return i, false
	}
	switch {
	case b[i] == '0':
		i++
	case b[i] >= '1' && b[i] <= '9':
		i++
		for i < len(b) && b[i] >= '0' && b[i] <= '9' {
			i++
		}
	default:
		return i, false
	}
	if i < len(b) && b[i] == '.' {
		i++
		if i >= len(b) || b[i] < '0' || b[i] > '9' {
			return i, false
		}
		for i < len(b) && b[i] >= '0' && b[i] <= '9' {
			i++
		}
	}
	if i < len(b) && (b[i] == 'e' || b[i] == 'E') {
		i++
		if i < len(b) && (b[i] == '+' || b[i] == '-') {
			i++
		}
		if i >= len(b) || b[i] < '0' || b[i] > '9' {
			return i, false
		}
		for i < len(b) && b[i] >= '0' && b[i] <= '9' {
			i++
		}
	}
	return i, true
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

func hex4(b []byte) uint32 {
	return uint32(hexVal(b[0]))<<12 | uint32(hexVal(b[1]))<<8 |
		uint32(hexVal(b[2]))<<4 | uint32(hexVal(b[3]))
}

func hexVal(c byte) byte {
	switch {
	case c >= '0' && c <= '9':
		return c - '0'
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10
	default:
		return c - 'A' + 10
	}
}
