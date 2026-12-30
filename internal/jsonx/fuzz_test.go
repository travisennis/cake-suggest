package jsonx

import (
	"encoding/json"
	"testing"
)

func FuzzSkipValueMatchesEncodingJSON(f *testing.F) {
	for _, seed := range []string{
		`null`, `true`, `false`, `0`, `-1.5e+3`, `"a\nb"`, `"a\u00e9"`,
		`[]`, `[1,{"a":null}]`, `{"a":[true,false]}`, `{}`,
		`[`, `{"a":}`, ``, ` `, "\x00",
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		start := SkipSpace(data, 0)
		end, ok := SkipValue(data, start, 0)
		valid := ok && SkipSpace(data, end) == len(data)
		if valid != json.Valid(data) {
			t.Fatalf("SkipValue valid = %v for %q, want %v (ok=%v end=%d)",
				valid, data, json.Valid(data), ok, end)
		}
	})
}

func FuzzScanStringMatchesEncodingJSON(f *testing.F) {
	for _, seed := range []string{
		`""`, `"a"`, `"a\"b"`, `"a\\b"`, `"a\nb"`, `"a\u0041b"`,
		`"a\uD83D\uDE00b"`, `"a\uD800b"`, "\"a\xffb\"", "\"a\x01b\"",
		`"unterminated`, `"a" trailing`,
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) == 0 || data[0] != '"' {
			return
		}
		end, ok := ScanString(data, 0)
		if !ok {
			return
		}
		if end < 2 || end > len(data) {
			t.Fatalf("ScanString returned end=%d for %d bytes", end, len(data))
		}
		token := data[:end]
		if !json.Valid(token) {
			t.Fatalf("ScanString accepted invalid JSON string %q", token)
		}
		var want string
		if err := json.Unmarshal(token, &want); err != nil {
			t.Fatalf("encoding/json rejected scanned string %q: %v", token, err)
		}
		got, end2, ok2 := AppendUnquoted(data, 0, nil)
		if !ok2 || end2 != end || string(got) != want {
			t.Fatalf("AppendUnquoted(%q) = (%q,%d,%v), want (%q,%d,true)",
				token, got, end2, ok2, want, end)
		}
		if gotToken := AppendUnquotedToken(data, 0, end, nil); string(gotToken) != want {
			t.Fatalf("AppendUnquotedToken(%q) = %q, want %q", token, gotToken, want)
		}
	})
}
