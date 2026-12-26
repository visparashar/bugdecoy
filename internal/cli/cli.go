// Package cli implements the command-line interface.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/visparashar/catchcheck/internal/diffscope"
	"github.com/visparashar/catchcheck/internal/engine"
	"github.com/visparashar/catchcheck/internal/engines"
	"github.com/visparashar/catchcheck/internal/loop"
	"github.com/visparashar/catchcheck/internal/mcp"
	"github.com/visparashar/catchcheck/internal/meta"
	"github.com/visparashar/catchcheck/internal/mutant"
	"github.com/visparashar/catchcheck/internal/report"
)

// Exit codes. They are part of the public interface: CI gates rely on them.
const (
	ExitOK           = 0
	ExitError        = 1 // bad usage or the tool itself failed
	ExitEscaped      = 2 // mutants escaped (run --fail-on-escaped) or verify failed
	ExitEngineFailed = 3 // an engine could not run, so the result is incomplete
)

// App holds the dependencies of the commands, so tests can replace them.
type App struct {
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
	Exec   engine.Executor
	Git    diffscope.Git
	Getenv func(string) string
}

// Main runs the command line with real dependencies and returns the exit code.
func Main(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	app := &App{Stdin: stdin, Stdout: stdout, Stderr: stderr, Exec: engine.OSExecutor{}, Git: diffscope.ExecGit{}, Getenv: os.Getenv}
	return app.Run(ctx, args)
}

// Run dispatches to a subcommand.
func (a *App) Run(ctx context.Context, args []string) int {
	if len(args) == 0 {
		a.usage(a.Stderr)
		return ExitError
	}
	cmd, rest := args[0], args[1:]
	var err error
	code := ExitOK
	switch cmd {
	case "run", "check":
		code, err = a.run(ctx, rest)
	case "verify", "recheck":
		code, err = a.verify(ctx, rest)
	case "import":
		code, err = a.importReport(ctx, rest)
	case "changed":
		err = a.changed(ctx, rest)
	case "engines", "doctor":
		a.engines()
	case "mcp":
		err = a.mcp(ctx, rest)
	case "version", "--version", "-v":
		fmt.Fprintf(a.Stdout, "%s %s\n", meta.Name, meta.Version)
	case "help", "--help", "-h":
		a.usage(a.Stdout)
	default:
		fmt.Fprintf(a.Stderr, "%s: unknown command %q\n\n", meta.Name, cmd)
		a.usage(a.Stderr)
		return ExitError
	}
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return ExitOK
		}
		fmt.Fprintf(a.Stderr, "%s: %v\n", meta.Name, err)
		return ExitError
	}
	return code
}

func (a *App) usage(w io.Writer) {
	fmt.Fprintf(w, `%[1]s runs mutation testing on the lines a change touched and reports the
mutants your tests missed, in a form a coding agent can act on.

Usage:
  %[1]s run      [flags]   check the change against a base branch and save a baseline
  %[1]s verify   [flags]   re-run the same check and confirm escaped mutants are now caught
  %[1]s import   [flags]   build the report from an existing tool report
  %[1]s changed  [flags]   show the changed lines and which engine owns each file
  %[1]s engines            list the supported engines and whether their tools are installed
  %[1]s mcp                serve run and verify as tools over the Model Context Protocol (stdio)
  %[1]s version

Run "%[1]s <command> -h" for the flags of a command.

Exit codes: 0 ok, 1 error, 2 mutants escaped (run --fail-on-escaped) or
verify did not pass, 3 an engine could not check everything (the result is
incomplete, not 0%%).
`, meta.Name)
}

type common struct {
	root    string
	base    string
	engines string
	format  string
	quiet   bool
	args    engineArgs
}

// engineArgs collects repeated --engine-arg ENGINE=ARG flags.
type engineArgs map[string][]string

func (e *engineArgs) String() string { return "" }

func (e *engineArgs) Set(v string) error {
	name, arg, ok := strings.Cut(v, "=")
	if !ok || name == "" || arg == "" {
		return fmt.Errorf("want ENGINE=ARGUMENT, got %q", v)
	}
	es, err := engines.Select([]string{name})
	if err != nil {
		return err
	}
	if *e == nil {
		*e = engineArgs{}
	}
	for _, en := range es {
		(*e)[en.Name()] = append((*e)[en.Name()], arg)
	}
	return nil
}

func (a *App) flags(name string, c *common) *flag.FlagSet {
	fs := flag.NewFlagSet(meta.Name+" "+name, flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	fs.StringVar(&c.root, "C", ".", "project root (where pom.xml, go.mod, package.json, pyproject.toml or Cargo.toml lives)")
	fs.StringVar(&c.base, "base", "", "git ref to compare with (default: $GITHUB_BASE_REF, else origin/main, origin/master, main or master)")
	fs.StringVar(&c.engines, "engines", "", "comma-separated engines or languages to use (default: all): "+strings.Join(engines.Names(), ", "))
	fs.StringVar(&c.format, "format", "text", "what to print: text (summary), markdown (agent report) or json")
	fs.BoolVar(&c.quiet, "quiet", false, "do not stream the engines' own output to stderr")
	fs.Var(&c.args, "engine-arg", "extra argument for one engine's tool, as ENGINE=ARGUMENT; repeat for more (verify reuses the run's)")
	return fs
}

func (a *App) options(c common) (loop.Options, error) {
	var list []string
	if c.engines != "" {
		list = strings.Split(c.engines, ",")
	}
	es, err := engines.Select(list)
	if err != nil {
		return loop.Options{}, err
	}
	opts := loop.Options{Root: c.root, Base: c.base, Engines: es, Exec: a.Exec, Git: a.Git, EngineArgs: c.args, Notes: a.Stderr}
	if !c.quiet {
		opts.Log = a.Stderr
	}
	switch c.format {
	case "text", "markdown", "json":
	default:
		return opts, fmt.Errorf("unknown --format %q (use text, markdown or json)", c.format)
	}
	return opts, nil
}

func (a *App) run(ctx context.Context, args []string) (int, error) {
	var c common
	fs := a.flags("run", &c)
	failOnEscaped := fs.Bool("fail-on-escaped", false, "exit with code 2 when any mutant escaped (for CI gates)")
	if err := fs.Parse(args); err != nil {
		return ExitError, err
	}
	opts, err := a.options(c)
	if err != nil {
		return ExitError, err
	}
	if opts.Base, err = ResolveBase(ctx, a.Git, c.root, c.base, a.Getenv); err != nil {
		return ExitError, err
	}
	r, err := loop.Run(ctx, opts)
	if err != nil {
		return ExitError, err
	}
	a.print(c.format, r, report.Markdown(r), func() {
		a.summary(r)
		fmt.Fprintf(a.Stdout, "\nAgent-ready report: %s\n", filepath.Join(relState(c.root), loop.ReportMD))
		if len(r.Escaped()) > 0 {
			fmt.Fprintf(a.Stdout, "After adding tests, run: %s verify\n", meta.Name)
		}
	})
	switch {
	case r.Failed():
		return ExitEngineFailed, nil
	case *failOnEscaped && len(r.Escaped()) > 0:
		return ExitEscaped, nil
	}
	return ExitOK, nil
}

func (a *App) verify(ctx context.Context, args []string) (int, error) {
	var c common
	fs := a.flags("verify", &c)
	fs.Lookup("base").Usage = "git ref to compare with (default: the merge base of the baseline run)"
	if err := fs.Parse(args); err != nil {
		return ExitError, err
	}
	opts, err := a.options(c)
	if err != nil {
		return ExitError, err
	}
	v, err := loop.Verify(ctx, opts)
	if err != nil {
		return ExitError, err
	}
	a.print(c.format, v, report.VerifyMarkdown(v), func() {
		md := report.VerifyMarkdown(v)
		fmt.Fprintln(a.Stdout, strings.TrimPrefix(strings.SplitN(md, "\n", 2)[0], "# "))
		fmt.Fprintf(a.Stdout, "Now caught: %d, still escaping: %d, newly escaping: %d, no longer present: %d",
			len(v.NowKilled), len(v.StillEscaped), len(v.NewEscaped), len(v.Gone))
		if n := len(v.Accepted); n > 0 {
			fmt.Fprintf(a.Stdout, ", accepted: %d", n)
		}
		if n := len(v.NotChecked); n > 0 {
			fmt.Fprintf(a.Stdout, ", not re-checked: %d", n)
		}
		fmt.Fprintln(a.Stdout)
		a.engineProblems(v.Current)
		a.list(v.StillEscaped, "")
		a.list(v.NewEscaped, "")
		a.list(v.Gone, " (no longer present)")
		a.list(v.NotChecked, " (not re-checked)")
		if len(v.Gone) > 0 {
			fmt.Fprintf(a.Stdout, "If the code was meant to change, check the new code with: %s run\n", meta.Name)
		}
		a.warnings(v.Current)
		fmt.Fprintf(a.Stdout, "\nDetails: %s\n", filepath.Join(relState(c.root), loop.VerifyMD))
	})
	switch {
	case v.Current.Failed():
		return ExitEngineFailed, nil
	case !v.Passed():
		return ExitEscaped, nil
	}
	return ExitOK, nil
}

func (a *App) importReport(ctx context.Context, args []string) (int, error) {
	var c common
	fs := a.flags("import", &c)
	path := fs.String("report", "", "the tool's report: PIT mutations.xml, Stryker mutation.json, Gremlins --output JSON, cargo-mutants mutants.out, or mutmut's mutants/ directory")
	all := fs.Bool("all-lines", false, "keep every mutant instead of only those on changed lines")
	if err := fs.Parse(args); err != nil {
		return ExitError, err
	}
	if *path == "" || c.engines == "" {
		return ExitError, errors.New("import needs --engines <one engine> and --report <path>")
	}
	es, err := engines.Select([]string{c.engines})
	if err != nil {
		return ExitError, err
	}
	imp, ok := es[0].(engine.Importer)
	if !ok {
		return ExitError, fmt.Errorf("engine %s cannot import reports", es[0].Name())
	}
	root, err := filepath.Abs(c.root)
	if err != nil {
		return ExitError, err
	}
	ms, err := imp.Import(root, *path)
	if err != nil {
		return ExitError, err
	}
	r := &mutant.Report{SchemaVersion: mutant.SchemaVersion, Tool: meta.Name, ToolVersion: meta.Version,
		Engines: []mutant.EngineRun{{Engine: es[0].Name(), Language: es[0].Language(), Status: mutant.EngineOK}}}
	if !*all {
		base, err := ResolveBase(ctx, a.Git, c.root, c.base, a.Getenv)
		if err != nil {
			return ExitError, err
		}
		scope, err := diffscope.Compute(ctx, a.Git, root, base)
		if err != nil {
			return ExitError, err
		}
		r.Base, r.MergeBase, r.ChangedFiles, r.ChangedLines = scope.Base, scope.MergeBase, len(scope.Files), scope.LineCount()
		kept := ms[:0]
		for _, m := range ms {
			if scope.Contains(m.File, m.Line) {
				kept = append(kept, m)
			}
		}
		ms = kept
	}
	src := &engine.SourceLines{Root: root}
	for i := range ms {
		if ms[i].Original == "" {
			ms[i].Original = src.Line(ms[i].File, ms[i].Line)
		}
		ms[i].Hint = report.Hint(ms[i])
	}
	mutant.AssignKeys(ms)
	mutant.Sort(ms)
	if err := loop.Accept(root, ms); err != nil {
		return ExitError, err
	}
	r.Mutants, r.Summary = ms, mutant.Summarize(ms)
	r.Engines[0].Mutants = len(ms)
	a.print(c.format, r, report.Markdown(r), func() { a.summary(r) })
	return ExitOK, nil
}

func (a *App) changed(ctx context.Context, args []string) error {
	var c common
	fs := a.flags("changed", &c)
	if err := fs.Parse(args); err != nil {
		return err
	}
	base, err := ResolveBase(ctx, a.Git, c.root, c.base, a.Getenv)
	if err != nil {
		return err
	}
	scope, err := diffscope.Compute(ctx, a.Git, c.root, base)
	if err != nil {
		return err
	}
	fmt.Fprintf(a.Stdout, "Compared with %s (merge base %s): %d files, %d lines\n", scope.Base, scope.MergeBase, len(scope.Files), scope.LineCount())
	all := engines.All()
	for _, p := range scope.Paths(nil) {
		owner := "-"
		for _, e := range all {
			if e.Owns(p) {
				owner = e.Name()
				break
			}
		}
		var ranges []string
		for _, r := range scope.Files[p].Ranges() {
			if r.Start == r.End {
				ranges = append(ranges, fmt.Sprint(r.Start))
			} else {
				ranges = append(ranges, fmt.Sprintf("%d-%d", r.Start, r.End))
			}
		}
		fmt.Fprintf(a.Stdout, "  %-14s %s: %s\n", owner, p, strings.Join(ranges, ","))
	}
	return nil
}

func (a *App) engines() {
	need := map[string][]string{
		"pit":           {"mvn", "gradle"},
		"gremlins":      {"gremlins"},
		"mutmut":        {"mutmut"},
		"stryker":       {"npx"},
		"cargo-mutants": {"cargo-mutants"},
	}
	for _, e := range engines.All() {
		found := "not found"
		for _, bin := range need[e.Name()] {
			if p, err := a.Exec.LookPath(bin); err == nil {
				found = p
				break
			}
		}
		fmt.Fprintf(a.Stdout, "%-14s %-22s %-14s %s\n", e.Name(), e.Language(), e.Tool(), found)
	}
}

func (a *App) mcp(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet(meta.Name+" mcp", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	root := fs.String("C", ".", "project root the tools operate on")
	if err := fs.Parse(args); err != nil {
		return err
	}
	srv := &mcp.Server{
		Root: *root, Exec: a.Exec, Git: a.Git, Log: a.Stderr,
		ResolveBase: func(ctx context.Context, root, base string) (string, error) {
			return ResolveBase(ctx, a.Git, root, base, a.Getenv)
		},
	}
	return srv.Serve(ctx, a.Stdin, a.Stdout)
}

func (a *App) print(format string, v any, markdown string, text func()) {
	switch format {
	case "json":
		enc := json.NewEncoder(a.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(v)
	case "markdown":
		fmt.Fprint(a.Stdout, markdown)
	default:
		text()
	}
}

func (a *App) summary(r *mutant.Report) {
	fmt.Fprintln(a.Stdout, report.Headline(r))
	fmt.Fprintf(a.Stdout, "Score on changed lines: %s\n", report.ScoreText(r))
	a.engineProblems(r)
	a.list(r.Escaped(), "")
	a.warnings(r)
}

func (a *App) warnings(r *mutant.Report) {
	for _, w := range r.Warnings {
		fmt.Fprintf(a.Stdout, "Warning: %s\n", w)
	}
}

func (a *App) list(ms []mutant.Mutant, note string) {
	for _, m := range ms {
		fmt.Fprintf(a.Stdout, "  %s:%d  %s%s\n", m.File, m.Line, m.Description, note)
	}
}

func (a *App) engineProblems(r *mutant.Report) {
	for _, e := range r.Engines {
		if e.Status == mutant.EngineFailed {
			fmt.Fprintf(a.Stdout, "Engine %s failed: %s\n", e.Engine, e.Reason)
			if e.Hint != "" {
				fmt.Fprintf(a.Stdout, "  Fix: %s\n", e.Hint)
			}
		}
	}
}

func relState(root string) string { return filepath.Join(root, meta.StateDir) }

// ResolveBase picks the ref to compare with: the flag, then the pull
// request's base branch on GitHub Actions, then the usual default branches.
func ResolveBase(ctx context.Context, git diffscope.Git, root, flagValue string, getenv func(string) string) (string, error) {
	if flagValue != "" {
		return flagValue, nil
	}
	var candidates []string
	if ref := getenv("GITHUB_BASE_REF"); ref != "" {
		candidates = append(candidates, "origin/"+ref)
	}
	candidates = append(candidates, "origin/main", "origin/master", "main", "master")
	for _, c := range candidates {
		if _, err := git.Run(ctx, root, "rev-parse", "--verify", "--quiet", c+"^{commit}"); err == nil {
			return c, nil
		}
	}
	return "", fmt.Errorf("could not find a base branch (tried %s); pass --base <ref>, or --base HEAD to check uncommitted changes only",
		strings.Join(candidates, ", "))
}
