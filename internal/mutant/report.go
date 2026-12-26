package mutant

import "time"

// SchemaVersion is bumped when Report changes in a way readers must notice.
const SchemaVersion = 1

// Report is the result of one run. It is written as report.json, is the
// baseline that verify compares against, and is what the MCP tools return.
type Report struct {
	SchemaVersion int           `json:"schemaVersion"`
	Tool          string        `json:"tool"`
	ToolVersion   string        `json:"toolVersion"`
	CreatedAt     time.Time     `json:"createdAt"`
	Base          string        `json:"base"`
	MergeBase     string        `json:"mergeBase"`
	ChangedFiles  int           `json:"changedFiles"`
	ChangedLines  int           `json:"changedLines"`
	Engines       []EngineRun   `json:"engines"`
	Summary       Summary       `json:"summary"`
	Mutants       []Mutant      `json:"mutants"`
	Duration      time.Duration `json:"durationNanos"`
	// Warnings name parts of the change that no mutant can say anything
	// about, such as deleted code. They do not affect the exit code.
	Warnings []string `json:"warnings,omitempty"`
	// EngineArgs are the extra tool arguments the run used, so that verify
	// repeats the same run.
	EngineArgs map[string][]string `json:"engineArgs,omitempty"`
}

// EngineRun records what one adapter did.
type EngineRun struct {
	Engine   string        `json:"engine"`
	Language string        `json:"language"`
	Files    []string      `json:"files"`  // of a failed run: the files left unchecked
	Status   string        `json:"status"` // "ok" or "failed"
	Reason   string        `json:"reason,omitempty"`
	Hint     string        `json:"hint,omitempty"`
	Log      string        `json:"log,omitempty"`
	Mutants  int           `json:"mutants"`
	Duration time.Duration `json:"durationNanos"`
	// Notes tell the user what the engine did to their project beyond
	// running it, such as deleting build output.
	Notes []string `json:"notes,omitempty"`
}

// Engine run statuses.
const (
	EngineOK     = "ok"
	EngineFailed = "failed"
)

// Failed reports whether any engine failed, which makes the result partial.
func (r *Report) Failed() bool {
	for _, e := range r.Engines {
		if e.Status == EngineFailed {
			return true
		}
	}
	return false
}

// Escaped returns the mutants that got past the tests and need a test.
func (r *Report) Escaped() []Mutant {
	return filter(r.Mutants, Mutant.Escaped)
}

// Accepted returns the escaped mutants the project accepts without a test.
func (r *Report) Accepted() []Mutant {
	return filter(r.Mutants, func(m Mutant) bool { return m.Accepted != "" })
}

func filter(ms []Mutant, keep func(Mutant) bool) []Mutant {
	var out []Mutant
	for _, m := range ms {
		if keep(m) {
			out = append(out, m)
		}
	}
	return out
}

// Verification compares a re-run with the baseline it re-checks.
type Verification struct {
	Baseline *Report `json:"-"`
	Current  *Report `json:"current"`
	// NowKilled escaped in the baseline and is detected now.
	NowKilled []Mutant `json:"nowKilled"`
	// StillEscaped escaped in the baseline and still does.
	StillEscaped []Mutant `json:"stillEscaped"`
	// NewEscaped did not escape in the baseline (or did not exist) and does now.
	NewEscaped []Mutant `json:"newEscaped"`
	// Gone escaped in the baseline and no longer exists, usually because the
	// line it was on changed. No test was shown to catch it.
	Gone []Mutant `json:"gone"`
	// Accepted escaped in the baseline and is accepted without a test.
	Accepted []Mutant `json:"accepted"`
	// NotChecked escaped in the baseline, and its engine gave no result now.
	NotChecked []Mutant `json:"notChecked"`
}

// Passed reports whether every escaped mutant is now caught or accepted,
// nothing new escaped and every engine ran. A mutant that merely disappeared
// does not pass: that is also what reverting or hiding the code looks like.
func (v *Verification) Passed() bool {
	return len(v.StillEscaped) == 0 && len(v.NewEscaped) == 0 && len(v.Gone) == 0 &&
		len(v.NotChecked) == 0 && !v.Current.Failed()
}

// Compare matches current against baseline by mutant key. Both must have
// their accepted mutants marked.
func Compare(baseline, current *Report) *Verification {
	v := &Verification{Baseline: baseline, Current: current}
	now := map[string]Mutant{}
	for _, m := range current.Mutants {
		now[m.Key] = m
	}
	failed := map[string]bool{}
	for _, e := range current.Engines {
		if e.Status == EngineFailed {
			failed[e.Engine] = true
		}
	}
	before := map[string]Mutant{}
	for _, m := range baseline.Mutants {
		before[m.Key] = m
		if !m.Status.Escaped() {
			continue
		}
		c, ok := now[m.Key]
		switch {
		case ok && c.Status.Detected():
			v.NowKilled = append(v.NowKilled, c)
		case m.Accepted != "":
			v.Accepted = append(v.Accepted, m)
		case ok: // escaped, or not viable, error or skipped: not proven either way
			v.StillEscaped = append(v.StillEscaped, c)
		case failed[m.Engine]:
			v.NotChecked = append(v.NotChecked, m)
		default:
			v.Gone = append(v.Gone, m)
		}
	}
	for _, c := range current.Mutants {
		if b, ok := before[c.Key]; c.Escaped() && (!ok || !b.Status.Escaped()) {
			v.NewEscaped = append(v.NewEscaped, c)
		}
	}
	return v
}
