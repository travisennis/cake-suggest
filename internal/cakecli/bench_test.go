package cakecli

import "testing"

func BenchmarkTailBufferOverflow(b *testing.B) {
	chunk := make([]byte, 1024)
	for i := range chunk {
		chunk[i] = 'a'
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf := &tailBuffer{limit: 8 << 10}
		for j := 0; j < 1000; j++ {
			if _, err := buf.Write(chunk); err != nil {
				b.Fatal(err)
			}
		}
		_ = buf.String()
	}
}

func BenchmarkCapBuffer(b *testing.B) {
	chunk := make([]byte, 1024)
	for i := range chunk {
		chunk[i] = 'a'
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf := &capBuffer{limit: 4 << 20}
		for j := 0; j < 1000; j++ {
			if _, err := buf.Write(chunk); err != nil {
				b.Fatal(err)
			}
		}
		_ = buf.Bytes()
	}
}

func BenchmarkEnvironmentWith(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = environmentWith("CAKE_DATA_DIR", "/tmp/cake")
	}
}
