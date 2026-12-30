// Package replay reads session metadata from Cake's documented read-only
// replay stream.
//
// The stream is the only session source this tool is allowed to read. It
// supplies the identity and working directory needed to run a suggestion call,
// and the latest task id needed to tell whether a request capture still
// belongs to the session's newest task. The conversation itself is never
// projected here: exact request reuse sends the captured body instead.
package replay

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/travisennis/cake-suggest/internal/jsonx"
)

// maxDiagnosticFieldBytes bounds any untrusted replay field placed in an
// error message so a malformed stream cannot flood stderr.
const maxDiagnosticFieldBytes = 2 << 10

// Session is the metadata cake-suggest needs from one replay.
type Session struct {
	// SessionID is the identity the replay reports.
	SessionID string
	// WorkingDirectory is where the session ran. It may be empty or stale.
	WorkingDirectory string
	// LastTaskID is the task id on the newest task_start or task_complete
	// record. A request capture from an older task cannot be reused.
	LastTaskID string
}

type record struct {
	Type             string `json:"type"`
	SessionID        string `json:"session_id"`
	WorkingDirectory string `json:"working_directory"`
	TaskID           string `json:"task_id"`
	Kind             string `json:"kind"`
	Error            string `json:"error"`
}

const (
	recordUnknown = iota
	recordSessionMeta
	recordReplayError
	recordTaskStart
	recordTaskComplete
)

type span struct {
	start  int
	end    int // exclusive; start < 0 means absent
	simple bool
}

var noSpan = span{start: -1, end: -1}

// Parse decodes a replay stream. A stream for another session, a missing
// session_meta record, or an invalid line is a contract failure.
func Parse(data []byte, wantSessionID string) (Session, error) {
	result := Session{SessionID: wantSessionID}
	sawMeta := false
	lineNo := 0
	var (
		pendingTaskSession string
		pendingTaskLine    int
	)

	for len(data) > 0 {
		lineNo++
		line := data
		if idx := bytes.IndexByte(data, '\n'); idx >= 0 {
			line = data[:idx]
			data = data[idx+1:]
		} else {
			data = nil
		}
		if len(line) > 0 && (line[0] <= ' ' || line[0] >= 0x80 ||
			line[len(line)-1] <= ' ' || line[len(line)-1] >= 0x80) {
			line = bytes.TrimSpace(line)
		}
		if len(line) == 0 {
			continue
		}

		rec, fast := scanRecord(line)
		if !fast {
			// The scanner delegates anything outside its fast path, and every
			// rejection, to encoding/json for identical validation semantics.
			var slow record
			if err := json.Unmarshal(line, &slow); err != nil {
				return Session{}, fmt.Errorf("replay line %d: invalid JSON: %w", lineNo, err)
			}
			rec = slow
		}

		switch rec.Type {
		case "replay_error":
			detail := boundedField(rec.Error)
			if detail == "" {
				detail = "no diagnostic"
			}
			kind := boundedField(rec.Kind)
			if kind == "" {
				return Session{}, fmt.Errorf("cake replay failed: %s", detail)
			}
			return Session{}, fmt.Errorf("cake replay failed (%s): %s", kind, detail)
		case "session_meta":
			if rec.SessionID == "" {
				return Session{}, fmt.Errorf("replay line %d: session_meta has no session_id", lineNo)
			}
			if wantSessionID != "" && rec.SessionID != wantSessionID {
				return Session{}, fmt.Errorf(
					"replay returned session %s, not the requested %s",
					boundedField(rec.SessionID), boundedField(wantSessionID),
				)
			}
			if sawMeta && rec.SessionID != result.SessionID {
				return Session{}, fmt.Errorf("replay contains more than one session identity")
			}
			if pendingTaskSession != "" && pendingTaskSession != rec.SessionID {
				return Session{}, fmt.Errorf(
					"replay line %d: task record belongs to session %s, not %s",
					pendingTaskLine, boundedField(pendingTaskSession), boundedField(rec.SessionID),
				)
			}
			sawMeta = true
			result.SessionID = rec.SessionID
			result.WorkingDirectory = rec.WorkingDirectory
		case "task_start", "task_complete":
			if rec.SessionID != "" {
				switch {
				case result.SessionID != "":
					if rec.SessionID != result.SessionID {
						return Session{}, fmt.Errorf(
							"replay line %d: task record belongs to session %s, not %s",
							lineNo, boundedField(rec.SessionID), boundedField(result.SessionID),
						)
					}
				case pendingTaskSession == "":
					pendingTaskSession = rec.SessionID
					pendingTaskLine = lineNo
				case pendingTaskSession != rec.SessionID:
					return Session{}, fmt.Errorf(
						"replay line %d: task record belongs to session %s, not %s",
						lineNo, boundedField(rec.SessionID), boundedField(pendingTaskSession),
					)
				}
			}
			if rec.TaskID != "" {
				result.LastTaskID = rec.TaskID
			}
		}
	}

	if !sawMeta {
		return Session{}, fmt.Errorf("replay stream has no session_meta record")
	}
	return result, nil
}

// boundedField renders an untrusted replay string as one printable line and
// bounds its size, keeping an error message safe even for a corrupt stream.
func boundedField(text string) string {
	var b strings.Builder
	if len(text) > maxDiagnosticFieldBytes {
		b.Grow(maxDiagnosticFieldBytes + 4)
	} else {
		b.Grow(len(text))
	}
	pendingSpace := false
scan:
	for _, r := range text {
		switch {
		case r == '\t' || r == '\n' || r == '\r' || r == ' ':
			pendingSpace = true
		case unicode.IsControl(r):
			// Drop control characters so the diagnostic stays printable text.
		case unicode.IsSpace(r):
			pendingSpace = true
		default:
			if pendingSpace && b.Len() > 0 {
				b.WriteByte(' ')
			}
			pendingSpace = false
			b.WriteRune(r)
			if b.Len() > maxDiagnosticFieldBytes {
				break scan
			}
		}
	}
	out := b.String()
	if len(out) <= maxDiagnosticFieldBytes {
		return out
	}
	cut := maxDiagnosticFieldBytes
	for cut > 0 && !utf8.RuneStart(out[cut]) {
		cut--
	}
	return strings.TrimSpace(out[:cut]) + " ... (truncated)"
}

// scanRecord validates one replay line and extracts the fields Parse uses.
// It returns false for any shape outside its fast path so the caller can use
// encoding/json instead.
func scanRecord(b []byte) (record, bool) {
	if len(b) == 0 {
		return record{}, true
	}
	if b[0] == 'n' {
		if len(b) == 4 && b[1] == 'u' && b[2] == 'l' && b[3] == 'l' {
			return record{}, true
		}
		return record{}, false
	}
	if b[0] != '{' {
		return record{}, false
	}

	var (
		kind      = recordUnknown
		sessionID = noSpan
		workDir   = noSpan
		taskID    = noSpan
		errKind   = noSpan
		errDetail = noSpan
	)

	i := jsonx.SkipSpace(b, 1)
	if i < len(b) && b[i] == '}' {
		return record{}, jsonx.SkipSpace(b, i+1) == len(b)
	}
	for {
		keyStart, keyStop, keyEnd, ok := jsonx.ScanSimpleString(b, i)
		if !ok {
			return record{}, false
		}
		key := b[keyStart:keyStop]
		i = jsonx.SkipSpace(b, keyEnd)
		if i >= len(b) || b[i] != ':' {
			return record{}, false
		}
		i = jsonx.SkipSpace(b, i+1)

		field := recordField(key)
		switch field {
		case recordFieldType:
			if i < len(b) && b[i] == '"' {
				valStart, valStop, valEnd, ok := jsonx.ScanSimpleString(b, i)
				if !ok {
					return record{}, false
				}
				kind = recordType(b[valStart:valStop])
				i = valEnd
			} else if end, ok := consumeLiteral(b, i, "null"); ok {
				i = end
			} else {
				return record{}, false
			}
		case recordFieldSessionID:
			i, ok = scanStringSpan(b, i, &sessionID)
			if !ok {
				return record{}, false
			}
		case recordFieldWorkingDirectory:
			i, ok = scanStringSpan(b, i, &workDir)
			if !ok {
				return record{}, false
			}
		case recordFieldTaskID:
			i, ok = scanStringSpan(b, i, &taskID)
			if !ok {
				return record{}, false
			}
		case recordFieldKind:
			i, ok = scanStringSpan(b, i, &errKind)
			if !ok {
				return record{}, false
			}
		case recordFieldError:
			i, ok = scanStringSpan(b, i, &errDetail)
			if !ok {
				return record{}, false
			}
		default:
			i, ok = jsonx.SkipValue(b, i, 1)
			if !ok {
				return record{}, false
			}
		}

		i = jsonx.SkipSpace(b, i)
		if i >= len(b) {
			return record{}, false
		}
		switch b[i] {
		case ',':
			i = jsonx.SkipSpace(b, i+1)
		case '}':
			if jsonx.SkipSpace(b, i+1) != len(b) {
				return record{}, false
			}
			if kind == recordUnknown {
				return record{}, true
			}
			return buildRecord(b, kind, sessionID, workDir, taskID, errKind, errDetail), true
		default:
			return record{}, false
		}
	}
}

const (
	recordFieldUnknown = iota
	recordFieldType
	recordFieldSessionID
	recordFieldWorkingDirectory
	recordFieldTaskID
	recordFieldKind
	recordFieldError
)

func recordField(key []byte) int {
	switch len(key) {
	case 4:
		if jsonx.FoldEqual(key, "type") {
			return recordFieldType
		}
		if jsonx.FoldEqual(key, "kind") {
			return recordFieldKind
		}
	case 5:
		if jsonx.FoldEqual(key, "error") {
			return recordFieldError
		}
	case 7:
		if jsonx.FoldEqual(key, "task_id") {
			return recordFieldTaskID
		}
	case 10:
		if jsonx.FoldEqual(key, "session_id") {
			return recordFieldSessionID
		}
	case 17:
		if jsonx.FoldEqual(key, "working_directory") {
			return recordFieldWorkingDirectory
		}
	}
	return recordFieldUnknown
}

// scanStringSpan records a JSON string value (or ignores null, matching
// encoding/json for non-pointer fields) and rejects every other value shape.
func scanStringSpan(b []byte, i int, dst *span) (int, bool) {
	if i >= len(b) {
		return i, false
	}
	if b[i] == '"' {
		if start, stop, end, ok := jsonx.ScanSimpleString(b, i); ok {
			*dst = span{start: start, end: stop, simple: true}
			return end, true
		}
		end, ok := jsonx.ScanString(b, i)
		if !ok {
			return i, false
		}
		*dst = span{start: i + 1, end: end - 1}
		return end, true
	}
	if end, ok := consumeLiteral(b, i, "null"); ok {
		return end, true
	}
	return i, false
}

func buildRecord(b []byte, kind int, sessionID, workDir, taskID, errKind, errDetail span) record {
	switch kind {
	case recordSessionMeta:
		return record{
			Type:             "session_meta",
			SessionID:        spanString(b, sessionID),
			WorkingDirectory: spanString(b, workDir),
		}
	case recordReplayError:
		return record{
			Type:  "replay_error",
			Kind:  spanString(b, errKind),
			Error: spanString(b, errDetail),
		}
	case recordTaskStart:
		return record{
			Type:      "task_start",
			SessionID: spanString(b, sessionID),
			TaskID:    spanString(b, taskID),
		}
	case recordTaskComplete:
		return record{
			Type:      "task_complete",
			SessionID: spanString(b, sessionID),
			TaskID:    spanString(b, taskID),
		}
	default:
		return record{}
	}
}

func spanString(b []byte, s span) string {
	if s.start < 0 {
		return ""
	}
	if s.simple {
		return string(b[s.start:s.end])
	}
	return string(jsonx.AppendUnquotedToken(b, s.start-1, s.end+1, nil))
}

func recordType(raw []byte) int {
	switch len(raw) {
	case 10:
		if stringEqual(raw, "task_start") {
			return recordTaskStart
		}
	case 12:
		if stringEqual(raw, "session_meta") {
			return recordSessionMeta
		}
		if stringEqual(raw, "replay_error") {
			return recordReplayError
		}
	case 13:
		if stringEqual(raw, "task_complete") {
			return recordTaskComplete
		}
	}
	return recordUnknown
}

func stringEqual(b []byte, s string) bool {
	if len(b) != len(s) {
		return false
	}
	for i := 0; i < len(b); i++ {
		if b[i] != s[i] {
			return false
		}
	}
	return true
}

func consumeLiteral(b []byte, i int, want string) (int, bool) {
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
