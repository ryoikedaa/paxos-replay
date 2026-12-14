package sim

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/ryoikedaa/paxos-failure-replay/internal/trace"
)

func (w *World) evaluate(tr *trace.Trace) Result {
	results := make([]AssertionResult, 0, len(tr.Expect.Assertions)+3)
	for _, a := range tr.Expect.Assertions {
		results = append(results, w.checkAssertion(a))
	}
	results = append(results, w.checkInvariants()...)
	code := 0
	status := "pass"
	for _, a := range results {
		if !a.Pass {
			code = 1
			status = "assertion_failed"
			break
		}
	}
	digest, err := w.digest()
	if err != nil {
		return Result{
			TraceID: tr.ID,
			Variant: w.variant.Name,
			Code:    4,
			Status:  "tool_error",
			Err:     err.Error(),
			Debug:   w.debugText(),
		}
	}
	return Result{
		TraceID:    tr.ID,
		Variant:    w.variant.Name,
		Code:       code,
		Status:     status,
		Digest:     digest,
		Assertions: results,
		Debug:      w.debugText(),
	}
}

func (w *World) checkAssertion(a trace.Assertion) AssertionResult {
	switch a.Type {
	case "single_chosen":
		return w.checkSingleChosen(a)
	case "kv_equal":
		return w.checkKV(a)
	case "request_result":
		return w.checkRequest(a)
	case "execute_count":
		return w.checkExecuteCount(a)
	default:
		return AssertionResult{ID: a.ID, Pass: false, Reason: fmt.Sprintf("unknown assertion type %q", a.Type)}
	}
}

func (w *World) checkSingleChosen(a trace.Assertion) AssertionResult {
	want := Command{
		Op: a.Op.Type, Key: a.Op.Key, Value: a.Op.Value,
		ClientID: a.ClientID, RequestID: a.RequestID,
	}
	have := w.chosenSet(a.Slot)
	if len(have) == 0 {
		return AssertionResult{ID: a.ID, Pass: false, Reason: "not-chosen"}
	}
	if len(have) != 1 || have[0] != want.Canon() {
		return AssertionResult{
			ID: a.ID, Pass: false,
			Reason: fmt.Sprintf("chosen-mismatch: have [%s], want %s", strings.Join(have, ", "), want.Canon()),
		}
	}
	return AssertionResult{ID: a.ID, Pass: true}
}

func (w *World) chosenSet(slot int) []string {
	seen := map[string]struct{}{}
	for _, id := range w.order {
		r := w.replicas[id]
		if cmd, ok := r.Chosen[slot]; ok {
			seen[cmd.Canon()] = struct{}{}
		}
		for _, extra := range r.Conflicts[slot] {
			seen[extra.Canon()] = struct{}{}
		}
	}
	out := make([]string, 0, len(seen))
	for s := range seen {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

func (w *World) checkKV(a trace.Assertion) AssertionResult {
	ids := a.Replicas
	if len(ids) == 0 {
		ids = w.order
	}
	want := ""
	if a.Value != nil {
		want = *a.Value
	}
	for _, id := range ids {
		r := w.replicas[id]
		if r == nil {
			return AssertionResult{ID: a.ID, Pass: false, Reason: fmt.Sprintf("unknown replica %s", id)}
		}
		got := r.KV[a.Key]
		if got != want {
			return AssertionResult{
				ID: a.ID, Pass: false,
				Reason: fmt.Sprintf("kv-mismatch on %s: got %q, want %q", id, got, want),
			}
		}
	}
	return AssertionResult{ID: a.ID, Pass: true}
}

func (w *World) checkRequest(a trace.Assertion) AssertionResult {
	var latest *ClientEvent
	for i := range w.clientLog {
		ev := &w.clientLog[i]
		if ev.ClientID == a.ClientID && ev.RequestID == a.RequestID {
			latest = ev
		}
	}
	if latest == nil {
		return AssertionResult{ID: a.ID, Pass: false, Reason: "no-response"}
	}
	if a.Status != "" && latest.Status != a.Status {
		return AssertionResult{
			ID: a.ID, Pass: false,
			Reason: fmt.Sprintf("status-mismatch: got %q, want %q", latest.Status, a.Status),
		}
	}
	if a.Value != nil && latest.Value != *a.Value {
		return AssertionResult{
			ID: a.ID, Pass: false,
			Reason: fmt.Sprintf("result-mismatch: got %q, want %q", latest.Value, *a.Value),
		}
	}
	return AssertionResult{ID: a.ID, Pass: true}
}

func (w *World) checkExecuteCount(a trace.Assertion) AssertionResult {
	found := false
	for _, id := range w.order {
		r := w.replicas[id]
		n := 0
		for _, cmd := range r.History {
			if cmd.ClientID == a.ClientID && cmd.RequestID == a.RequestID {
				n++
			}
		}
		if n == 0 {
			continue
		}
		found = true
		if n != a.Count {
			return AssertionResult{
				ID: a.ID, Pass: false,
				Reason: fmt.Sprintf("execute-count on %s: got %d, want %d", id, n, a.Count),
			}
		}
	}
	if !found {
		return AssertionResult{ID: a.ID, Pass: false, Reason: "execute-count: request not found"}
	}
	return AssertionResult{ID: a.ID, Pass: true}
}

func (w *World) checkInvariants() []AssertionResult {
	return []AssertionResult{
		w.invSingleChosen(),
		w.invPrefix(),
		w.invExecuteOnce(),
	}
}

func (w *World) invSingleChosen() AssertionResult {
	slots := map[int]struct{}{}
	for _, id := range w.order {
		r := w.replicas[id]
		for s := range r.Chosen {
			slots[s] = struct{}{}
		}
		for s := range r.Conflicts {
			slots[s] = struct{}{}
		}
	}
	ordered := make([]int, 0, len(slots))
	for s := range slots {
		ordered = append(ordered, s)
	}
	sort.Ints(ordered)
	for _, s := range ordered {
		have := w.chosenSet(s)
		if len(have) > 1 {
			return AssertionResult{
				ID: "inv-single-chosen", Pass: false,
				Reason: fmt.Sprintf("chosen-mismatch slot %d: [%s]", s, strings.Join(have, ", ")),
			}
		}
	}
	return AssertionResult{ID: "inv-single-chosen", Pass: true}
}

func (w *World) invPrefix() AssertionResult {
	for _, id := range w.order {
		r := w.replicas[id]
		var want []string
		for s := 1; s <= r.AppliedPrefix; s++ {
			cmd, ok := r.Chosen[s]
			if !ok {
				return AssertionResult{
					ID: "inv-prefix", Pass: false,
					Reason: fmt.Sprintf("prefix-mismatch on %s: missing chosen slot %d", id, s),
				}
			}
			want = append(want, cmd.Canon())
		}
		var got []string
		for _, cmd := range r.History {
			got = append(got, cmd.Canon())
		}
		if strings.Join(got, "|") != strings.Join(want, "|") {
			return AssertionResult{
				ID: "inv-prefix", Pass: false,
				Reason: fmt.Sprintf("prefix-mismatch on %s: got [%s], want [%s]", id, strings.Join(got, ", "), strings.Join(want, ", ")),
			}
		}
	}
	return AssertionResult{ID: "inv-prefix", Pass: true}
}

func (w *World) invExecuteOnce() AssertionResult {
	for _, id := range w.order {
		r := w.replicas[id]
		counts := map[string]int{}
		for _, cmd := range r.History {
			if cmd.ClientID == "" || cmd.RequestID == "" {
				continue
			}
			k := cmd.ClientID + "/" + cmd.RequestID
			counts[k]++
		}
		keys := make([]string, 0, len(counts))
		for k := range counts {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if counts[k] > 1 {
				return AssertionResult{
					ID: "inv-execute-once", Pass: false,
					Reason: fmt.Sprintf("execute-count on %s for %s: got %d", id, k, counts[k]),
				}
			}
		}
	}
	return AssertionResult{ID: "inv-execute-once", Pass: true}
}

func (w *World) digest() (string, error) {
	body := digestBody{
		TraceID: w.traceID,
		Variant: w.variant.Name,
	}
	for _, id := range w.order {
		r := w.replicas[id]
		rd := digestReplica{ID: id, AppliedPrefix: r.AppliedPrefix}
		slots := make([]int, 0, len(r.Chosen))
		for s := range r.Chosen {
			slots = append(slots, s)
		}
		for s := range r.Conflicts {
			if _, ok := r.Chosen[s]; !ok {
				slots = append(slots, s)
			}
		}
		sort.Ints(slots)
		for _, s := range slots {
			ch := digestChoice{Slot: s}
			if cmd, ok := r.Chosen[s]; ok {
				ch.Value = cmd.Canon()
			}
			for _, extra := range r.Conflicts[s] {
				ch.Conflicts = append(ch.Conflicts, extra.Canon())
			}
			rd.Chosen = append(rd.Chosen, ch)
		}
		keys := make([]string, 0, len(r.KV))
		for k := range r.KV {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			rd.KV = append(rd.KV, digestKV{Key: k, Value: r.KV[k]})
		}
		for _, cmd := range r.History {
			rd.History = append(rd.History, cmd.Canon())
		}
		reqKeys := make([]string, 0, len(r.Requests))
		for k := range r.Requests {
			reqKeys = append(reqKeys, k)
		}
		sort.Strings(reqKeys)
		for _, k := range reqKeys {
			rec := r.Requests[k]
			rd.Requests = append(rd.Requests, digestRequest{
				Key: k, Status: rec.Status, Result: rec.Result, Executions: rec.Executions, Slot: rec.Slot,
			})
		}
		promSlots := make([]int, 0, len(r.Promised))
		for s := range r.Promised {
			promSlots = append(promSlots, s)
		}
		sort.Ints(promSlots)
		for _, s := range promSlots {
			rd.Promised = append(rd.Promised, digestPromise{Slot: s, Ballot: r.Promised[s]})
		}
		accSlots := make([]int, 0, len(r.Accepted))
		for s := range r.Accepted {
			accSlots = append(accSlots, s)
		}
		sort.Ints(accSlots)
		for _, s := range accSlots {
			acc := r.Accepted[s]
			rd.Accepted = append(rd.Accepted, digestAccept{Slot: s, Ballot: acc.Ballot, Value: acc.Value.Canon()})
		}
		body.Replicas = append(body.Replicas, rd)
	}
	for _, ev := range w.clientLog {
		body.Clients = append(body.Clients, digestClient{
			ClientID: ev.ClientID, RequestID: ev.RequestID, Status: ev.Status, Value: ev.Value,
		})
	}
	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(body); err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(strings.TrimSpace(buf.String())))
	return hex.EncodeToString(sum[:]), nil
}

type digestBody struct {
	TraceID  string          `json:"trace_id"`
	Variant  string          `json:"variant"`
	Replicas []digestReplica `json:"replicas"`
	Clients  []digestClient  `json:"clients"`
}

type digestReplica struct {
	ID            string          `json:"id"`
	AppliedPrefix int             `json:"applied_prefix"`
	Chosen        []digestChoice  `json:"chosen"`
	KV            []digestKV      `json:"kv"`
	History       []string        `json:"history"`
	Requests      []digestRequest `json:"requests"`
	Promised      []digestPromise `json:"promised"`
	Accepted      []digestAccept  `json:"accepted"`
}

type digestChoice struct {
	Slot      int      `json:"slot"`
	Value     string   `json:"value,omitempty"`
	Conflicts []string `json:"conflicts,omitempty"`
}

type digestKV struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

type digestRequest struct {
	Key        string `json:"key"`
	Status     string `json:"status"`
	Result     string `json:"result"`
	Executions int    `json:"executions"`
	Slot       int    `json:"slot"`
}

type digestPromise struct {
	Slot   int `json:"slot"`
	Ballot int `json:"ballot"`
}

type digestAccept struct {
	Slot   int    `json:"slot"`
	Ballot int    `json:"ballot"`
	Value  string `json:"value"`
}

type digestClient struct {
	ClientID  string `json:"client_id"`
	RequestID string `json:"request_id"`
	Status    string `json:"status"`
	Value     string `json:"value"`
}
