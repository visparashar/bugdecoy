// Package loop runs the check and the re-check: it scopes the change, runs
// each engine that owns changed files, keeps the mutants on changed lines,
// and writes the reports and the baseline that verify compares against.
package loop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/visparashar/catchcheck/internal/diffscope"
	"github.com/visparashar/catchcheck/internal/engine"
	"github.com/visparashar/catchcheck/internal/meta"
	"github.com/visparashar/catchcheck/internal/mutant"
	"github.com/visparashar/catchcheck/internal/report"
)

// File names inside the state directory.
const (
	ReportJSON   = "report.json"
	ReportMD     = "report.md"
	BaselineJSON = "baseline.json"
	VerifyJSON   = "verify.json"
	VerifyMD     = "verify.md"
)

// Options configures a run.
type Options struct {
	Root     string          // project root
	Base     string          // git ref to compare with
	Engines  []engine.Engine // adapters to consider
	StateDir string          // where reports go; default Root/.catchcheck
	Exec     engine.Executor
	Git      diffscope.Git
	Log      io.Writer // engine output; nil to discard
	Notes    io.Writer // what engines did to the project; nil to discard
	Now      func() time.Time
	// EngineArgs are extra arguments per engine name. Verify uses the
	// baseline's when this is nil.
	EngineArgs map[string][]string
}

func (o *Options) defaults() error {
	if o.Root == "" {
		o.Root = "."
	}
	abs, err := filepath.Abs(o.Root)
	if err != nil {
		return err
	}
	o.Root = abs
	if o.StateDir == "" {
		o.StateDir = filepath.Join(o.Root, meta.StateDir)
	}
	if o.Exec == nil {
		o.Exec = engine.OSExecutor{}
	}
	if o.Git == nil {
		o.Git = diffscope.ExecGit{}
	}
	if o.Log == nil {
		o.Log = io.Discard
	}
	if o.Notes == nil {
		o.Notes = io.Discard
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if len(o.Engines) == 0 {
		return errors.New("no engines selected")
	}
	return nil
}

// Run checks the change and saves the result as the new baseline.
func Run(ctx context.Context, opts Options) (*mutant.Report, error) {
	r, err := check(ctx, &opts)
	if err != nil {
		return nil, err
	}
	if err := writeJSON(filepath.Join(opts.StateDir, ReportJSON), r); err != nil {
		return nil, err
	}
	if err := writeJSON(filepath.Join(opts.StateDir, BaselineJSON), r); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(opts.StateDir, ReportMD), []byte(report.Markdown(r)), 0o644); err != nil {
		return nil, err
	}
	return r, nil
}

// ErrNoBaseline is returned by Verify when run has not been used first.
var ErrNoBaseline = errors.New("no baseline found: run the check first")

// Verify re-runs the check with the baseline's base and compares outcomes.
// The baseline is kept, so verify can be repeated until it passes.
func Verify(ctx context.Context, opts Options) (*mutant.Verification, error) {
	if err := opts.defaults(); err != nil {
		return nil, err
	}
	baseline, err := LoadReport(filepath.Join(opts.StateDir, BaselineJSON))
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNoBaseline
	}
	if err != nil {
		return nil, err
	}
	if opts.Base == "" {
		opts.Base = baseline.MergeBase
	}
	if opts.EngineArgs == nil {
		opts.EngineArgs = baseline.EngineArgs
	}
	if err := Accept(opts.Root, baseline.Mutants); err != nil {
		return nil, err
	}
	current, err := check(ctx, &opts)
	if err != nil {
		return nil, err
	}
	current.Engines = append(current.Engines, leftOut(baseline, opts.Engines)...)
	v := mutant.Compare(baseline, current)
	if err := writeJSON(filepath.Join(opts.StateDir, VerifyJSON), v); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(opts.StateDir, VerifyMD), []byte(report.VerifyMarkdown(v)), 0o644); err != nil {
		return nil, err
	}
	return v, nil
}

// leftOut returns a failed run for each engine the baseline has open business
// with (escaped mutants, or no result yet) that is not among engines.
// Re-checking with fewer engines must not pass for the ones it did not ask.
func leftOut(baseline *mutant.Report, engines []engine.Engine) []mutant.EngineRun {
	asked := map[string]bool{}
	for _, e := range engines {
		asked[e.Name()] = true
	}
	open := map[string]bool{}
	for _, m := range baseline.Escaped() {
		open[m.Engine] = true
	}
	var out []mutant.EngineRun
	for _, run := range baseline.Engines {
		if asked[run.Engine] || !open[run.Engine] && run.Status != mutant.EngineFailed {
			continue
		}
		out = append(out, mutant.EngineRun{Engine: run.Engine, Language: run.Language, Files: run.Files, Status: mutant.EngineFailed,
			Reason: "it was left out of this re-check, but the run it re-checks needs it",
			Hint:   "run `" + meta.Name + " verify` without limiting the engines"})
	}
	return out
}

// LoadReport reads a report.json or baseline.json.
func LoadReport(path string) (*mutant.Report, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var r mutant.Report
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	return &r, nil
}

func check(ctx context.Context, opts *Options) (*mutant.Report, error) {
	if err := opts.defaults(); err != nil {
		return nil, err
	}
	started := opts.Now()
	if err := prepareStateDir(opts.StateDir); err != nil {
		return nil, err
	}
	scope, err := diffscope.Compute(ctx, opts.Git, opts.Root, opts.Base)
	if err != nil {
		return nil, err
	}
	stateRel := relSlash(opts.Root, opts.StateDir)
	for p := range scope.Files {
		if p == stateRel || strings.HasPrefix(p, stateRel+"/") {
			delete(scope.Files, p)
		}
	}
	r := &mutant.Report{
		SchemaVersion: mutant.SchemaVersion,
		Tool:          meta.Name,
		ToolVersion:   meta.Version,
		CreatedAt:     started.UTC(),
		Base:          scope.Base,
		MergeBase:     scope.MergeBase,
		ChangedFiles:  len(scope.Files),
		ChangedLines:  scope.LineCount(),
		EngineArgs:    opts.EngineArgs,
	}
	r.Warnings = dropGenerated(scope)
	r.Warnings = append(r.Warnings, removals(scope, opts.Engines)...)
	src := &engine.SourceLines{Root: opts.Root}
	for _, e := range opts.Engines {
		files := scope.Paths(e.Owns)
		if len(files) == 0 {
			continue
		}
		run, ms, err := runEngine(ctx, opts, scope, e, files)
		if err != nil {
			return nil, err // cancelled or could not start at all
		}
		ms = inScope(ms, scope, src)
		run.Mutants = len(ms)
		r.Engines = append(r.Engines, run)
		r.Mutants = append(r.Mutants, ms...)
	}
	mutant.AssignKeys(r.Mutants)
	mutant.Sort(r.Mutants)
	if err := Accept(opts.Root, r.Mutants); err != nil {
		return nil, err
	}
	r.Warnings = append(r.Warnings, skipped(r.Mutants)...)
	r.Summary = mutant.Summarize(r.Mutants)
	r.Duration = opts.Now().Sub(started)
	return r, nil
}

func runEngine(ctx context.Context, opts *Options, scope *diffscope.Scope, e engine.Engine, files []string) (mutant.EngineRun, []mutant.Mutant, error) {
	run := mutant.EngineRun{Engine: e.Name(), Language: e.Language(), Files: files, Status: mutant.EngineOK}
	work := filepath.Join(opts.StateDir, "work", e.Name())
	if err := os.RemoveAll(work); err != nil {
		return run, nil, err
	}
	if err := os.MkdirAll(work, 0o755); err != nil {
		return run, nil, err
	}
	fmt.Fprintf(opts.Log, "==> %s (%s): %s\n", e.Name(), e.Tool(), plural(len(files), "changed file"))
	start := opts.Now()
	ms, err := e.Run(ctx, engine.Request{
		Root: opts.Root, Scope: scope, Files: files, WorkDir: work,
		Exec: opts.Exec, Git: opts.Git, Log: opts.Log, Args: opts.EngineArgs[e.Name()],
		Note: func(s string) {
			run.Notes = append(run.Notes, s)
			fmt.Fprintf(opts.Notes, "Note (%s): %s\n", e.Name(), s)
		},
	})
	run.Duration = opts.Now().Sub(start)
	if ctx.Err() != nil {
		return run, nil, ctx.Err()
	}
	var failure *engine.Failure
	switch {
	case errors.As(err, &failure):
		run.Status, run.Reason, run.Hint, run.Log = mutant.EngineFailed, failure.Reason, failure.Hint, failure.Log
		if len(failure.Files) > 0 {
			run.Files = failure.Files
		}
		return run, ms, nil // ms holds what could be checked, if anything
	case err != nil:
		// An unexpected adapter error is recorded like a Failure: it makes
		// this engine's result unknown but must not hide the others'.
		run.Status, run.Reason = mutant.EngineFailed, err.Error()
		return run, nil, nil //nolint:nilerr // the error is recorded in run
	}
	return run, ms, nil
}

// inScope keeps the mutants on changed lines and fills in what the core
// knows better than the adapters: the source line, the kind and the hint.
func inScope(ms []mutant.Mutant, scope *diffscope.Scope, src *engine.SourceLines) []mutant.Mutant {
	out := ms[:0]
	for _, m := range ms {
		if !scope.Contains(m.File, m.Line) {
			continue
		}
		if m.Original == "" {
			m.Original = src.Line(m.File, m.Line)
		}
		if m.Kind == "" {
			m.Kind = mutant.Classify(m.Mutator, m.Description)
		}
		m.Hint = report.Hint(m)
		out = append(out, m)
	}
	return out
}

// prepareStateDir creates the state directory with a .gitignore, so that
// reports never show up as changes in the next diff or in commits.
func prepareStateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	ignore := filepath.Join(dir, ".gitignore")
	if _, err := os.Stat(ignore); errors.Is(err, os.ErrNotExist) {
		return os.WriteFile(ignore, []byte("# Generated by "+meta.Name+". Reports are not source.\n*\n"), 0o644)
	}
	return nil
}

func writeJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

func relSlash(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return path
	}
	return filepath.ToSlash(rel)
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}
