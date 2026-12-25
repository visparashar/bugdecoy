package mutant

import (
	"testing"
)

func TestStatusPredicates(t *testing.T) {
	escaped := map[Status]bool{Survived: true, NoCoverage: true}
	detected := map[Status]bool{Killed: true, Timeout: true}
	for _, s := range []Status{Killed, Survived, NoCoverage, Timeout, NotViable, Error, Skipped} {
		if got := s.Escaped(); got != escaped[s] {
			t.Errorf("%s.Escaped() = %v", s, got)
		}
		if got := s.Detected(); got != detected[s] {
			t.Errorf("%s.Detected() = %v", s, got)
		}
	}
}

func TestAssignKeysIgnoresLineNumbers(t *testing.T) {
	a := []Mutant{{Engine: "pit", File: "A.java", Line: 10, Mutator: "M", Description: "d", Original: "x >= 1"}}
	b := []Mutant{{Engine: "pit", File: "A.java", Line: 42, Mutator: "M", Description: "d", Original: "x  >=  1"}}
	AssignKeys(a)
	AssignKeys(b)
	if a[0].Key == "" || a[0].Key != b[0].Key {
		t.Fatalf("keys differ across a line shift: %q vs %q", a[0].Key, b[0].Key)
	}
	if len(a[0].Key) != 12 {
		t.Errorf("key length = %d, want 12", len(a[0].Key))
	}
}

func TestAssignKeysDistinguishesDuplicates(t *testing.T) {
	ms := []Mutant{
		{Engine: "go", File: "a.go", Line: 9, Mutator: "M", Original: "x++"},
		{Engine: "go", File: "a.go", Line: 3, Mutator: "M", Original: "x++"},
		{Engine: "go", File: "a.go", Line: 3, Mutator: "N", Original: "x++"},
	}
	AssignKeys(ms)
	seen := map[string]bool{}
	for _, m := range ms {
		if seen[m.Key] {
			t.Fatalf("duplicate key %q", m.Key)
		}
		seen[m.Key] = true
	}
	// The earlier line keeps the unnumbered key, whatever the input order.
	again := []Mutant{ms[1], ms[0]}
	AssignKeys(again)
	if again[0].Key != ms[1].Key || again[1].Key != ms[0].Key {
		t.Error("keys depend on input order")
	}
}

func TestSort(t *testing.T) {
	ms := []Mutant{
		{File: "b", Line: 1},
		{File: "a", Line: 2, Column: 5},
		{File: "a", Line: 2, Column: 1, Description: "z"},
		{File: "a", Line: 2, Column: 1, Description: "y"},
		{File: "a", Line: 1},
	}
	Sort(ms)
	want := []string{"a:1:0:", "a:2:1:y", "a:2:1:z", "a:2:5:", "b:1:0:"}
	for i, m := range ms {
		if got := m.File + ":" + itoa(m.Line) + ":" + itoa(m.Column) + ":" + m.Description; got != want[i] {
			t.Errorf("position %d = %s, want %s", i, got, want[i])
		}
	}
}

func itoa(n int) string { return string(rune('0' + n)) }

func TestSummaryScore(t *testing.T) {
	s := Summarize([]Mutant{
		{Status: Killed}, {Status: Killed}, {Status: Timeout},
		{Status: Survived}, {Status: NoCoverage},
		{Status: NotViable}, {Status: Error}, {Status: Skipped},
	})
	want := Summary{Total: 8, Killed: 2, Survived: 1, NoCoverage: 1, Timeout: 1, NotViable: 1, Error: 1, Skipped: 1}
	if s != want {
		t.Fatalf("Summarize = %+v, want %+v", s, want)
	}
	if s.Detected() != 3 || s.Escaped() != 2 || s.Tested() != 5 {
		t.Errorf("detected/escaped/tested = %d/%d/%d", s.Detected(), s.Escaped(), s.Tested())
	}
	score, ok := s.Score()
	if !ok || score != 60 {
		t.Errorf("Score = %v, %v; want 60, true", score, ok)
	}
}

func TestAcceptedMutantsDoNotCount(t *testing.T) {
	r := &Report{Mutants: []Mutant{{Status: Killed}, {Status: Survived}, {Status: Survived, Accepted: "why"}, {Status: NoCoverage, Accepted: "why"}}}
	s := Summarize(r.Mutants)
	if want := (Summary{Total: 4, Killed: 1, Survived: 1, Accepted: 2}); s != want {
		t.Errorf("Summarize = %+v, want %+v", s, want)
	}
	if score, _ := s.Score(); score != 50 {
		t.Errorf("Score = %v, want 50", score)
	}
	if got := r.Escaped(); len(got) != 1 || got[0].Accepted != "" {
		t.Errorf("Escaped = %+v", got)
	}
	if got := r.Accepted(); len(got) != 2 || got[0].Accepted != "why" || got[1].Accepted != "why" {
		t.Errorf("Accepted = %+v", got)
	}
}

func TestScoreUnavailableWhenNothingTested(t *testing.T) {
	s := Summarize([]Mutant{{Status: NotViable}, {Status: Error}})
	if _, ok := s.Score(); ok {
		t.Error("a score was reported although no mutant was tested")
	}
}

func TestReportHelpers(t *testing.T) {
	r := &Report{
		Engines: []EngineRun{{Status: EngineOK}},
		Mutants: []Mutant{{Key: "k1", Status: Killed}, {Key: "k2", Status: Survived}, {Key: "k3", Status: NoCoverage}},
	}
	if r.Failed() {
		t.Error("Failed with every engine ok")
	}
	if got := len(r.Escaped()); got != 2 {
		t.Errorf("Escaped = %d, want 2", got)
	}
	r.Engines = append(r.Engines, EngineRun{Status: EngineFailed})
	if !r.Failed() {
		t.Error("not Failed with a failed engine")
	}
}

func TestCompare(t *testing.T) {
	baseline := &Report{Mutants: []Mutant{
		{Key: "fixed", Status: Survived},
		{Key: "still", Status: NoCoverage},
		{Key: "gone", Status: Survived},
		{Key: "was-killed", Status: Killed},
		{Key: "unproven", Status: Survived},
	}}
	current := &Report{Engines: []EngineRun{{Status: EngineOK}}, Mutants: []Mutant{
		{Key: "fixed", Status: Killed},
		{Key: "still", Status: Survived},
		{Key: "was-killed", Status: Survived},
		{Key: "brand-new", Status: NoCoverage},
		{Key: "unproven", Status: NotViable},
	}}
	v := Compare(baseline, current)
	keys := func(ms []Mutant) []string {
		var out []string
		for _, m := range ms {
			out = append(out, m.Key)
		}
		return out
	}
	check := func(name string, got []Mutant, want ...string) {
		t.Helper()
		g := keys(got)
		if len(g) != len(want) {
			t.Errorf("%s = %v, want %v", name, g, want)
			return
		}
		for i := range g {
			if g[i] != want[i] {
				t.Errorf("%s = %v, want %v", name, g, want)
				return
			}
		}
	}
	check("NowKilled", v.NowKilled, "fixed")
	check("StillEscaped", v.StillEscaped, "still", "unproven")
	check("Gone", v.Gone, "gone")
	check("NewEscaped", v.NewEscaped, "was-killed", "brand-new")
	if v.Passed() {
		t.Error("Passed despite escaped mutants")
	}
}

func TestComparePasses(t *testing.T) {
	baseline := &Report{Mutants: []Mutant{{Key: "a", Status: Survived}}}
	current := &Report{Mutants: []Mutant{{Key: "a", Status: Timeout}}}
	v := Compare(baseline, current)
	if !v.Passed() {
		t.Fatal("did not pass when the escaped mutant is now detected")
	}
	current.Engines = []EngineRun{{Status: EngineFailed}}
	if v.Passed() {
		t.Error("passed although an engine failed")
	}
}

func keyOf(m Mutant) string {
	ms := []Mutant{m}
	AssignKeys(ms)
	return ms[0].Key
}

func TestAssignKeysNumbersLaterDuplicates(t *testing.T) {
	proto := Mutant{Engine: "e", File: "b.go", Mutator: "M", Original: "x++"}
	lone := keyOf(proto)
	for name, ms := range map[string][]Mutant{
		"by line":   {{Engine: "e", File: "b.go", Line: 9, Mutator: "M", Original: "x++"}, {Engine: "e", File: "b.go", Line: 2, Mutator: "M", Original: "x++"}},
		"by column": {{Engine: "e", File: "b.go", Line: 2, Column: 9, Mutator: "M", Original: "x++"}, {Engine: "e", File: "b.go", Line: 2, Column: 3, Mutator: "M", Original: "x++"}},
	} {
		AssignKeys(ms)
		if ms[1].Key != lone {
			t.Errorf("%s: the earlier duplicate should keep the plain key", name)
		}
		if ms[0].Key == lone || ms[0].Key == ms[1].Key {
			t.Errorf("%s: the later duplicate needs its own key", name)
		}
	}
	// Mutants in different files never share an identity, so files only
	// order the numbering; a lone mutant per file keeps its plain key.
	other := Mutant{Engine: "e", File: "a.go", Mutator: "M", Original: "x++"}
	ms := []Mutant{proto, other}
	AssignKeys(ms)
	if ms[0].Key != lone || ms[1].Key != keyOf(other) {
		t.Error("keys of distinct files were numbered")
	}
}

func TestSortIsTotal(t *testing.T) {
	ms := []Mutant{
		{File: "b", Line: 2}, {File: "b", Line: 1}, {File: "a", Line: 3, Column: 2},
		{File: "a", Line: 3, Column: 1}, {File: "a", Line: 1, Description: "y"}, {File: "a", Line: 1, Description: "x"},
	}
	Sort(ms)
	want := []Mutant{
		{File: "a", Line: 1, Description: "x"}, {File: "a", Line: 1, Description: "y"}, {File: "a", Line: 3, Column: 1},
		{File: "a", Line: 3, Column: 2}, {File: "b", Line: 1}, {File: "b", Line: 2},
	}
	for i := range want {
		if ms[i].File != want[i].File || ms[i].Line != want[i].Line || ms[i].Column != want[i].Column || ms[i].Description != want[i].Description {
			t.Fatalf("Sort order = %+v", ms)
		}
	}
}

// Every way a mutant can go missing without a test catching it.
func TestCompareOnlyPassesOnProof(t *testing.T) {
	ran := func(status string, ms ...Mutant) *Report {
		return &Report{Engines: []EngineRun{{Engine: "e", Status: status}}, Mutants: ms}
	}
	escaped := Mutant{Key: "k", Engine: "e", Status: Survived}
	accepted := escaped
	accepted.Accepted = "why"
	killed := escaped
	killed.Status = Killed
	broken := escaped
	broken.Status = Error
	count := func(v *Verification) [5]int {
		return [5]int{len(v.NowKilled), len(v.StillEscaped), len(v.Gone), len(v.Accepted), len(v.NotChecked)}
	}
	for name, tt := range map[string]struct {
		before Mutant
		now    *Report
		want   [5]int // now killed, still escaped, gone, accepted, not checked
		passed bool
	}{
		"killed":                    {escaped, ran(EngineOK, killed), [5]int{1, 0, 0, 0, 0}, true},
		"gone":                      {escaped, ran(EngineOK), [5]int{0, 0, 1, 0, 0}, false},
		"gone, no engine needed":    {escaped, &Report{}, [5]int{0, 0, 1, 0, 0}, false},
		"engine failed":             {escaped, ran(EngineFailed), [5]int{0, 0, 0, 0, 1}, false},
		"checked by a partial run":  {escaped, ran(EngineFailed, killed), [5]int{1, 0, 0, 0, 0}, false},
		"accepted":                  {accepted, ran(EngineOK, accepted), [5]int{0, 0, 0, 1, 0}, true},
		"accepted, now killed":      {accepted, ran(EngineOK, killed), [5]int{1, 0, 0, 0, 0}, true},
		"accepted, then gone":       {accepted, ran(EngineOK), [5]int{0, 0, 0, 1, 0}, true},
		"accepted, not proven now":  {accepted, ran(EngineOK, broken), [5]int{0, 0, 0, 1, 0}, true},
		"not proven either way now": {escaped, ran(EngineOK, broken), [5]int{0, 1, 0, 0, 0}, false},
	} {
		v := Compare(ran(EngineOK, tt.before), tt.now)
		if count(v) != tt.want || v.Passed() != tt.passed || len(v.NewEscaped) != 0 {
			t.Errorf("%s: %v passed %v, want %v passed %v", name, count(v), v.Passed(), tt.want, tt.passed)
		}
	}
}

func TestPassedNeedsNoNewEscapes(t *testing.T) {
	v := &Verification{Current: &Report{}, NewEscaped: []Mutant{{Key: "n"}}}
	if v.Passed() {
		t.Error("passed with a newly escaping mutant")
	}
	v = &Verification{Current: &Report{}, StillEscaped: []Mutant{{Key: "s"}}}
	if v.Passed() {
		t.Error("passed with a still escaping mutant")
	}
}
