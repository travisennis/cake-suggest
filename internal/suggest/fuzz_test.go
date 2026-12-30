package suggest

import (
	"bytes"
	"encoding/json"
	"testing"
)

func FuzzValidateBodyJSONMatchesEncodingJSON(f *testing.F) {
	for _, seed := range []string{
		`{}`, `null`, `[]`, `"x"`, `123`,
		`{"messages":[]}`,
		`{"messages":null}`,
		`{"messages":[1,2]}`,
		`{"messages":{"a":1}}`,
		`{"\u006dessages":[]}`,
		`{"messages":null,"messages":[]}`,
		`{"messages":[],"messages":null}`,
		` { "messages" : [ ] } `,
		`{"messages":[]`,
		`{"messages":[],}`,
		`{"input":[]}`,
		`{"messages":[]} trailing`,
		"{\"messages\":[1],\x00}",
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		for _, test := range []struct {
			backend string
			key     string
		}{
			{backend: "chat_completions", key: "messages"},
			{backend: "responses", key: "input"},
		} {
			reason, valid := validateBodyJSON(body, test.backend)
			if valid != json.Valid(body) {
				t.Fatalf("validateBodyJSON(%q, %s) valid = %v, json.Valid = %v",
					body, test.backend, valid, json.Valid(body))
			}
			if !valid {
				if reason != "" {
					t.Fatalf("validateBodyJSON(%q) returned shape reason %q for invalid JSON", body, reason)
				}
				continue
			}
			wantShapeError := referenceBodyShapeError(body, test.key)
			if (reason != "") != wantShapeError {
				t.Fatalf("validateBodyJSON(%q, %s) reason = %q, want shape error = %v",
					body, test.backend, reason, wantShapeError)
			}
		}
	})
}

// referenceBodyShapeError reports whether encoding/json agrees that body
// lacks the backend's top-level message array.
func referenceBodyShapeError(body []byte, key string) bool {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(body, &object); err != nil {
		return true
	}
	raw, ok := object[key]
	if !ok {
		return true
	}
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) == 0 || trimmed[0] != '['
}
