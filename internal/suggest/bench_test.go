package suggest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func BenchmarkLoadReuseCapture1MiB(b *testing.B) {
	cacheDir := b.TempDir()
	data := strings.Repeat("x", 1<<20)
	writeTestCaptureB(b, cacheDir, `{"messages":[{"role":"system","content":"`+data+`"}]}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := loadReuseCapture(cacheDir, testSessionID); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkLoadReuseCapture1MiBEscaped(b *testing.B) {
	cacheDir := b.TempDir()
	body := `{"messages":[{"role":"system","content":"` + strings.Repeat(`\n`, 512<<10) + `"}]}`
	writeTestCaptureB(b, cacheDir, body)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := loadReuseCapture(cacheDir, testSessionID); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkNormalizeSuggestion(b *testing.B) {
	text := "  \"Suggestion: Add a regression test for the retry path and verify the cache behavior.\n  "
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, ok := NormalizeSuggestion(text); !ok {
			b.Fatal("invalid")
		}
	}
}

func BenchmarkNormalizeSuggestionLong(b *testing.B) {
	text := strings.Repeat("word ", 300)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		NormalizeSuggestion(text)
	}
}

func writeTestCaptureB(b *testing.B, cacheDir, body string) {
	b.Helper()
	capture := map[string]any{
		"version":    captureVersion,
		"session_id": testSessionID,
		"task_id":    testTaskID,
		"profile":    nil,
		"provider_identity": map[string]any{
			"model":        "test-model",
			"model_config": "test-config",
		},
		"backend": "chat_completions",
	}
	setCaptureBody(capture, body)
	encoded, err := json.Marshal(capture)
	if err != nil {
		b.Fatal(err)
	}
	dir := filepath.Join(cacheDir, "session-requests")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, testSessionID+".json"), encoded, 0o600); err != nil {
		b.Fatal(err)
	}
}
