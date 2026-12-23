package replay

import (
	"strconv"
	"strings"
	"testing"
)

func benchReplayData(messages int) []byte {
	var b strings.Builder
	b.Grow(messages * 300)
	b.WriteString(`{"type":"session_meta","format_version":4,"session_id":"aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa","working_directory":"/tmp/project"}` + "\n")
	b.WriteString(`{"type":"task_start","session_id":"aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa","task_id":"task-one"}` + "\n")
	for i := 0; i < messages; i++ {
		b.WriteString(`{"type":"message","id":`)
		b.WriteString(strconv.Itoa(i))
		b.WriteString(`,"role":"assistant","content":"Here is a moderately long assistant message with some details and a tool call result that we do not need for metadata parsing at all, repeated to look like a real session.","timestamp":"2026-12-04T12:34:56Z"}` + "\n")
	}
	b.WriteString(`{"type":"task_complete","session_id":"aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa","task_id":"task-one"}` + "\n")
	return []byte(b.String())
}

func BenchmarkParseLarge(b *testing.B) {
	data := benchReplayData(180000) // ~47 MiB of NDJSON
	b.SetBytes(int64(len(data)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := Parse(data, testSessionID); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkParseSmall(b *testing.B) {
	data := benchReplayData(10)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := Parse(data, testSessionID); err != nil {
			b.Fatal(err)
		}
	}
}
