// Package variant selects reference behavior or one intentional bug.
package variant

import "fmt"

// Variant selects replica behavior. The zero value is not valid;
// use Parse or Reference.
type Variant struct {
	Name string

	// Quorum is the number of promises or accepts required.
	// Zero means the default majority of 2.
	Quorum int

	// ForgetAccepted omits any previously accepted value from promises.
	ForgetAccepted bool

	// ReexecuteCommitted starts a new slot for a retry whose request id
	// already has a result.
	ReexecuteCommitted bool

	// ReexecuteInflight starts a second slot while the same request id
	// is already queued.
	ReexecuteInflight bool

	// ExecuteMismatch logs a different payload for a reused request id.
	ExecuteMismatch bool

	// ApplyOutOfOrder executes a chosen slot before earlier slots.
	ApplyOutOfOrder bool

	// VolatileAccepts drops accepted proposals on restart.
	VolatileAccepts bool

	// VolatilePromises drops promised ballots on restart.
	VolatilePromises bool

	// StaleRead serves Get from the replica's local map.
	StaleRead bool

	// DoubleApply runs a command again when a duplicate learn arrives.
	DoubleApply bool

	// AcceptLowerBallot accepts a ballot below the promised ballot.
	AcceptLowerBallot bool

	// DedupRequestIDOnly keys the request table by request id alone.
	DedupRequestIDOnly bool
}

// Reference is the correct protocol.
func Reference() Variant {
	return Variant{Name: "reference"}
}

// Parse returns a known variant. Unknown names are rejected.
func Parse(name string) (Variant, error) {
	v, ok := byName[name]
	if !ok {
		return Variant{}, fmt.Errorf("unknown variant %q", name)
	}
	return v, nil
}

// Names lists variant names in a stable order.
func Names() []string {
	return []string{
		"reference",
		"forget_accepted",
		"quorum_of_one",
		"reexecute_retry",
		"reexecute_inflight",
		"mismatch_executes",
		"apply_out_of_order",
		"volatile_accepts",
		"volatile_promises",
		"stale_read",
		"double_apply",
		"accept_lower_ballot",
		"dedup_ignores_client",
	}
}

// QuorumSize is the number of matching replies required.
func (v Variant) QuorumSize() int {
	if v.Quorum > 0 {
		return v.Quorum
	}
	return 2
}

var byName = map[string]Variant{
	"reference": Reference(),
	"forget_accepted": {
		Name:           "forget_accepted",
		ForgetAccepted: true,
	},
	"quorum_of_one": {
		Name:   "quorum_of_one",
		Quorum: 1,
	},
	"reexecute_retry": {
		Name:               "reexecute_retry",
		ReexecuteCommitted: true,
	},
	"reexecute_inflight": {
		Name:              "reexecute_inflight",
		ReexecuteInflight: true,
	},
	"mismatch_executes": {
		Name:            "mismatch_executes",
		ExecuteMismatch: true,
	},
	"apply_out_of_order": {
		Name:            "apply_out_of_order",
		ApplyOutOfOrder: true,
	},
	"volatile_accepts": {
		Name:            "volatile_accepts",
		VolatileAccepts: true,
	},
	"volatile_promises": {
		Name:             "volatile_promises",
		VolatilePromises: true,
	},
	"stale_read": {
		Name:      "stale_read",
		StaleRead: true,
	},
	"double_apply": {
		Name:        "double_apply",
		DoubleApply: true,
	},
	"accept_lower_ballot": {
		Name:              "accept_lower_ballot",
		AcceptLowerBallot: true,
	},
	"dedup_ignores_client": {
		Name:               "dedup_ignores_client",
		DedupRequestIDOnly: true,
	},
}
