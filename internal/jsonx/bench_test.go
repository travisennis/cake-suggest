package jsonx

import (
	"strings"
	"testing"
)

func BenchmarkScanStringEscaped(b *testing.B) {
	tok := []byte(`"` + strings.Repeat(`\n`, 512<<10) + `"`) // 1 MiB of escapes
	b.SetBytes(int64(len(tok)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		end, ok := ScanString(tok, 0)
		if !ok || end != len(tok) {
			b.Fatalf("ScanString = (%d, %v), want (%d, true)", end, ok, len(tok))
		}
	}
}
