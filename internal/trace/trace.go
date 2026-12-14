// Package trace loads and validates versioned replay traces.
package trace

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
)

const (
	// Version is the only supported trace document version.
	Version = 1
	// MaxEvents rejects unbounded inputs.
	MaxEvents = 100000
	// DefaultMaxSteps is used when a trace omits bounds.
	DefaultMaxSteps = 100000
	// DefaultMaxMessages is the per-step emission cap when omitted.
	DefaultMaxMessages = 128
)

// Trace is a schedule plus the assertions that describe correct behavior.
type Trace struct {
	Version int     `json:"version"`
	ID      string  `json:"id"`
	Bounds  Bounds  `json:"bounds,omitempty"`
	Events  []Event `json:"events"`
	Expect  Expect  `json:"expect"`
}

// Bounds caps scheduler work.
type Bounds struct {
	MaxSteps           int `json:"max_steps,omitempty"`
	MaxMessagesPerStep int `json:"max_messages_per_step,omitempty"`
}

// Expect is separate from the schedule. Assertions describe correct behavior.
type Expect struct {
	Assertions []Assertion `json:"assertions"`
}

// Event is one scheduler step.
type Event struct {
	Seq       int     `json:"seq"`
	Type      string  `json:"type"`
	Actor     string  `json:"actor,omitempty"`
	ClientID  string  `json:"client_id,omitempty"`
	RequestID string  `json:"request_id,omitempty"`
	Leader    string  `json:"leader,omitempty"`
	Slot      int     `json:"slot,omitempty"`
	Op        *Op     `json:"op,omitempty"`
	Select    *Select `json:"select,omitempty"`
}

// Op is a client operation.
type Op struct {
	Type  string `json:"type"`
	Key   string `json:"key,omitempty"`
	Value string `json:"value,omitempty"`
}

// Select picks in-flight or archived messages.
// Slot 0 and ballot 0 mean "any". Nth is zero-based.
type Select struct {
	Type    string `json:"type,omitempty"`
	From    string `json:"from,omitempty"`
	To      string `json:"to,omitempty"`
	Slot    int    `json:"slot,omitempty"`
	Ballot  int    `json:"ballot,omitempty"`
	Nth     int    `json:"nth,omitempty"`
	Archive bool   `json:"archive,omitempty"`
}

// Assertion is one expected outcome.
type Assertion struct {
	ID        string   `json:"id"`
	Type      string   `json:"type"`
	Slot      int      `json:"slot,omitempty"`
	Key       string   `json:"key,omitempty"`
	Value     *string  `json:"value,omitempty"`
	Replicas  []string `json:"replicas,omitempty"`
	ClientID  string   `json:"client_id,omitempty"`
	RequestID string   `json:"request_id,omitempty"`
	Status    string   `json:"status,omitempty"`
	Op        *Op      `json:"op,omitempty"`
	Count     int      `json:"count,omitempty"`
}

// Load reads a trace from disk.
func Load(path string) (*Trace, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(data)
}

// Parse decodes and validates a trace.
func Parse(data []byte) (*Trace, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var t Trace
	if err := dec.Decode(&t); err != nil {
		return nil, fmt.Errorf("invalid trace json: %w", err)
	}
	var trailing json.RawMessage
	if err := dec.Decode(&trailing); err != io.EOF {
		if err == nil {
			return nil, fmt.Errorf("invalid trace json: trailing data")
		}
		return nil, fmt.Errorf("invalid trace json: trailing data: %w", err)
	}
	if err := t.Validate(); err != nil {
		return nil, err
	}
	return &t, nil
}

// Validate checks structure, known types, and event order.
func (t *Trace) Validate() error {
	if t.Version != Version {
		return fmt.Errorf("unsupported trace version %d", t.Version)
	}
	if t.ID == "" {
		return fmt.Errorf("trace id is required")
	}
	if len(t.Events) == 0 {
		return fmt.Errorf("trace %s has no events", t.ID)
	}
	if len(t.Events) > MaxEvents {
		return fmt.Errorf("trace %s has %d events, cap is %d", t.ID, len(t.Events), MaxEvents)
	}
	if t.Bounds.MaxSteps == 0 {
		t.Bounds.MaxSteps = DefaultMaxSteps
	}
	if t.Bounds.MaxSteps < 1 {
		return fmt.Errorf("trace %s max_steps must be positive", t.ID)
	}
	if t.Bounds.MaxMessagesPerStep == 0 {
		t.Bounds.MaxMessagesPerStep = DefaultMaxMessages
	}
	if t.Bounds.MaxMessagesPerStep < 1 {
		return fmt.Errorf("trace %s max_messages_per_step must be positive", t.ID)
	}
	for i := range t.Events {
		ev := &t.Events[i]
		want := i + 1
		if ev.Seq != want {
			return fmt.Errorf("event %d has seq %d, want %d (seq must start at 1 and increase by 1; duplicate or decreasing seq is invalid ordering)", i, ev.Seq, want)
		}
		if err := validateEvent(ev); err != nil {
			return fmt.Errorf("event %d: %w", ev.Seq, err)
		}
	}
	seenAssert := map[string]bool{}
	for i := range t.Expect.Assertions {
		a := &t.Expect.Assertions[i]
		if a.ID == "" {
			return fmt.Errorf("assertion %d is missing id", i)
		}
		if seenAssert[a.ID] {
			return fmt.Errorf("duplicate assertion id %s", a.ID)
		}
		seenAssert[a.ID] = true
		if err := validateAssertion(a); err != nil {
			return fmt.Errorf("assertion %s: %w", a.ID, err)
		}
	}
	return nil
}

func validateEvent(ev *Event) error {
	switch ev.Type {
	case "submit", "retry":
		if ev.ClientID == "" || ev.RequestID == "" {
			return fmt.Errorf("%s requires client_id and request_id", ev.Type)
		}
		if ev.Leader == "" {
			return fmt.Errorf("%s requires leader", ev.Type)
		}
		if ev.Op == nil {
			return fmt.Errorf("%s requires op", ev.Type)
		}
		return validateOp(ev.Op)
	case "deliver", "drop", "duplicate":
		if ev.Select == nil {
			return fmt.Errorf("%s requires select", ev.Type)
		}
		return validateSelect(ev.Select)
	case "deliver_all", "drop_all":
		if ev.Select != nil {
			return validateSelect(ev.Select)
		}
		return nil
	case "restart":
		if ev.Actor == "" {
			return fmt.Errorf("restart requires actor")
		}
		return nil
	case "timeout":
		if ev.Actor == "" {
			return fmt.Errorf("timeout requires actor")
		}
		if ev.Slot < 1 {
			return fmt.Errorf("timeout requires slot >= 1")
		}
		return nil
	default:
		return fmt.Errorf("unknown event type %q", ev.Type)
	}
}

func validateOp(op *Op) error {
	switch op.Type {
	case "put", "append":
		if op.Key == "" {
			return fmt.Errorf("%s requires key", op.Type)
		}
		return nil
	case "get":
		if op.Key == "" {
			return fmt.Errorf("get requires key")
		}
		if op.Value != "" {
			return fmt.Errorf("get does not take a value")
		}
		return nil
	default:
		return fmt.Errorf("unknown op type %q", op.Type)
	}
}

func validateSelect(sel *Select) error {
	if sel.Nth < 0 {
		return fmt.Errorf("select nth must be >= 0")
	}
	if sel.Slot < 0 || sel.Ballot < 0 {
		return fmt.Errorf("select slot and ballot must be >= 0")
	}
	return nil
}

func validateAssertion(a *Assertion) error {
	switch a.Type {
	case "single_chosen":
		if a.Slot < 1 {
			return fmt.Errorf("single_chosen requires slot >= 1")
		}
		if a.Op == nil {
			return fmt.Errorf("single_chosen requires op")
		}
		if a.ClientID == "" || a.RequestID == "" {
			return fmt.Errorf("single_chosen requires client_id and request_id")
		}
		return validateOp(a.Op)
	case "kv_equal":
		if a.Key == "" {
			return fmt.Errorf("kv_equal requires key")
		}
		if a.Value == nil {
			return fmt.Errorf("kv_equal requires value")
		}
		return nil
	case "request_result":
		if a.ClientID == "" || a.RequestID == "" {
			return fmt.Errorf("request_result requires client_id and request_id")
		}
		if a.Status == "" && a.Value == nil {
			return fmt.Errorf("request_result requires status or value")
		}
		return nil
	case "execute_count":
		if a.ClientID == "" || a.RequestID == "" {
			return fmt.Errorf("execute_count requires client_id and request_id")
		}
		if a.Count < 1 {
			return fmt.Errorf("execute_count requires count >= 1")
		}
		return nil
	default:
		return fmt.Errorf("unknown assertion type %q", a.Type)
	}
}
