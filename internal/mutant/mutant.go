// Package mutant defines the language-neutral result schema that every engine
// adapter maps its tool's output into.
package mutant

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strconv"
	"strings"
)

// Status is the outcome of one mutant, normalised across engines.
type Status string

// Normalised statuses. Engines map their own vocabularies onto these.
const (
	Killed     Status = "killed"      // a test failed: the tests caught the change
	Survived   Status = "survived"    // tests ran the code and all still passed
	NoCoverage Status = "no_coverage" // no test executes the mutated code
	Timeout    Status = "timeout"     // tests hung or crashed; counted as detected
	NotViable  Status = "not_viable"  // the mutant did not compile or load
	Error      Status = "error"       // the engine could not evaluate the mutant
	Skipped    Status = "skipped"     // the engine chose not to run it
)

// Escaped reports whether the mutant got past the tests.
func (s Status) Escaped() bool { return s == Survived || s == NoCoverage }

// Detected reports whether the tests noticed the mutant.
func (s Status) Detected() bool { return s == Killed || s == Timeout }

// Mutant is one deliberate change to the code under test and its outcome.
type Mutant struct {
	// Key identifies the mutant across runs without depending on its line
	// number, so that adding tests or shifting code does not lose track of it.
	Key         string   `json:"key"`
	Engine      string   `json:"engine"`
	File        string   `json:"file"`
	Line        int      `json:"line"`
	Column      int      `json:"column,omitempty"`
	Function    string   `json:"function,omitempty"`
	Mutator     string   `json:"mutator"`
	Kind        Kind     `json:"kind"`
	Description string   `json:"description"`
	Original    string   `json:"original,omitempty"`
	Mutated     string   `json:"mutated,omitempty"`
	Status      Status   `json:"status"`
	CoveredBy   []string `json:"coveredBy,omitempty"`
	KilledBy    []string `json:"killedBy,omitempty"`
	Hint        string   `json:"hint,omitempty"`
	// Accepted is the project's reason why no test can catch this escaped
	// mutant. It is empty for every other mutant.
	Accepted string `json:"accepted,omitempty"`
}

// Escaped reports whether the mutant got past the tests and needs a test.
func (m Mutant) Escaped() bool { return m.Status.Escaped() && m.Accepted == "" }

// identity is the part of a mutant that stays the same while tests change.
func (m Mutant) identity() string {
	return strings.Join([]string{
		m.Engine, m.File, m.Function, m.Mutator, m.Description,
		normalizeCode(m.Original), normalizeCode(m.Mutated),
	}, "\x1f")
}

func normalizeCode(s string) string { return strings.Join(strings.Fields(s), " ") }

// AssignKeys gives every mutant a stable key. Mutants that would otherwise
// share a key (the same change on two identical lines) are numbered in line
// order so that each still gets a distinct key.
func AssignKeys(ms []Mutant) {
	order := make([]int, len(ms))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool {
		ma, mb := ms[order[a]], ms[order[b]]
		if ma.File != mb.File {
			return ma.File < mb.File
		}
		if ma.Line != mb.Line {
			return ma.Line < mb.Line
		}
		return ma.Column < mb.Column
	})
	seen := map[string]int{}
	for _, i := range order {
		id := ms[i].identity()
		n := seen[id]
		seen[id] = n + 1
		if n > 0 {
			id += "\x1f" + strconv.Itoa(n)
		}
		sum := sha256.Sum256([]byte(id))
		ms[i].Key = hex.EncodeToString(sum[:])[:12]
	}
}

// Sort orders mutants by file, line and column for stable output.
func Sort(ms []Mutant) {
	sort.SliceStable(ms, func(a, b int) bool {
		if ms[a].File != ms[b].File {
			return ms[a].File < ms[b].File
		}
		if ms[a].Line != ms[b].Line {
			return ms[a].Line < ms[b].Line
		}
		if ms[a].Column != ms[b].Column {
			return ms[a].Column < ms[b].Column
		}
		return ms[a].Description < ms[b].Description
	})
}

// Summary counts mutants by status.
type Summary struct {
	Total      int `json:"total"`
	Killed     int `json:"killed"`
	Survived   int `json:"survived"`
	NoCoverage int `json:"noCoverage"`
	Timeout    int `json:"timeout"`
	NotViable  int `json:"notViable"`
	Error      int `json:"error"`
	Skipped    int `json:"skipped"`
	Accepted   int `json:"accepted"` // escaped, but no test can catch them
}

// Summarize counts the statuses of ms. Accepted mutants are counted apart,
// so they neither lower the score nor raise it.
func Summarize(ms []Mutant) Summary {
	s := Summary{Total: len(ms)}
	for _, m := range ms {
		if m.Accepted != "" {
			s.Accepted++
			continue
		}
		switch m.Status {
		case Killed:
			s.Killed++
		case Survived:
			s.Survived++
		case NoCoverage:
			s.NoCoverage++
		case Timeout:
			s.Timeout++
		case NotViable:
			s.NotViable++
		case Error:
			s.Error++
		case Skipped:
			s.Skipped++
		}
	}
	return s
}

// Detected is the number of mutants the tests noticed.
func (s Summary) Detected() int { return s.Killed + s.Timeout }

// Escaped is the number of mutants that got past the tests.
func (s Summary) Escaped() int { return s.Survived + s.NoCoverage }

// Tested is the number of mutants with a meaningful verdict.
func (s Summary) Tested() int { return s.Detected() + s.Escaped() }

// Score is the percentage of tested mutants that were detected. ok is false
// when nothing was tested, because 0% would then be misleading.
func (s Summary) Score() (score float64, ok bool) {
	if s.Tested() == 0 {
		return 0, false
	}
	return 100 * float64(s.Detected()) / float64(s.Tested()), true
}
