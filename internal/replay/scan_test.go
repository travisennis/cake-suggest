package replay

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

type referenceRecord struct {
	Type             string `json:"type"`
	SessionID        string `json:"session_id"`
	WorkingDirectory string `json:"working_directory"`
	TaskID           string `json:"task_id"`
	Kind             string `json:"kind"`
	Error            string `json:"error"`
}

func TestScanRecordMatchesEncodingJSON(t *testing.T) {
	lines := []string{
		`{}`, `null`, `[]`, `"x"`, `1`, `true`, `not json`,
		`{"type":"message"}`,
		`{"type":"session_meta","session_id":"aaaa","working_directory":"/tmp/x"}`,
		`{"type":"SESSION_META","session_id":"aaaa"}`,
		`{"\u0074ype":"session_meta","session_id":"aaaa"}`,
		`{"type":"session_meta","session_id":"a\"b\\c\n\u00e9"}`,
		`{"type":"session_meta","session_id":null,"session_id":"x"}`,
		`{"type":"session_meta","session_id":"x","session_id":null}`,
		`{"type":"session_meta","session_id":123}`,
		`{"type":"replay_error","kind":" oops ","error":" boom "}`,
		`{"type":"task_start","task_id":"t1"}`,
		`{"type":"task_start","session_id":"x","task_id":"t1"}`,
		`{"type":"task_complete","task_id":"t2"}`,
		`{"type":"task_start","task_id":null,"task_id":"t2"}`,
		`{"type":"message","type":"session_meta","session_id":"x"}`,
		`{"type":"session_meta","session_id":"x","type":null}`,
		`{"type":"session_meta","session_id":"x","extra":{"a":[1,2,{"b":null}]}}`,
		`{"type":"session_meta","Session_ID":"x","WORKING_DIRECTORY":"/tmp"}`,
		`{"type":"session_meta","session_id":"x",}`,
		`{"type":"session_meta","session_id":"x"} trailing`,
		`{"type":"session_meta","session_id":"x","n":01}`,
		`{"type":"session_meta","session_id":"x","n":-0.5e+3}`,
		`{"type":"session_meta","session_id":"x","u":"\ud800"}`,
		`{"type":"session_meta","session_id":"x","bad":"\x"}`,
	}
	known := func(s string) bool {
		switch s {
		case "session_meta", "replay_error", "task_start", "task_complete":
			return true
		}
		return false
	}
	for _, line := range lines {
		raw := bytes.TrimSpace([]byte(line))
		var want referenceRecord
		wantErr := json.Unmarshal(raw, &want)
		got, fast := scanRecord(raw)
		var gotErr error
		if !fast {
			var slow record
			gotErr = json.Unmarshal(raw, &slow)
			got = slow
		}
		if (wantErr != nil) != (gotErr != nil) {
			t.Errorf("%q: scan error = %v, encoding/json error = %v", line, gotErr, wantErr)
			continue
		}
		if wantErr == nil && known(want.Type) {
			if got.Type != want.Type || got.SessionID != want.SessionID ||
				got.WorkingDirectory != want.WorkingDirectory || got.TaskID != want.TaskID ||
				got.Kind != want.Kind || got.Error != want.Error {
				t.Errorf("%q: got %+v, want %+v", line, got, want)
			}
		}
	}
}

func TestParseTrimsAndNumbersLines(t *testing.T) {
	data := strings.Join([]string{
		`{"type":"session_meta","session_id":"aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"}`,
		``,
		`{"type":"task_start","task_id":"one"}`,
		`not json`,
	}, "\n") + "\n"
	_, err := Parse([]byte(data), "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa")
	if err == nil || !strings.Contains(err.Error(), "replay line 4") {
		t.Fatalf("err = %v, want a line 4 diagnostic", err)
	}
}

func TestScanRecordNestingDepth(t *testing.T) {
	prefix := `{"type":"session_meta","session_id":"x","extra":`
	for _, test := range []struct {
		nested int
		valid  bool
	}{
		{9999, true},
		{10000, false},
	} {
		line := []byte(prefix + strings.Repeat("[", test.nested) + "1" +
			strings.Repeat("]", test.nested) + "}")
		if got := json.Valid(line); got != test.valid {
			t.Fatalf("json.Valid for %d nested arrays = %v, want %v", test.nested, got, test.valid)
		}
		got, fast := scanRecord(line)
		if test.valid {
			if !fast || got.Type != "session_meta" || got.SessionID != "x" {
				t.Fatalf("scanRecord rejected valid nesting %d: got=%+v fast=%v", test.nested, got, fast)
			}
		} else if fast {
			t.Fatalf("scanRecord accepted excess nesting %d on the fast path", test.nested)
		}
	}
}
