package sim

import (
	"errors"
	"fmt"
	"sort"

	"github.com/ryoikedaa/paxos-failure-replay/internal/trace"
	"github.com/ryoikedaa/paxos-failure-replay/internal/variant"
)

const maxSlot = 1000

var (
	errInvalid = fmt.Errorf("invalid input")
	errStall   = fmt.Errorf("step bound exceeded")
)

func invalidf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", errInvalid, fmt.Sprintf(format, args...))
}

func stallf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", errStall, fmt.Sprintf(format, args...))
}

// Options controls replay diagnostics.
type Options struct {
	Verbose bool
}

// World is the single-threaded scheduler and cluster.
type World struct {
	variant   variant.Variant
	replicas  map[string]*Replica
	order     []string
	inflight  []Message
	archive   []Message
	nextMsg   int
	clientLog []ClientEvent
	maxSteps  int
	maxEmit   int
	steps     int
	emitted   int
	verbose   bool
	log       []string
	traceID   string
}

func newWorld(tr *trace.Trace, v variant.Variant, verbose bool) *World {
	w := &World{
		variant:  v,
		replicas: map[string]*Replica{},
		order:    []string{"r1", "r2", "r3"},
		maxSteps: tr.Bounds.MaxSteps,
		maxEmit:  tr.Bounds.MaxMessagesPerStep,
		verbose:  verbose,
		traceID:  tr.ID,
	}
	for i, id := range w.order {
		w.replicas[id] = newReplica(id, i)
	}
	return w
}

// Run executes a validated trace. Callers should parse the trace first;
// Run validates again so a hand-built trace cannot skip checks.
func Run(tr *trace.Trace, v variant.Variant, opt Options) (res Result) {
	defer func() {
		if rec := recover(); rec != nil {
			res.Code = 4
			res.Status = "tool_error"
			res.Err = fmt.Sprint(rec)
		}
	}()
	if tr == nil {
		return Result{Code: 2, Status: "invalid_input", Err: "nil trace", Variant: v.Name}
	}
	if err := tr.Validate(); err != nil {
		return Result{TraceID: tr.ID, Variant: v.Name, Code: 2, Status: "invalid_input", Err: err.Error()}
	}
	if v.Name == "" {
		return Result{TraceID: tr.ID, Variant: v.Name, Code: 2, Status: "invalid_input", Err: "missing variant"}
	}
	w := newWorld(tr, v, opt.Verbose)
	for i := range tr.Events {
		if w.steps >= w.maxSteps {
			return w.finishEarly(3, "step_bound", stallf("trace %s exceeded max_steps %d", tr.ID, w.maxSteps).Error())
		}
		w.steps++
		w.emitted = 0
		ev := tr.Events[i]
		if w.verbose {
			w.logf("step %d %s", ev.Seq, describeEvent(ev))
		}
		if err := w.step(ev); err != nil {
			return w.errResult(err)
		}
	}
	return w.evaluate(tr)
}

func (w *World) finishEarly(code int, status, msg string) Result {
	return Result{
		TraceID: w.traceID,
		Variant: w.variant.Name,
		Code:    code,
		Status:  status,
		Err:     msg,
		Debug:   w.debugText(),
	}
}

func (w *World) errResult(err error) Result {
	code := 4
	status := "tool_error"
	if isErr(err, errInvalid) {
		code = 2
		status = "invalid_input"
	} else if isErr(err, errStall) {
		code = 3
		status = "step_bound"
	}
	return w.finishEarly(code, status, err.Error())
}

func isErr(err, target error) bool {
	return errors.Is(err, target)
}

func describeEvent(ev trace.Event) string {
	s := ev.Type
	if ev.Actor != "" {
		s += " actor=" + ev.Actor
	}
	if ev.Leader != "" {
		s += " leader=" + ev.Leader
	}
	if ev.ClientID != "" {
		s += " " + ev.ClientID + "/" + ev.RequestID
	}
	if ev.Op != nil {
		s += fmt.Sprintf(" op=%s %s=%s", ev.Op.Type, ev.Op.Key, ev.Op.Value)
	}
	if ev.Slot != 0 {
		s += fmt.Sprintf(" slot=%d", ev.Slot)
	}
	if ev.Select != nil {
		s += " select=" + describeSelect(*ev.Select)
	}
	return s
}

func describeSelect(sel trace.Select) string {
	return fmt.Sprintf("type=%s from=%s to=%s slot=%d ballot=%d nth=%d archive=%t",
		sel.Type, sel.From, sel.To, sel.Slot, sel.Ballot, sel.Nth, sel.Archive)
}

func (w *World) logf(format string, args ...any) {
	w.log = append(w.log, fmt.Sprintf(format, args...))
}

func (w *World) step(ev trace.Event) error {
	switch ev.Type {
	case "submit", "retry":
		return w.submit(ev)
	case "deliver":
		return w.deliver(ev.Select)
	case "deliver_all":
		return w.deliverAll(ev.Select)
	case "drop":
		return w.drop(ev.Select)
	case "drop_all":
		return w.dropAll(ev.Select)
	case "duplicate":
		return w.duplicate(ev.Select)
	case "restart":
		return w.restart(ev.Actor)
	case "timeout":
		return w.timeout(ev.Actor, ev.Slot)
	default:
		return invalidf("unknown event type %q", ev.Type)
	}
}

func (w *World) replica(id string) (*Replica, error) {
	r := w.replicas[id]
	if r == nil {
		return nil, invalidf("unknown replica %q", id)
	}
	return r, nil
}

func (w *World) submit(ev trace.Event) error {
	r, err := w.replica(ev.Leader)
	if err != nil {
		return err
	}
	if ev.Op == nil {
		return invalidf("submit missing op")
	}
	cmd := Command{
		Op: ev.Op.Type, Key: ev.Op.Key, Value: ev.Op.Value,
		ClientID: ev.ClientID, RequestID: ev.RequestID, Leader: ev.Leader,
	}
	key := requestKey(cmd, w.variant.DedupRequestIDOnly)
	enqueue := true
	if existing, ok := w.findQueued(r, key); ok {
		if existing.Digest() != cmd.Digest() {
			if !w.variant.ExecuteMismatch {
				w.logClient(cmd, "mismatch", "")
				enqueue = false
			}
		} else if !w.variant.ReexecuteInflight {
			enqueue = false
		}
	} else if rec, ok := r.Requests[key]; ok && rec.Executions > 0 {
		if rec.Digest != cmd.Digest() {
			if !w.variant.ExecuteMismatch {
				w.logClient(cmd, "mismatch", "")
				enqueue = false
			}
		} else if !w.variant.ReexecuteCommitted {
			w.logClient(cmd, rec.Status, rec.Result)
			enqueue = false
		}
	} else if w.variant.StaleRead && cmd.Op == "get" {
		w.logClient(cmd, "ok", r.KV[cmd.Key])
		enqueue = false
	}
	if !enqueue {
		return nil
	}
	r.Queue = append(r.Queue, cmd)
	return w.pump(r)
}

func (w *World) findQueued(r *Replica, key string) (Command, bool) {
	if key == "" {
		return Command{}, false
	}
	for _, c := range r.Queue {
		if requestKey(c, w.variant.DedupRequestIDOnly) == key {
			return c, true
		}
	}
	return Command{}, false
}

func (w *World) logClient(cmd Command, status, value string) {
	w.clientLog = append(w.clientLog, ClientEvent{
		ClientID:  cmd.ClientID,
		RequestID: cmd.RequestID,
		Status:    status,
		Value:     value,
		OpDigest:  cmd.Digest(),
	})
	if w.verbose {
		w.logf("client %s/%s status=%s value=%q", cmd.ClientID, cmd.RequestID, status, value)
	}
}

func (w *World) restart(id string) error {
	r, err := w.replica(id)
	if err != nil {
		return err
	}
	r.Queue = nil
	r.Active = nil
	if w.variant.VolatileAccepts {
		r.Accepted = map[int]AcceptRec{}
	}
	if w.variant.VolatilePromises {
		r.Promised = map[int]int{}
	}
	if w.verbose {
		w.logf("restart %s", id)
	}
	return nil
}

func (w *World) timeout(id string, slot int) error {
	r, err := w.replica(id)
	if err != nil {
		return err
	}
	if r.Active != nil && r.Active.Slot != slot {
		return invalidf("timeout slot %d but %s is proposing slot %d", slot, id, r.Active.Slot)
	}
	if r.Active == nil {
		return nil
	}
	r.Active.Ballot = r.allocBallot()
	r.Active.Phase = "prepare"
	r.Active.Promises = nil
	r.Active.AcceptCount = 0
	r.Active.Value = r.Active.Intend
	if w.verbose {
		w.logf("timeout %s slot=%d ballot=%d", id, slot, r.Active.Ballot)
	}
	return w.broadcast(r, "prepare", r.Active.Slot, r.Active.Ballot, Command{}, false)
}

func (w *World) pump(r *Replica) error {
	if r.Active != nil || len(r.Queue) == 0 {
		return nil
	}
	cmd := r.Queue[0]
	slot := r.nextSlot()
	if slot > maxSlot {
		return stallf("slot %d exceeds cap", slot)
	}
	ballot := r.allocBallot()
	r.Active = &Proposal{
		Slot:   slot,
		Ballot: ballot,
		Intend: cmd,
		Value:  cmd,
		Phase:  "prepare",
	}
	if w.verbose {
		w.logf("propose %s slot=%d ballot=%d %s", r.ID, slot, ballot, cmd.Canon())
	}
	return w.broadcast(r, "prepare", slot, ballot, Command{}, false)
}

func (r *Replica) nextSlot() int {
	max := 0
	for s := range r.Chosen {
		if s > max {
			max = s
		}
	}
	if r.Active != nil && r.Active.Slot > max {
		max = r.Active.Slot
	}
	return max + 1
}

func (w *World) broadcast(r *Replica, typ string, slot, ballot int, value Command, hasValue bool) error {
	for _, id := range w.order {
		if err := w.send(Message{
			From: r.ID, To: id, Type: typ,
			Slot: slot, Ballot: ballot,
			Value: value, HasValue: hasValue, OK: true,
		}); err != nil {
			return err
		}
	}
	return nil
}

func (w *World) send(m Message) error {
	w.emitted++
	if w.emitted > w.maxEmit {
		return stallf("emitted %d messages in one step, cap is %d", w.emitted, w.maxEmit)
	}
	if len(w.inflight) > 100000 || len(w.archive) > 100000 {
		return stallf("message buffer exceeded cap")
	}
	w.nextMsg++
	m.ID = fmt.Sprintf("m%d", w.nextMsg)
	w.inflight = append(w.inflight, m)
	if w.verbose {
		w.logf("  emit %s", m.String())
	}
	return nil
}

func (w *World) deliver(sel *trace.Select) error {
	if sel == nil {
		return invalidf("deliver requires select")
	}
	idx, err := w.matchIndex(w.inflight, *sel)
	if err != nil {
		return err
	}
	m := w.inflight[idx]
	w.inflight = append(w.inflight[:idx], w.inflight[idx+1:]...)
	return w.dispatch(m)
}

func (w *World) deliverAll(sel *trace.Select) error {
	var snap, keep []Message
	for _, m := range w.inflight {
		if sel == nil || matchMsg(m, *sel) {
			snap = append(snap, m)
		} else {
			keep = append(keep, m)
		}
	}
	if len(snap) > w.maxEmit {
		return stallf("deliver_all matched %d messages, cap is %d", len(snap), w.maxEmit)
	}
	w.inflight = keep
	for _, m := range snap {
		if err := w.dispatch(m); err != nil {
			return err
		}
	}
	return nil
}

func (w *World) drop(sel *trace.Select) error {
	if sel == nil {
		return invalidf("drop requires select")
	}
	idx, err := w.matchIndex(w.inflight, *sel)
	if err != nil {
		return err
	}
	if w.verbose {
		w.logf("  drop %s", w.inflight[idx].String())
	}
	w.inflight = append(w.inflight[:idx], w.inflight[idx+1:]...)
	return nil
}

func (w *World) dropAll(sel *trace.Select) error {
	var keep []Message
	for _, m := range w.inflight {
		if sel == nil || matchMsg(m, *sel) {
			if w.verbose {
				w.logf("  drop %s", m.String())
			}
			continue
		}
		keep = append(keep, m)
	}
	w.inflight = keep
	return nil
}

func (w *World) duplicate(sel *trace.Select) error {
	if sel == nil {
		return invalidf("duplicate requires select")
	}
	var pool []Message
	if sel.Archive {
		pool = w.archive
	} else {
		pool = w.inflight
	}
	idx, err := w.matchIndex(pool, *sel)
	if err != nil {
		return err
	}
	m := pool[idx]
	m.ID = ""
	return w.send(m)
}

func (w *World) matchIndex(pool []Message, sel trace.Select) (int, error) {
	n := 0
	for i, m := range pool {
		if matchMsg(m, sel) {
			if n == sel.Nth {
				return i, nil
			}
			n++
		}
	}
	where := "in-flight"
	if sel.Archive {
		where = "archive"
	}
	return -1, invalidf("no %s message matches %s (%d matches)", where, describeSelect(sel), n)
}

func matchMsg(m Message, sel trace.Select) bool {
	if sel.Type != "" && m.Type != sel.Type {
		return false
	}
	if sel.From != "" && m.From != sel.From {
		return false
	}
	if sel.To != "" && m.To != sel.To {
		return false
	}
	if sel.Slot != 0 && m.Slot != sel.Slot {
		return false
	}
	if sel.Ballot != 0 && m.Ballot != sel.Ballot {
		return false
	}
	return true
}

func (w *World) dispatch(m Message) error {
	w.archive = append(w.archive, m)
	if w.verbose {
		w.logf("  dispatch %s", m.String())
	}
	r, err := w.replica(m.To)
	if err != nil {
		return err
	}
	switch m.Type {
	case "prepare":
		return r.onPrepare(w, m)
	case "promise":
		return r.onPromise(w, m)
	case "accept":
		return r.onAccept(w, m)
	case "accepted":
		return r.onAccepted(w, m)
	case "learn":
		return r.onLearn(w, m)
	default:
		return invalidf("unknown message type %q", m.Type)
	}
}

func (r *Replica) onPrepare(w *World, m Message) error {
	promised := r.Promised[m.Slot]
	if m.Ballot <= promised {
		return w.send(Message{
			From: r.ID, To: m.From, Type: "promise",
			Slot: m.Slot, Ballot: m.Ballot, OK: false,
		})
	}
	r.Promised[m.Slot] = m.Ballot
	resp := Message{
		From: r.ID, To: m.From, Type: "promise",
		Slot: m.Slot, Ballot: m.Ballot, OK: true,
	}
	if !w.variant.ForgetAccepted {
		if acc, ok := r.Accepted[m.Slot]; ok {
			resp.HasAccepted = true
			resp.AcceptedBallot = acc.Ballot
			resp.HasValue = true
			resp.Value = acc.Value
		}
	}
	return w.send(resp)
}

func (r *Replica) onPromise(w *World, m Message) error {
	prop := r.Active
	if prop == nil || prop.Phase != "prepare" || prop.Slot != m.Slot || prop.Ballot != m.Ballot {
		return nil
	}
	if !m.OK {
		prop.Phase = "preempted"
		if w.verbose {
			w.logf("  preempt %s slot=%d ballot=%d", r.ID, prop.Slot, prop.Ballot)
		}
		return nil
	}
	prop.Promises = append(prop.Promises, m)
	if len(prop.Promises) < w.variant.QuorumSize() {
		return nil
	}
	prop.Value = pickValue(prop.Promises, prop.Intend)
	prop.Phase = "accept"
	if w.verbose {
		w.logf("  accept-phase %s slot=%d ballot=%d value=%s", r.ID, prop.Slot, prop.Ballot, prop.Value.Canon())
	}
	return w.broadcast(r, "accept", prop.Slot, prop.Ballot, prop.Value, true)
}

func pickValue(promises []Message, intend Command) Command {
	bestIdx := -1
	bestBallot := -1
	for i := range promises {
		p := &promises[i]
		if !p.HasAccepted || !p.HasValue {
			continue
		}
		if bestIdx == -1 || p.AcceptedBallot > bestBallot {
			bestIdx = i
			bestBallot = p.AcceptedBallot
		}
	}
	if bestIdx == -1 {
		return intend
	}
	return promises[bestIdx].Value
}

func (r *Replica) onAccept(w *World, m Message) error {
	promised := r.Promised[m.Slot]
	if m.Ballot < promised && !w.variant.AcceptLowerBallot {
		return w.send(Message{
			From: r.ID, To: m.From, Type: "accepted",
			Slot: m.Slot, Ballot: m.Ballot, OK: false,
		})
	}
	if m.Ballot > promised {
		r.Promised[m.Slot] = m.Ballot
	}
	if m.HasValue {
		r.Accepted[m.Slot] = AcceptRec{Ballot: m.Ballot, Value: m.Value}
	}
	return w.send(Message{
		From: r.ID, To: m.From, Type: "accepted",
		Slot: m.Slot, Ballot: m.Ballot, OK: true,
		HasValue: m.HasValue, Value: m.Value,
	})
}

func (r *Replica) onAccepted(w *World, m Message) error {
	prop := r.Active
	if prop == nil || prop.Phase != "accept" || prop.Slot != m.Slot || prop.Ballot != m.Ballot {
		return nil
	}
	if !m.OK {
		prop.Phase = "preempted"
		if w.verbose {
			w.logf("  accept-nack %s slot=%d ballot=%d", r.ID, prop.Slot, prop.Ballot)
		}
		return nil
	}
	prop.AcceptCount++
	if prop.AcceptCount < w.variant.QuorumSize() {
		return nil
	}
	prop.Phase = "decided"
	return w.onDecided(r, prop)
}

func (w *World) onDecided(r *Replica, prop *Proposal) error {
	if w.verbose {
		w.logf("  decided %s slot=%d %s", r.ID, prop.Slot, prop.Value.Canon())
	}
	observeChosen(r, prop.Slot, prop.Value)
	if err := w.broadcast(r, "learn", prop.Slot, prop.Ballot, prop.Value, true); err != nil {
		return err
	}
	return w.finishProposal(r, prop)
}

func observeChosen(r *Replica, slot int, value Command) {
	if prev, ok := r.Chosen[slot]; ok {
		if !prev.Equal(value) {
			r.Conflicts[slot] = append(r.Conflicts[slot], value)
		}
		return
	}
	r.Chosen[slot] = value
}

func (w *World) finishProposal(r *Replica, prop *Proposal) error {
	chosen := prop.Value
	if len(r.Queue) > 0 && r.Queue[0].SameID(prop.Intend) && chosen.SameID(prop.Intend) {
		r.Queue = r.Queue[1:]
	}
	r.Active = nil
	return w.pump(r)
}

func (r *Replica) onLearn(w *World, m Message) error {
	if !m.HasValue {
		return invalidf("learn %s missing value", m.ID)
	}
	if prev, ok := r.Chosen[m.Slot]; ok && !prev.Equal(m.Value) {
		r.Conflicts[m.Slot] = append(r.Conflicts[m.Slot], m.Value)
		return nil
	}
	if _, ok := r.Chosen[m.Slot]; !ok {
		r.Chosen[m.Slot] = m.Value
	}
	if r.Applied[m.Slot] {
		if w.variant.DoubleApply {
			w.execute(r, m.Slot, m.Value)
		}
		return nil
	}
	if w.variant.ApplyOutOfOrder {
		w.execute(r, m.Slot, m.Value)
		r.Applied[m.Slot] = true
		return nil
	}
	w.applyPrefix(r)
	return nil
}

func (w *World) applyPrefix(r *Replica) {
	for guard := 0; guard < maxSlot; guard++ {
		next := r.AppliedPrefix + 1
		cmd, ok := r.Chosen[next]
		if !ok {
			return
		}
		if !r.Applied[next] {
			w.execute(r, next, cmd)
			r.Applied[next] = true
		}
		r.AppliedPrefix = next
	}
}

func (w *World) execute(r *Replica, slot int, cmd Command) {
	if cmd.ClientID != "" {
		key := requestKey(cmd, w.variant.DedupRequestIDOnly)
		if !w.variant.ExecuteMismatch {
			if rec, ok := r.Requests[key]; ok && rec.Executions > 0 && rec.Digest != cmd.Digest() {
				return
			}
		}
	}
	status, result := "ok", ""
	switch cmd.Op {
	case "put":
		r.KV[cmd.Key] = cmd.Value
		result = cmd.Value
	case "append":
		r.KV[cmd.Key] = r.KV[cmd.Key] + cmd.Value
		result = r.KV[cmd.Key]
	case "get":
		result = r.KV[cmd.Key]
	default:
		return
	}
	if cmd.ClientID != "" {
		key := requestKey(cmd, w.variant.DedupRequestIDOnly)
		rec := r.Requests[key]
		rec.Digest = cmd.Digest()
		rec.Status = status
		rec.Result = result
		rec.Slot = slot
		rec.Executions++
		r.Requests[key] = rec
	}
	r.History = append(r.History, cmd)
	if cmd.Leader != "" && r.ID == cmd.Leader && cmd.ClientID != "" {
		w.logClient(cmd, status, result)
	}
	if w.verbose {
		w.logf("  apply %s slot=%d %s -> %s", r.ID, slot, cmd.Canon(), result)
	}
}

func (w *World) debugText() string {
	if !w.verbose && len(w.log) == 0 {
		return ""
	}
	lines := append([]string{}, w.log...)
	lines = append(lines, "final inflight:")
	if len(w.inflight) == 0 {
		lines = append(lines, "  (empty)")
	}
	for _, m := range w.inflight {
		lines = append(lines, "  "+m.String())
	}
	ids := append([]string{}, w.order...)
	sort.Strings(ids)
	for _, id := range ids {
		r := w.replicas[id]
		lines = append(lines, fmt.Sprintf("replica %s applied_prefix=%d kv=%v", id, r.AppliedPrefix, r.KV))
		slots := make([]int, 0, len(r.Chosen))
		for s := range r.Chosen {
			slots = append(slots, s)
		}
		sort.Ints(slots)
		for _, s := range slots {
			lines = append(lines, fmt.Sprintf("  chosen[%d]=%s conflicts=%d", s, r.Chosen[s].Canon(), len(r.Conflicts[s])))
		}
	}
	out := ""
	for _, ln := range lines {
		out += ln + "\n"
	}
	return out
}
