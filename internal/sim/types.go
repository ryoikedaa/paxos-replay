package sim

import "fmt"

// Command is the value chosen for a slot. Leader is the replica that
// contacted the client; it is not part of equality.
type Command struct {
	Op        string
	Key       string
	Value     string
	ClientID  string
	RequestID string
	Leader    string
}

// Equal reports whether two commands are the same replicated operation.
// Leader is ignored because it is routing metadata.
func (c Command) Equal(o Command) bool {
	return c.Op == o.Op && c.Key == o.Key && c.Value == o.Value &&
		c.ClientID == o.ClientID && c.RequestID == o.RequestID
}

// SameID reports whether both commands carry the same client and request id.
func (c Command) SameID(o Command) bool {
	return c.ClientID != "" && c.RequestID != "" &&
		c.ClientID == o.ClientID && c.RequestID == o.RequestID
}

// Digest is the payload identity used for mismatch detection.
func (c Command) Digest() string {
	return c.Op + "\x00" + c.Key + "\x00" + c.Value
}

// Canon is a stable one-line form for logs and digests.
func (c Command) Canon() string {
	s := c.Op + " " + c.Key
	if c.Op != "get" {
		s += "=" + c.Value
	}
	if c.ClientID != "" {
		s += " " + c.ClientID + "/" + c.RequestID
	}
	return s
}

func requestKey(c Command, requestIDOnly bool) string {
	if c.ClientID == "" && c.RequestID == "" {
		return ""
	}
	if requestIDOnly {
		return c.RequestID
	}
	return c.ClientID + "\x00" + c.RequestID
}

// Message is an in-process Paxos message. Nothing is delivered unless the
// scheduler says so.
type Message struct {
	ID             string
	From           string
	To             string
	Type           string
	Slot           int
	Ballot         int
	OK             bool
	HasAccepted    bool
	AcceptedBallot int
	HasValue       bool
	Value          Command
}

func (m Message) String() string {
	s := fmt.Sprintf("%s %s %s->%s slot=%d ballot=%d ok=%t", m.ID, m.Type, m.From, m.To, m.Slot, m.Ballot, m.OK)
	if m.HasAccepted {
		s += fmt.Sprintf(" accepted_ballot=%d", m.AcceptedBallot)
	}
	if m.HasValue {
		s += " value=" + m.Value.Canon()
	}
	return s
}

// AcceptRec is an accepted proposal stored in stable state.
type AcceptRec struct {
	Ballot int
	Value  Command
}

// RequestRec is the replicated result for one request identity.
type RequestRec struct {
	Digest     string
	Status     string
	Result     string
	Slot       int
	Executions int
}

// Proposal is a replica's in-progress ballot. It is transient.
type Proposal struct {
	Slot        int
	Ballot      int
	Intend      Command
	Value       Command
	Phase       string
	Promises    []Message
	AcceptCount int
}

// Replica splits stable state from the in-memory proposal queue.
type Replica struct {
	ID    string
	Index int

	// Stable across restart.
	Promised      map[int]int
	Accepted      map[int]AcceptRec
	Chosen        map[int]Command
	Conflicts     map[int][]Command
	Applied       map[int]bool
	AppliedPrefix int
	KV            map[string]string
	Requests      map[string]RequestRec
	History       []Command
	NextBallot    int

	// Transient. Restart clears these.
	Queue  []Command
	Active *Proposal
}

func newReplica(id string, index int) *Replica {
	return &Replica{
		ID:         id,
		Index:      index,
		Promised:   map[int]int{},
		Accepted:   map[int]AcceptRec{},
		Chosen:     map[int]Command{},
		Conflicts:  map[int][]Command{},
		Applied:    map[int]bool{},
		KV:         map[string]string{},
		Requests:   map[string]RequestRec{},
		NextBallot: index + 1,
	}
}

func (r *Replica) allocBallot() int {
	b := r.NextBallot
	r.NextBallot += 3
	return b
}

// ClientEvent is one client-visible response, in delivery order.
type ClientEvent struct {
	ClientID  string
	RequestID string
	Status    string
	Value     string
	OpDigest  string
}

// AssertionResult is one evaluated assertion.
type AssertionResult struct {
	ID     string `json:"id"`
	Pass   bool   `json:"pass"`
	Reason string `json:"reason,omitempty"`
}

// Result is the outcome of one replay.
type Result struct {
	TraceID    string            `json:"trace_id"`
	Variant    string            `json:"variant"`
	Code       int               `json:"exit_code"`
	Status     string            `json:"result"`
	Err        string            `json:"error,omitempty"`
	Digest     string            `json:"digest,omitempty"`
	Assertions []AssertionResult `json:"assertions"`
	Debug      string            `json:"-"`
}
