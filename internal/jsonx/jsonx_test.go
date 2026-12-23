package jsonx

import (
	"bytes"
	"encoding/json"
	"math/rand"
	"strings"
	"testing"
)

func TestSkipValueDifferential(t *testing.T) {
	corpus := []string{
		`null`, `true`, `false`, `0`, `-0`, `1`, `-1`, `1.5`, `1e5`, `1E+5`, `1e-5`, `0.0`,
		`01`, `1.`, `.1`, `+1`, `-`, `--1`, `1e`, `1e+`, `NaN`, `Infinity`,
		`""`, `"a"`, `"a\"b"`, `"a\\b"`, `"a\nb"`, `"a\tb"`, `"a\u0041b"`,
		`"a\uD83D\uDE00b"`, `"a\uD800b"`, "\"a\\'b\"", "\"a\x01b\"", "\"a\x7fb\"",
		"\"a\xffb\"", `"a`, `a"`,
		`[]`, `[1]`, `[1,2]`, `[1,]`, `[,1]`, `[1 2]`, `[ ]`, `[[]]`, `[{"a":1}]`,
		`{}`, `{"a":1}`, `{"a":1,}`, `{a:1}`, `{"a" 1}`, `{"a":}`, `{"a":1 "b":2}`,
		`{"a":null}`, `{"a":[1,{"b":"c"}]}`,
		`1 2`, `null x`, `{"a":1} x`, ` {"a":1} `, "\t\r\n{} \n", `{"a":1}{"b":2}`,
		`[[[[[[[[[[1]]]]]]]]]]`,
	}
	check := func(b []byte) {
		t.Helper()
		i := SkipSpace(b, 0)
		end, ok := SkipValue(b, i, 0)
		valid := ok && SkipSpace(b, end) == len(b)
		if valid != json.Valid(b) {
			t.Fatalf("JSON validity = %v for %q, want %v (ok=%v end=%d)", valid, b, json.Valid(b), ok, end)
		}
	}
	for _, s := range corpus {
		check([]byte(s))
	}

	rng := rand.New(rand.NewSource(1))
	alphabet := []byte(`{}[],:"\\/bfnrtu0123456789-+.eE truefalsn` + "\t\r\n" + `abcXYZ` + "\x01\x1f\x7f\xff")
	seeds := []string{
		`{"a":[1,2,{"b":"c"}],"d":null}`,
		`["x",true,false,-1.2e3,"\u0041\n"]`,
		`"hello \"world\" \\ \u00e9"`,
	}
	for i := 0; i < 5000; i++ {
		var b []byte
		if i%2 == 0 {
			b = make([]byte, rng.Intn(40))
			for j := range b {
				b[j] = alphabet[rng.Intn(len(alphabet))]
			}
		} else {
			b = []byte(seeds[rng.Intn(len(seeds))])
			for k := 0; k < 1+rng.Intn(3) && len(b) > 0; k++ {
				pos := rng.Intn(len(b))
				switch rng.Intn(3) {
				case 0:
					b[pos] = alphabet[rng.Intn(len(alphabet))]
				case 1:
					b = append(b[:pos], b[pos+1:]...)
				case 2:
					b = append(b[:pos], append([]byte{alphabet[rng.Intn(len(alphabet))]}, b[pos:]...)...)
				}
			}
		}
		check(b)
	}
}

func TestStringDifferential(t *testing.T) {
	corpus := []string{
		`""`, `"a"`, `"a\"b"`, `"a\\b"`, `"a\/b"`, `"a\bb"`, `"a\fb"`, `"a\nb"`,
		`"a\rb"`, `"a\tb"`, `"a\u0041b"`, `"a\u00e9b"`, `"a\uD83D\uDE00b"`,
		`"a\uD800b"`, `"a\uDC00b"`, `"a\uD800\u0041b"`, `"a\ub"`, `"a\uzzzzb"`,
		`"a\'b"`, `"a\xb"`, "\"a\x01b\"", "\"a\x7fb\"", "\"a\xffb\"",
		"\"a\xc3\xa9b\"", "\"a\xc3b\"", `"unterminated`, "\"a\nb\"",
	}
	check := func(tok []byte) {
		t.Helper()
		end, ok := ScanString(tok, 0)
		if !ok {
			for k := 1; k <= len(tok); k++ {
				if json.Valid(tok[:k]) && tok[0] == '"' {
					t.Fatalf("ScanString(%q) rejected valid token %q", tok, tok[:k])
				}
			}
			return
		}
		if end > len(tok) || !json.Valid(tok[:end]) {
			t.Fatalf("ScanString(%q) accepted invalid token %q", tok, tok[:end])
		}
		var want string
		if err := json.Unmarshal(tok[:end], &want); err != nil {
			t.Fatal(err)
		}
		got, end2, ok2 := AppendUnquoted(tok, 0, nil)
		if !ok2 || end2 != end || string(got) != want {
			t.Fatalf("AppendUnquoted(%q) = (%q,%d,%v), want (%q,%d,true)",
				tok, got, end2, ok2, want, end)
		}
		if gotTok := AppendUnquotedToken(tok, 0, end, nil); string(gotTok) != want {
			t.Fatalf("AppendUnquotedToken(%q) = %q, want %q", tok, gotTok, want)
		}
	}
	for _, s := range corpus {
		check([]byte(s))
	}

	rng := rand.New(rand.NewSource(2))
	parts := []string{
		`a`, `\n`, `\"`, `\\`, `\/`, `\b`, `\f`, `\r`, `\t`, `\u0041`, `\u00e9`,
		`\uD83D\uDE00`, `\uD800`, `\uDC00`, `\uD83D`, `\uzzzz`, `\'`, "\x01",
		"\x7f", "\xff", "\xc3\xa9", "\xc3",
	}
	for i := 0; i < 5000; i++ {
		var content []byte
		for j := 0; j < rng.Intn(6); j++ {
			content = append(content, parts[rng.Intn(len(parts))]...)
		}
		tok := append(append([]byte{'"'}, content...), '"')
		check(tok)
	}
}

func TestScanSimpleString(t *testing.T) {
	inputs := []string{
		`"abc"`, `""`, `"a\"b"`, `"a\u0041b"`, "\"a\xffb\"", "\"a\x01b\"",
		`"abc`, `abc`, `"a\\b"`,
	}
	for _, s := range inputs {
		b := []byte(s)
		cs, ce, end, ok := ScanSimpleString(b, 0)
		want := len(b) >= 2 && b[0] == '"' && b[len(b)-1] == '"'
		if want {
			for i := 1; i < len(b)-1; i++ {
				c := b[i]
				if c == '\\' || c >= 0x80 || c < 0x20 {
					want = false
					break
				}
			}
		}
		if ok != want {
			t.Fatalf("ScanSimpleString(%q) ok = %v, want %v", s, ok, want)
		}
		if ok && (string(b[cs:ce]) != s[1:len(s)-1] || end != len(b)) {
			t.Fatalf("ScanSimpleString(%q) = (%d,%d,%d)", s, cs, ce, end)
		}
	}
}

func TestSkipValueDepth(t *testing.T) {
	for _, enclosing := range []int{0, 1, 2} {
		for _, nested := range []int{9998, 9999, 10000, 10001} {
			values := []string{
				strings.Repeat("[", nested) + "1" + strings.Repeat("]", nested),
				strings.Repeat(`{"a":`, nested) + "1" + strings.Repeat("}", nested),
			}
			for _, value := range values {
				wrapped := strings.Repeat("[", enclosing) + value + strings.Repeat("]", enclosing)
				end, ok := SkipValue([]byte(value), 0, enclosing)
				got := ok && end == len(value)
				if want := json.Valid([]byte(wrapped)); got != want {
					t.Fatalf("enclosing=%d nested=%d: valid = %v, want %v", enclosing, nested, got, want)
				}
			}
		}
	}
}

func TestScanStringEscapedLong(t *testing.T) {
	tok := []byte(`"` + strings.Repeat(`\n`, 1<<16) + `"`)
	end, ok := ScanString(tok, 0)
	if !ok || end != len(tok) {
		t.Fatalf("ScanString = (%d, %v), want (%d, true)", end, ok, len(tok))
	}
	got, end, ok := AppendUnquoted(tok, 0, nil)
	if !ok || end != len(tok) || !bytes.Equal(got, bytes.Repeat([]byte{'\n'}, 1<<16)) {
		t.Fatalf("AppendUnquoted failed for %d escapes (ok=%v, end=%d, len=%d)", 1<<16, ok, end, len(got))
	}
}
