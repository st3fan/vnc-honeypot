package logger

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

// Event represents a single structured honeypot log entry.
type Event struct {
	TS         string         `json:"ts"`
	SessionID  string         `json:"session_id,omitempty"`
	RemoteAddr string         `json:"remote_addr,omitempty"`
	Event      string         `json:"event"`
	Details    map[string]any `json:"details,omitempty"`
}

// Logger writes structured JSONL events to a file and formatted lines to stdout.
type Logger struct {
	mu                 sync.Mutex
	file               *os.File
	stdout             io.Writer
	quietRoutineStdout bool
}

// New creates a Logger that appends JSONL events to logPath (if non-empty)
// and prints formatted event lines to os.Stdout.
func New(logPath string, quietRoutineStdout bool) (*Logger, error) {
	var f *os.File
	if logPath != "" {
		var err error
		f, err = os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return nil, fmt.Errorf("open log file %q: %w", logPath, err)
		}
	}
	return &Logger{
		file:               f,
		stdout:             os.Stdout,
		quietRoutineStdout: quietRoutineStdout,
	}, nil
}

// NewWithWriters creates a Logger writing JSONL to file (may be nil) and
// formatted lines to stdout (may be nil). Useful for testing.
func NewWithWriters(file *os.File, stdout io.Writer, quietRoutineStdout bool) *Logger {
	return &Logger{
		file:               file,
		stdout:             stdout,
		quietRoutineStdout: quietRoutineStdout,
	}
}

// Close closes the underlying log file, if any.
func (l *Logger) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file != nil {
		err := l.file.Close()
		l.file = nil
		return err
	}
	return nil
}

// Log records an event to the JSONL file (always) and stdout (unless filtered
// by quietRoutineStdout for high-frequency routine events).
func (l *Logger) Log(sessionID, remoteAddr, event string, details map[string]any) {
	now := time.Now().UTC()
	ev := Event{
		TS:         now.Format(time.RFC3339Nano),
		SessionID:  sessionID,
		RemoteAddr: remoteAddr,
		Event:      event,
		Details:    details,
	}

	line, err := json.Marshal(ev)
	if err != nil {
		return
	}
	line = append(line, '\n')

	l.mu.Lock()
	defer l.mu.Unlock()

	if l.file != nil {
		_, _ = l.file.Write(line)
		_ = l.file.Sync()
	}

	if l.stdout != nil && !l.shouldSuppressStdout(event, details) {
		_, _ = io.WriteString(l.stdout, formatStdout(now, ev))
	}
}

func (l *Logger) shouldSuppressStdout(event string, details map[string]any) bool {
	if !l.quietRoutineStdout {
		return false
	}
	if event == "framebuffer_update_request" {
		return true
	}
	if event == "pointer_event" && details != nil {
		if action, ok := details["action"].(string); ok && action == "move" {
			return true
		}
	}
	return false
}

func formatStdout(now time.Time, ev Event) string {
	var b strings.Builder
	b.WriteString(now.Format("2006-01-02 15:04:05.000"))
	b.WriteString(" [")
	b.WriteString(ev.Event)
	b.WriteString("]")
	if ev.SessionID != "" {
		b.WriteString(" sid=")
		b.WriteString(ev.SessionID)
	}
	if ev.RemoteAddr != "" {
		b.WriteString(" addr=")
		b.WriteString(ev.RemoteAddr)
	}
	if len(ev.Details) > 0 {
		keys := make([]string, 0, len(ev.Details))
		for k := range ev.Details {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(&b, " %s=%v", k, ev.Details[k])
		}
	}
	b.WriteByte('\n')
	return b.String()
}
