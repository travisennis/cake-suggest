package cakecli

import "testing"

func TestTailBufferWrapsAcrossWrites(t *testing.T) {
	buffer := &tailBuffer{limit: 5}
	for _, part := range []string{"123", "45", "67", "890"} {
		if _, err := buffer.Write([]byte(part)); err != nil {
			t.Fatal(err)
		}
	}
	if got := buffer.String(); got != "67890" {
		t.Fatalf("String() = %q, want %q", got, "67890")
	}

	small := &tailBuffer{limit: 3}
	if _, err := small.Write([]byte("abc")); err != nil {
		t.Fatal(err)
	}
	if _, err := small.Write([]byte("d")); err != nil {
		t.Fatal(err)
	}
	if got := small.String(); got != "bcd" {
		t.Fatalf("String() = %q, want %q", got, "bcd")
	}
}
