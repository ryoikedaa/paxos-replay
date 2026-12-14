// Package suite runs the paired regression manifest.
package suite

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/ryoikedaa/paxos-failure-replay/internal/sim"
	"github.com/ryoikedaa/paxos-failure-replay/internal/trace"
	"github.com/ryoikedaa/paxos-failure-replay/internal/variant"
	"github.com/ryoikedaa/paxos-failure-replay/internal/version"
)

// Manifest is the dev suite index.
type Manifest struct {
	Version int    `json:"version"`
	Suite   string `json:"suite"`
	Cases   []Case `json:"cases"`
}

// Case is one paired scenario.
type Case struct {
	ID               string `json:"id"`
	Trace            string `json:"trace"`
	Family           string `json:"family"`
	Mechanism        string `json:"mechanism"`
	BugVariant       string `json:"bug_variant"`
	ReferenceVariant string `json:"reference_variant"`
	AssertionID      string `json:"assertion_id"`
	ExpectedReason   string `json:"expected_reason"`
	Trigger          string `json:"trigger"`
	Bug              string `json:"bug"`
}

// Report is the machine-readable suite result.
type Report struct {
	Command                      string            `json:"command"`
	ToolVersions                 map[string]string `json:"tool_versions"`
	Repeat                       int               `json:"repeat"`
	PairsTotal                   int               `json:"pairs_total"`
	PairsBehavioralAndRepeatable int               `json:"pairs_behavioral_and_repeatable"`
	RepeatabilityRule            string            `json:"repeatability_rule"`
	Cases                        []CaseReport      `json:"cases"`
}

// CaseReport is one scenario across repeats.
type CaseReport struct {
	ID               string         `json:"id"`
	Family           string         `json:"family"`
	Mechanism        string         `json:"mechanism"`
	BugVariant       string         `json:"bug_variant"`
	AssertionID      string         `json:"assertion_id"`
	ExpectedReason   string         `json:"expected_reason"`
	Trigger          string         `json:"trigger"`
	Bug              string         `json:"bug"`
	ReferenceDigest  string         `json:"reference_digest,omitempty"`
	BugDigest        string         `json:"bug_digest,omitempty"`
	DigestsStable    bool           `json:"digests_stable"`
	BehavioralPasses int            `json:"behavioral_passes"`
	PairsCounted     int            `json:"pairs_counted"`
	Repeats          []RepeatReport `json:"repeats"`
}

// RepeatReport is one reference/bug pair.
type RepeatReport struct {
	Repeat     int        `json:"repeat"`
	Reference  RunSummary `json:"reference"`
	Bug        RunSummary `json:"bug"`
	Behavioral bool       `json:"behavioral"`
	Repeatable bool       `json:"repeatable"`
	Counted    bool       `json:"counted"`
	Reason     string     `json:"reason,omitempty"`
}

// RunSummary is one variant execution.
type RunSummary struct {
	ExitCode         int                   `json:"exit_code"`
	Status           string                `json:"status"`
	Digest           string                `json:"digest,omitempty"`
	Error            string                `json:"error,omitempty"`
	FailedAssertions []sim.AssertionResult `json:"failed_assertions,omitempty"`
}

// Load reads a manifest. Trace paths are relative to the manifest directory.
func Load(path string) (*Manifest, string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, "", err
	}
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	var m Manifest
	if err := dec.Decode(&m); err != nil {
		return nil, "", fmt.Errorf("invalid manifest: %w", err)
	}
	if m.Version != 1 {
		return nil, "", fmt.Errorf("unsupported manifest version %d", m.Version)
	}
	if len(m.Cases) == 0 {
		return nil, "", fmt.Errorf("manifest has no cases")
	}
	return &m, filepath.Dir(path), nil
}

// Behavioral reports whether one pair is a real detection.
// Invalid input, stalls, tooling errors, and crashes are not detections.
func Behavioral(ref, bug sim.Result, assertionID, reason string) (bool, string) {
	if ref.Code != 0 {
		return false, fmt.Sprintf("reference status %s", ref.Status)
	}
	if bug.Code != 1 {
		return false, fmt.Sprintf("bug status %s is not an assertion failure", bug.Status)
	}
	for _, a := range bug.Assertions {
		if a.ID == assertionID {
			if a.Pass {
				return false, "named assertion passed"
			}
			if !strings.Contains(a.Reason, reason) {
				return false, fmt.Sprintf("reason %q does not contain %q", a.Reason, reason)
			}
			return true, ""
		}
	}
	return false, "named assertion missing"
}

// Run executes every case repeat times on fresh state.
func Run(m *Manifest, dir, command string, repeat int) (*Report, error) {
	if repeat < 1 {
		return nil, fmt.Errorf("repeat must be >= 1")
	}
	report := &Report{
		Command:           command,
		ToolVersions:      toolVersions(),
		Repeat:            repeat,
		PairsTotal:        len(m.Cases) * repeat,
		RepeatabilityRule: "A pair counts only when that repeat passes the behavioral check and every repeat of the case produced the same reference digest and the same bug digest. A divergent digest zeroes the case.",
	}
	for _, c := range m.Cases {
		cr, err := runCase(c, dir, repeat)
		if err != nil {
			return nil, err
		}
		report.Cases = append(report.Cases, cr)
		report.PairsBehavioralAndRepeatable += cr.PairsCounted
	}
	return report, nil
}

func runCase(c Case, dir string, repeat int) (CaseReport, error) {
	path := c.Trace
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, c.Trace)
	}
	tr, err := trace.Load(path)
	if err != nil {
		return CaseReport{}, fmt.Errorf("case %s: %w", c.ID, err)
	}
	refVar, err := variant.Parse(c.ReferenceVariant)
	if err != nil {
		return CaseReport{}, fmt.Errorf("case %s: %w", c.ID, err)
	}
	bugVar, err := variant.Parse(c.BugVariant)
	if err != nil {
		return CaseReport{}, fmt.Errorf("case %s: %w", c.ID, err)
	}
	cr := CaseReport{
		ID: c.ID, Family: c.Family, Mechanism: c.Mechanism, BugVariant: c.BugVariant,
		AssertionID: c.AssertionID, ExpectedReason: c.ExpectedReason,
		Trigger: c.Trigger, Bug: c.Bug,
	}
	var refDigests, bugDigests []string
	for i := 1; i <= repeat; i++ {
		ref := sim.Run(tr, refVar, sim.Options{})
		bug := sim.Run(tr, bugVar, sim.Options{})
		ok, why := Behavioral(ref, bug, c.AssertionID, c.ExpectedReason)
		rr := RepeatReport{
			Repeat:     i,
			Reference:  summarize(ref),
			Bug:        summarize(bug),
			Behavioral: ok,
			Reason:     why,
		}
		cr.Repeats = append(cr.Repeats, rr)
		refDigests = append(refDigests, ref.Digest)
		bugDigests = append(bugDigests, bug.Digest)
		if ok {
			cr.BehavioralPasses++
		}
	}
	stable := allEqualNonEmpty(refDigests) && allEqualNonEmpty(bugDigests)
	cr.DigestsStable = stable
	if stable {
		cr.ReferenceDigest = refDigests[0]
		cr.BugDigest = bugDigests[0]
	}
	for i := range cr.Repeats {
		cr.Repeats[i].Repeatable = stable
		cr.Repeats[i].Counted = stable && cr.Repeats[i].Behavioral
		if cr.Repeats[i].Counted {
			cr.PairsCounted++
		}
	}
	return cr, nil
}

func summarize(res sim.Result) RunSummary {
	s := RunSummary{ExitCode: res.Code, Status: res.Status, Digest: res.Digest, Error: res.Err}
	for _, a := range res.Assertions {
		if !a.Pass {
			s.FailedAssertions = append(s.FailedAssertions, a)
		}
	}
	return s
}

func allEqualNonEmpty(values []string) bool {
	if len(values) == 0 || values[0] == "" {
		return false
	}
	for _, v := range values[1:] {
		if v != values[0] {
			return false
		}
	}
	return true
}

func toolVersions() map[string]string {
	out := map[string]string{
		"replay": version.Version,
		"go":     runtime.Version(),
		"python": "not recorded",
	}
	if b, err := exec.Command("go", "version").Output(); err == nil {
		out["go_cmd"] = strings.TrimSpace(string(b))
	}
	if b, err := exec.Command("python3", "--version").CombinedOutput(); err == nil {
		out["python"] = strings.TrimSpace(string(b))
	}
	return out
}

// WriteJSON writes a report.
func WriteJSON(path string, report *Report) error {
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(path, data, 0o644)
}
