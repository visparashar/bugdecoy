package report

import (
	"fmt"
	"strings"

	"github.com/visparashar/catchcheck/internal/meta"
	"github.com/visparashar/catchcheck/internal/mutant"
)

// Headline is a one-line verdict for a run. It never shows a score when
// nothing could be tested or an engine failed, because a 0% there would be
// read as "the tests are useless" when the truth is "we could not tell". It
// also names what the verdict leaves out, so that it cannot sound better than
// the run was.
func Headline(r *mutant.Report) string {
	text := verdict(r)
	if r.Summary.Tested() == 0 {
		if len(r.Warnings) > 0 {
			text += ", but see the warnings"
		}
		return text
	}
	if n := r.Summary.Accepted; n > 0 {
		text += fmt.Sprintf(", %d more accepted without a test", n)
	}
	if r.Failed() {
		text += ", but some files were not checked"
	}
	return text
}

func verdict(r *mutant.Report) string {
	s := r.Summary
	escaped := s.Escaped()
	switch {
	case r.Failed() && s.Tested() == 0:
		return "No result: the mutation engine could not run (see Engine problems)"
	case s.Tested() == 0 && s.Accepted > 0:
		return fmt.Sprintf("Nothing left to check: %s on the changed lines accepted without a test",
			plural(s.Accepted, "mutant", "mutants"))
	case s.Tested() == 0 && r.ChangedLines == 0:
		return "Nothing to check: no changed lines"
	case s.Tested() == 0:
		return "Nothing to check: the changed lines have no code the engines can mutate"
	case escaped == 0 && s.Tested() == 1:
		return "The one mutant on the changed lines was caught by the tests"
	case escaped == 0:
		return fmt.Sprintf("All %d mutants on the changed lines were caught by the tests", s.Tested())
	case s.Tested() == 1:
		return "The one mutant on the changed lines escaped the tests"
	default:
		return fmt.Sprintf("%d of %d mutants on the changed lines escaped the tests", escaped, s.Tested())
	}
}

// ScoreText renders the score, or says why there is none.
func ScoreText(r *mutant.Report) string {
	score, ok := r.Summary.Score()
	if !ok {
		return "n/a (nothing was tested)"
	}
	text := fmt.Sprintf("%.0f%% (%d of %d detected)", score, r.Summary.Detected(), r.Summary.Tested())
	if r.Failed() {
		text += ", partial: an engine failed"
	}
	return text
}

// Markdown renders a run as a report a coding agent can act on directly.
func Markdown(r *mutant.Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Mutation check: %s\n\n", Headline(r))
	fmt.Fprintf(&b, "- **Compared with:** `%s` (merge base `%s`)\n", r.Base, short(r.MergeBase))
	fmt.Fprintf(&b, "- **Changed:** %s, %s\n", plural(r.ChangedFiles, "file", "files"), plural(r.ChangedLines, "line", "lines"))
	fmt.Fprintf(&b, "- **Score on changed lines:** %s\n", ScoreText(r))
	if engines := engineList(r); engines != "" {
		fmt.Fprintf(&b, "- **Engines:** %s\n", engines)
	}
	for _, e := range r.Engines {
		for _, n := range e.Notes {
			fmt.Fprintf(&b, "- **Note (%s):** %s\n", e.Engine, n)
		}
	}
	escaped := r.Escaped()
	if len(escaped) > 0 {
		b.WriteString("\n## Instructions for the coding agent\n\n")
		b.WriteString("Each item below is a small, deliberate bug placed in code that this change touched. ")
		b.WriteString("The tests still passed with the bug in place, so they do not check that behaviour.\n\n")
		b.WriteString("1. For each item, write or strengthen a test that passes on the current code and would fail with the described change.\n")
		b.WriteString("2. Do not change production code to make an item go away, and do not delete, skip or weaken existing tests.\n")
		b.WriteString("3. If an item cannot change behaviour at all (an equivalent mutant), leave it. ")
		fmt.Fprintf(&b, "Add a line with its key and the reason to `%s`, and tell the user, who has to agree.\n", meta.AcceptedFile)
		fmt.Fprintf(&b, "4. Run `%s verify`. It re-runs the same mutations; a test either fails on the mutant or it does not.\n", meta.Name)
		b.WriteString("\n## Escaped mutants\n")
		for i, m := range escaped {
			writeMutant(&b, i+1, m)
		}
	}
	writeAccepted(&b, r.Accepted())
	writeWarnings(&b, r)
	writeEngineProblems(&b, r)
	return b.String()
}

func writeMutant(b *strings.Builder, n int, m mutant.Mutant) {
	fmt.Fprintf(b, "\n### %d. `%s:%d` (%s)\n\n", n, m.File, m.Line, statusText(m.Status))
	if m.Original != "" {
		fmt.Fprintf(b, "- **Code:** `%s`\n", code(m.Original))
	}
	fmt.Fprintf(b, "- **Change:** %s\n", m.Description)
	if m.Mutated != "" && m.Mutated != m.Original {
		fmt.Fprintf(b, "- **Becomes:** `%s`\n", code(m.Mutated))
	}
	if m.Function != "" {
		fmt.Fprintf(b, "- **In:** `%s`\n", m.Function)
	}
	fmt.Fprintf(b, "- **Why the tests missed it:** %s\n", Why(m))
	fmt.Fprintf(b, "- **Test to add:** %s\n", Hint(m))
	fmt.Fprintf(b, "- **Key:** `%s`\n", m.Key)
}

func writeAccepted(b *strings.Builder, ms []mutant.Mutant) {
	if len(ms) == 0 {
		return
	}
	fmt.Fprintf(b, "\n## Accepted without a test\n\nThe tests miss these too. `%s` says no test can catch them, ", meta.AcceptedFile)
	b.WriteString("so they do not count. A person should agree with each reason.\n\n")
	for _, m := range ms {
		fmt.Fprintf(b, "- `%s:%d` %s: %s (key `%s`)\n", m.File, m.Line, m.Description, m.Accepted, m.Key)
	}
}

func writeWarnings(b *strings.Builder, r *mutant.Report) {
	if len(r.Warnings) == 0 {
		return
	}
	b.WriteString("\n## Warnings\n\nThe result above says nothing about these parts of the change.\n\n")
	for _, w := range r.Warnings {
		fmt.Fprintf(b, "- %s\n", w)
	}
}

func writeEngineProblems(b *strings.Builder, r *mutant.Report) {
	if !r.Failed() {
		return
	}
	b.WriteString("\n## Engine problems\n\nThese engines could not check the files listed here. ")
	b.WriteString("This is not a score of 0%; it means the result for them is unknown.\n")
	for _, e := range r.Engines {
		if e.Status != mutant.EngineFailed {
			continue
		}
		fmt.Fprintf(b, "\n### %s (%s)\n\n- **Problem:** %s\n", e.Engine, e.Language, e.Reason)
		if e.Hint != "" {
			fmt.Fprintf(b, "- **Fix:** %s\n", e.Hint)
		}
		if len(e.Files) > 0 {
			fmt.Fprintf(b, "- **Files not checked:** %s\n", strings.Join(e.Files, ", "))
		}
		if e.Log != "" {
			fmt.Fprintf(b, "\n```text\n%s\n```\n", e.Log)
		}
	}
}

// VerifyMarkdown renders a re-check against the baseline.
func VerifyMarkdown(v *mutant.Verification) string {
	var b strings.Builder
	if v.Passed() {
		total := len(v.NowKilled) + len(v.Accepted) // the other groups are empty
		fmt.Fprintf(&b, "# Re-check passed: %d of %d escaped mutants are now caught", len(v.NowKilled), total)
		if n := len(v.Accepted); n > 0 {
			fmt.Fprintf(&b, ", %d accepted without a test", n)
		}
		b.WriteString("\n\n")
	} else {
		fmt.Fprintf(&b, "# Re-check failed: %s\n\n", verifyProblem(v))
	}
	fmt.Fprintf(&b, "- **Now caught:** %d\n- **Still escaping:** %d\n- **Newly escaping:** %d\n- **No longer present (code changed):** %d\n",
		len(v.NowKilled), len(v.StillEscaped), len(v.NewEscaped), len(v.Gone))
	if n := len(v.Accepted); n > 0 {
		fmt.Fprintf(&b, "- **Accepted without a test:** %d\n", n)
	}
	if n := len(v.NotChecked); n > 0 {
		fmt.Fprintf(&b, "- **Not re-checked:** %d\n", n)
	}
	fmt.Fprintf(&b, "- **Score on changed lines now:** %s\n", ScoreText(v.Current))
	if len(v.StillEscaped) > 0 {
		b.WriteString("\n## Still escaping\n")
		for i, m := range v.StillEscaped {
			writeMutant(&b, i+1, m)
		}
	}
	if len(v.NewEscaped) > 0 {
		b.WriteString("\n## Newly escaping\n")
		for i, m := range v.NewEscaped {
			writeMutant(&b, i+1, m)
		}
	}
	if len(v.NowKilled) > 0 {
		b.WriteString("\n## Now caught\n\n")
		for _, m := range v.NowKilled {
			by := ""
			if len(m.KilledBy) > 0 {
				by = " by " + list(m.KilledBy, 2)
			}
			fmt.Fprintf(&b, "- `%s:%d` %s%s\n", m.File, m.Line, m.Description, by)
		}
	}
	if len(v.Gone) > 0 {
		b.WriteString("\n## No longer present\n\nThe code these mutants were in has changed, so nothing shows that the tests would catch them. ")
		fmt.Fprintf(&b, "If the code was meant to change, run `%s run` again to check the new code. If not, restore it and add the tests.\n\n", meta.Name)
		writeList(&b, v.Gone)
	}
	if len(v.NotChecked) > 0 {
		b.WriteString("\n## Not re-checked\n\nThe engine that found these gave no result this time (see Engine problems).\n\n")
		writeList(&b, v.NotChecked)
	}
	writeAccepted(&b, v.Accepted)
	writeWarnings(&b, v.Current)
	writeEngineProblems(&b, v.Current)
	return b.String()
}

func writeList(b *strings.Builder, ms []mutant.Mutant) {
	for _, m := range ms {
		fmt.Fprintf(b, "- `%s:%d` %s\n", m.File, m.Line, m.Description)
	}
}

func verifyProblem(v *mutant.Verification) string {
	var parts []string
	if n := len(v.StillEscaped); n > 0 {
		parts = append(parts, plural(n, "mutant still escapes", "mutants still escape"))
	}
	if n := len(v.NewEscaped); n > 0 {
		parts = append(parts, plural(n, "new mutant escapes", "new mutants escape"))
	}
	if n := len(v.Gone); n > 0 {
		parts = append(parts, plural(n, "mutant disappeared without being caught", "mutants disappeared without being caught"))
	}
	if v.Current.Failed() {
		parts = append(parts, "an engine gave no full result, so the re-check is incomplete")
	}
	return strings.Join(parts, "; ")
}

func engineList(r *mutant.Report) string {
	var parts []string
	for _, e := range r.Engines {
		s := e.Engine + " (" + e.Language + ")"
		if e.Status == mutant.EngineFailed {
			s += ": failed"
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, ", ")
}

func statusText(s mutant.Status) string {
	switch s {
	case mutant.NoCoverage:
		return "not covered by any test"
	case mutant.Survived:
		return "survived"
	}
	return string(s)
}

// code makes a line safe inside a Markdown code span.
func code(s string) string { return strings.ReplaceAll(s, "`", "'") }

func short(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}
