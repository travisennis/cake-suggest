package cakecli

import "testing"

func TestCapBufferExactLimitDoesNotOverflow(t *testing.T) {
	buffer := &capBuffer{limit: 5}
	if _, err := buffer.Write([]byte("abcde")); err != nil {
		t.Fatal(err)
	}
	if buffer.overflow {
		t.Fatal("exact-limit write marked overflow")
	}
	if _, err := buffer.Write([]byte("f")); err != nil {
		t.Fatal(err)
	}
	if !buffer.overflow || buffer.String() != "abcde" {
		t.Fatalf("overflow=%v buffer=%q, want overflow with the head retained", buffer.overflow, buffer.String())
	}
}

func TestTailBufferHandlesWritesLargerThanLimit(t *testing.T) {
	buffer := &tailBuffer{limit: 5}
	if _, err := buffer.Write([]byte("0123456789")); err != nil {
		t.Fatal(err)
	}
	if _, err := buffer.Write([]byte("ab")); err != nil {
		t.Fatal(err)
	}
	if got := buffer.String(); got != "789ab" {
		t.Fatalf("String() = %q, want %q", got, "789ab")
	}
}

func TestTailBufferZeroLimitDiscards(t *testing.T) {
	buffer := &tailBuffer{limit: 0}
	if n, err := buffer.Write([]byte("abc")); err != nil || n != 3 {
		t.Fatalf("Write = (%d, %v), want (3, nil)", n, err)
	}
	if got := buffer.String(); got != "" {
		t.Fatalf("String() = %q, want empty", got)
	}
}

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
