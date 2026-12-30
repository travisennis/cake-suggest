package suggest

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"

	"github.com/travisennis/cake-suggest/internal/jsonx"
)

const (
	captureVersion  = 1
	maxCaptureBytes = 16 << 20
)

type captureProviderIdentity struct {
	Model       string `json:"model"`
	ModelConfig string `json:"model_config"`
}

// reuseCapture is the subset of Cake's request-capture document needed to
// preflight reuse. The body stays local: it is verified by length and digest
// and is never logged or sent by cake-suggest.
type reuseCapture struct {
	Version          int                      `json:"version"`
	SessionID        string                   `json:"session_id"`
	TaskID           string                   `json:"task_id"`
	Profile          *string                  `json:"profile"`
	ProviderIdentity *captureProviderIdentity `json:"provider_identity"`
	Backend          string                   `json:"backend"`
	Body             string                   `json:"body"`
	BodySHA256       string                   `json:"body_sha256"`
	BodyLen          uint64                   `json:"body_len"`
}

type captureSpan struct {
	start  int
	end    int // exclusive; start < 0 means absent
	simple bool
}

var absentSpan = captureSpan{start: -1, end: -1}

func loadReuseCapture(cacheDir, sessionID string) (*reuseCapture, error) {
	path := filepath.Join(cacheDir, "session-requests", sessionID+".json")
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, unavailableCapture("no request capture for session %s", sessionID)
		}
		return nil, unavailableCapture("cannot inspect request capture: %v", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, incompatibleCapture("request capture is not a regular file")
	}
	if info.Size() > int64(maxCaptureBytes) {
		return nil, incompatibleCapture(
			"request capture is %d bytes, above the %d byte limit",
			info.Size(), maxCaptureBytes,
		)
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, unavailableCapture("cannot open request capture: %v", err)
	}
	defer func() { _ = file.Close() }()
	opened, err := file.Stat()
	if err != nil {
		return nil, unavailableCapture("cannot inspect opened request capture: %v", err)
	}
	if !opened.Mode().IsRegular() {
		return nil, incompatibleCapture("request capture is not a regular file")
	}
	if !os.SameFile(info, opened) {
		return nil, incompatibleCapture("request capture changed while opening")
	}
	if opened.Size() > int64(maxCaptureBytes) {
		return nil, incompatibleCapture(
			"request capture is %d bytes, above the %d byte limit",
			opened.Size(), maxCaptureBytes,
		)
	}
	data, err := readCaptureFile(file, opened.Size())
	if err != nil {
		return nil, unavailableCapture("cannot read request capture: %v", err)
	}
	if len(data) > maxCaptureBytes {
		return nil, incompatibleCapture(
			"request capture is above the %d byte limit", maxCaptureBytes,
		)
	}

	capture, bodySpan, fast := scanCapture(data)
	if !fast {
		var slow reuseCapture
		if err := json.Unmarshal(data, &slow); err != nil {
			var typeErr *json.UnmarshalTypeError
			if errors.As(err, &typeErr) {
				if typeErr.Field != "" {
					return nil, incompatibleCapture(
						"request capture field %q has the wrong type", typeErr.Field,
					)
				}
				return nil, incompatibleCapture(
					"request capture is valid JSON but not a capture object",
				)
			}
			return nil, incompatibleCapture("request capture is not valid JSON: %v", err)
		}
		capture = slow
		bodySpan = absentSpan
	}

	switch {
	case capture.Version != captureVersion:
		return nil, incompatibleCapture(
			"capture version %d is not supported (expected %d)",
			capture.Version, captureVersion,
		)
	case capture.SessionID != sessionID:
		return nil, incompatibleCapture("capture belongs to a different session")
	case capture.TaskID == "":
		return nil, incompatibleCapture("capture has no task id")
	case capture.ProviderIdentity == nil || capture.ProviderIdentity.ModelConfig == "":
		return nil, incompatibleCapture("capture has no provider model configuration")
	case capture.Backend != "chat_completions" && capture.Backend != "responses":
		return nil, incompatibleCapture("capture has unsupported backend %q", capture.Backend)
	}

	var body []byte
	if fast {
		if bodySpan.start < 0 || bodySpan.end-bodySpan.start == 2 {
			return nil, incompatibleCapture("capture has no request body")
		}
		capHint := bodySpan.end - bodySpan.start - 2
		body = jsonx.AppendUnquotedToken(data, bodySpan.start, bodySpan.end, make([]byte, 0, capHint))
	} else {
		if capture.Body == "" {
			return nil, incompatibleCapture("capture has no request body")
		}
		body = []byte(capture.Body)
		capture.Body = ""
	}

	if uint64(len(body)) != capture.BodyLen {
		return nil, incompatibleCapture(
			"capture body is %d bytes but the record says %d",
			len(body), capture.BodyLen,
		)
	}
	if !digestMatches(capture.BodySHA256, body) {
		return nil, incompatibleCapture("capture body digest does not match the record")
	}
	shapeErr, validJSON := validateBodyJSON(body, capture.Backend)
	if !validJSON {
		return nil, incompatibleCapture("capture request body is not valid JSON")
	}
	if shapeErr != "" {
		return nil, incompatibleCapture("%s", shapeErr)
	}
	return &capture, nil
}

// readCaptureFile reads at most maxCaptureBytes+1 bytes without the repeated
// reallocations of io.ReadAll, using the Lstat size as the initial capacity.
func readCaptureFile(file *os.File, size int64) ([]byte, error) {
	if size < 0 {
		size = 0
	}
	if size > maxCaptureBytes {
		size = maxCaptureBytes
	}
	buf := make([]byte, int(size)+1)
	n, err := io.ReadFull(file, buf)
	switch {
	case err == nil:
		rest, rerr := io.ReadAll(io.LimitReader(file, int64(maxCaptureBytes)+1-int64(n)))
		if rerr != nil {
			return nil, rerr
		}
		buf = append(buf[:n], rest...)
	case errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF):
		buf = buf[:n]
	default:
		return nil, err
	}
	return buf, nil
}

// scanCapture decodes the capture sidecar without copying its body. It returns
// false for any shape outside its fast path so the caller can use
// encoding/json instead.
func scanCapture(data []byte) (reuseCapture, captureSpan, bool) {
	var capture reuseCapture
	bodySpan := absentSpan
	i := jsonx.SkipSpace(data, 0)
	if i >= len(data) || data[i] != '{' {
		return capture, bodySpan, false
	}
	i = jsonx.SkipSpace(data, i+1)
	if i < len(data) && data[i] == '}' {
		if jsonx.SkipSpace(data, i+1) != len(data) {
			return capture, bodySpan, false
		}
		return capture, bodySpan, true
	}

	var (
		sessionID = absentSpan
		taskID    = absentSpan
		backend   = absentSpan
		bodyHash  = absentSpan
		profile   = absentSpan
		profileOK bool
		provider  *captureProviderIdentity
	)

	for {
		keyStart, keyStop, keyEnd, ok := jsonx.ScanSimpleString(data, i)
		if !ok {
			return capture, bodySpan, false
		}
		key := data[keyStart:keyStop]
		i = jsonx.SkipSpace(data, keyEnd)
		if i >= len(data) || data[i] != ':' {
			return capture, bodySpan, false
		}
		i = jsonx.SkipSpace(data, i+1)

		switch {
		case jsonx.FoldEqual(key, "version"):
			if end, ok := consumeNull(data, i); ok {
				i = end
			} else {
				var ok bool
				capture.Version, i, ok = scanInt(data, i)
				if !ok {
					return capture, bodySpan, false
				}
			}
		case jsonx.FoldEqual(key, "session_id"):
			i, ok = scanCaptureString(data, i, &sessionID)
			if !ok {
				return capture, bodySpan, false
			}
		case jsonx.FoldEqual(key, "task_id"):
			i, ok = scanCaptureString(data, i, &taskID)
			if !ok {
				return capture, bodySpan, false
			}
		case jsonx.FoldEqual(key, "profile"):
			if end, ok := consumeNull(data, i); ok {
				profileOK = false
				i = end
			} else if i < len(data) && data[i] == '"' {
				var end int
				end, ok = scanCaptureString(data, i, &profile)
				if !ok {
					return capture, bodySpan, false
				}
				profileOK = true
				i = end
			} else {
				return capture, bodySpan, false
			}
		case jsonx.FoldEqual(key, "provider_identity"):
			if end, ok := consumeNull(data, i); ok {
				provider = nil
				i = end
			} else if i < len(data) && data[i] == '{' {
				if provider != nil {
					// Duplicate object values merge with encoding/json's
					// rules; delegate that rare shape.
					return capture, bodySpan, false
				}
				ident, end, ok := scanProviderIdentity(data, i)
				if !ok {
					return capture, bodySpan, false
				}
				provider = &ident
				i = end
			} else {
				return capture, bodySpan, false
			}
		case jsonx.FoldEqual(key, "backend"):
			i, ok = scanCaptureString(data, i, &backend)
			if !ok {
				return capture, bodySpan, false
			}
		case jsonx.FoldEqual(key, "body"):
			i, ok = scanCaptureString(data, i, &bodySpan)
			if !ok {
				return capture, bodySpan, false
			}
		case jsonx.FoldEqual(key, "body_sha256"):
			i, ok = scanCaptureString(data, i, &bodyHash)
			if !ok {
				return capture, bodySpan, false
			}
		case jsonx.FoldEqual(key, "body_len"):
			if end, ok := consumeNull(data, i); ok {
				i = end
			} else {
				var ok bool
				capture.BodyLen, i, ok = scanUint(data, i)
				if !ok {
					return capture, bodySpan, false
				}
			}
		default:
			i, ok = jsonx.SkipValue(data, i, 1)
			if !ok {
				return capture, bodySpan, false
			}
		}

		i = jsonx.SkipSpace(data, i)
		if i >= len(data) {
			return capture, bodySpan, false
		}
		switch data[i] {
		case ',':
			i = jsonx.SkipSpace(data, i+1)
		case '}':
			if jsonx.SkipSpace(data, i+1) != len(data) {
				return capture, bodySpan, false
			}
			capture.SessionID = decodeSpan(data, sessionID)
			capture.TaskID = decodeSpan(data, taskID)
			capture.Backend = decodeSpan(data, backend)
			capture.BodySHA256 = decodeSpan(data, bodyHash)
			capture.ProviderIdentity = provider
			if profileOK {
				value := decodeSpan(data, profile)
				capture.Profile = &value
			}
			return capture, bodySpan, true
		default:
			return capture, bodySpan, false
		}
	}
}

func scanProviderIdentity(data []byte, i int) (captureProviderIdentity, int, bool) {
	var ident captureProviderIdentity
	var (
		model       = absentSpan
		modelConfig = absentSpan
	)
	i = jsonx.SkipSpace(data, i+1)
	if i < len(data) && data[i] == '}' {
		return ident, i + 1, true
	}
	for {
		keyStart, keyStop, keyEnd, ok := jsonx.ScanSimpleString(data, i)
		if !ok {
			return ident, i, false
		}
		key := data[keyStart:keyStop]
		i = jsonx.SkipSpace(data, keyEnd)
		if i >= len(data) || data[i] != ':' {
			return ident, i, false
		}
		i = jsonx.SkipSpace(data, i+1)
		switch {
		case jsonx.FoldEqual(key, "model"):
			i, ok = scanCaptureString(data, i, &model)
			if !ok {
				return ident, i, false
			}
		case jsonx.FoldEqual(key, "model_config"):
			i, ok = scanCaptureString(data, i, &modelConfig)
			if !ok {
				return ident, i, false
			}
		default:
			i, ok = jsonx.SkipValue(data, i, 2)
			if !ok {
				return ident, i, false
			}
		}
		i = jsonx.SkipSpace(data, i)
		if i >= len(data) {
			return ident, i, false
		}
		switch data[i] {
		case ',':
			i = jsonx.SkipSpace(data, i+1)
		case '}':
			ident.Model = decodeSpan(data, model)
			ident.ModelConfig = decodeSpan(data, modelConfig)
			return ident, i + 1, true
		default:
			return ident, i, false
		}
	}
}

// scanCaptureString accepts a string or null; null leaves the previous value,
// matching encoding/json for non-pointer string fields.
func scanCaptureString(data []byte, i int, dst *captureSpan) (int, bool) {
	if i >= len(data) {
		return i, false
	}
	if data[i] == '"' {
		if start, stop, end, ok := jsonx.ScanSimpleString(data, i); ok {
			*dst = captureSpan{start: start - 1, end: stop + 1, simple: true}
			return end, true
		}
		end, ok := jsonx.ScanString(data, i)
		if !ok {
			return i, false
		}
		*dst = captureSpan{start: i, end: end}
		return end, true
	}
	if end, ok := consumeNull(data, i); ok {
		return end, true
	}
	return i, false
}

func decodeSpan(data []byte, s captureSpan) string {
	if s.start < 0 {
		return ""
	}
	if s.simple {
		return string(data[s.start+1 : s.end-1])
	}
	return string(jsonx.AppendUnquotedToken(data, s.start, s.end, nil))
}

func consumeNull(data []byte, i int) (int, bool) {
	if i+4 <= len(data) && data[i] == 'n' && data[i+1] == 'u' &&
		data[i+2] == 'l' && data[i+3] == 'l' {
		return i + 4, true
	}
	return i, false
}

func scanInt(data []byte, i int) (int, int, bool) {
	start, end, ok := plainInteger(data, i, true)
	if !ok {
		return 0, i, false
	}
	value, err := strconv.Atoi(string(data[start:end]))
	if err != nil {
		return 0, i, false
	}
	return value, end, true
}

func scanUint(data []byte, i int) (uint64, int, bool) {
	start, end, ok := plainInteger(data, i, false)
	if !ok {
		return 0, i, false
	}
	value, err := strconv.ParseUint(string(data[start:end]), 10, 64)
	if err != nil {
		return 0, i, false
	}
	return value, end, true
}

func plainInteger(data []byte, i int, signed bool) (int, int, bool) {
	start := i
	if signed && i < len(data) && data[i] == '-' {
		i++
	}
	if i >= len(data) || data[i] < '0' || data[i] > '9' {
		return 0, 0, false
	}
	if data[i] == '0' {
		i++
		if i < len(data) && (isDigit(data[i]) || data[i] == '.' || data[i] == 'e' || data[i] == 'E') {
			return 0, 0, false
		}
		return start, i, true
	}
	for i < len(data) && isDigit(data[i]) {
		i++
	}
	if i < len(data) && (data[i] == '.' || data[i] == 'e' || data[i] == 'E') {
		return 0, 0, false
	}
	return start, i, true
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// validateBodyJSON both validates the captured request body and checks the
// backend's top-level message array. Callers verify length and digest first so
// an unverified body is never parsed.
func validateBodyJSON(body []byte, backend string) (string, bool) {
	key := "messages"
	if backend == "responses" {
		key = "input"
	}
	i := jsonx.SkipSpace(body, 0)
	if i >= len(body) {
		return "", false
	}
	if body[i] != '{' {
		end, ok := jsonx.SkipValue(body, i, 0)
		if !ok || jsonx.SkipSpace(body, end) != len(body) {
			return "", false
		}
		if body[i] == 'n' {
			// Unmarshaling null into a map yields a nil map with no keys.
			return fmt.Sprintf("captured %s body has no %s array", backend, key), true
		}
		return "capture request body is not a JSON object", true
	}

	lastValue := absentSpan
	j := jsonx.SkipSpace(body, i+1)
	if j < len(body) && body[j] == '}' {
		j++
	} else {
		for {
			if j >= len(body) || body[j] != '"' {
				return "", false
			}
			keyStart, keyStop, keyEnd, simple := jsonx.ScanSimpleString(body, j)
			matches := false
			var ok bool
			if simple {
				matches = equalString(body[keyStart:keyStop], key)
			} else {
				keyEnd, ok = jsonx.ScanString(body, j)
				if !ok {
					return "", false
				}
				matches = jsonKeyEquals(body, j, keyEnd, key)
			}
			j = jsonx.SkipSpace(body, keyEnd)
			if j >= len(body) || body[j] != ':' {
				return "", false
			}
			j = jsonx.SkipSpace(body, j+1)
			if j >= len(body) {
				return "", false
			}
			valueStart := j
			j, ok = jsonx.SkipValue(body, j, 1)
			if !ok {
				return "", false
			}
			if matches {
				lastValue = captureSpan{start: valueStart, end: j}
			}
			j = jsonx.SkipSpace(body, j)
			if j >= len(body) {
				return "", false
			}
			switch body[j] {
			case ',':
				j = jsonx.SkipSpace(body, j+1)
			case '}':
				j++
				goto done
			default:
				return "", false
			}
		}
	}
done:
	if jsonx.SkipSpace(body, j) != len(body) {
		return "", false
	}
	if lastValue.start < 0 {
		return fmt.Sprintf("captured %s body has no %s array", backend, key), true
	}
	if body[lastValue.start] != '[' {
		return fmt.Sprintf("captured %s body %s is not an array", backend, key), true
	}
	return "", true
}

func equalString(b []byte, want string) bool {
	if len(b) != len(want) {
		return false
	}
	for i := 0; i < len(b); i++ {
		if b[i] != want[i] {
			return false
		}
	}
	return true
}

func jsonKeyEquals(data []byte, tokStart, tokEnd int, want string) bool {
	raw := data[tokStart+1 : tokEnd-1]
	if bytes.IndexByte(raw, '\\') < 0 {
		return equalString(raw, want)
	}
	decoded := jsonx.AppendUnquotedToken(data, tokStart, tokEnd, nil)
	if len(decoded) != len(want) {
		return false
	}
	for i := 0; i < len(decoded); i++ {
		if decoded[i] != want[i] {
			return false
		}
	}
	return true
}

func digestMatches(recorded string, body []byte) bool {
	if len(recorded) != sha256.Size*2 {
		return false
	}
	sum := sha256.Sum256(body)
	for i := 0; i < sha256.Size; i++ {
		hi := hexNibble(recorded[2*i])
		lo := hexNibble(recorded[2*i+1])
		if hi < 0 || lo < 0 || byte(hi<<4|lo) != sum[i] {
			return false
		}
	}
	return true
}

func hexNibble(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	default:
		return -1
	}
}
