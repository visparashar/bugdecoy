package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/visparashar/catchcheck/internal/cli"
	"github.com/visparashar/catchcheck/internal/diffscope"
	"github.com/visparashar/catchcheck/internal/engine"
	"github.com/visparashar/catchcheck/internal/engine/enginetest"
	"github.com/visparashar/catchcheck/internal/mutant"
)

const pricing = `package pricing

// Total returns the order total after the bulk discount.
func Total(quantity int, unitPrice float64) float64 {
	total := float64(quantity) * unitPrice
	if quantity >= 10 {
		total = total * 0.9
	}
	return total
}
`

type harness struct {
	t      *testing.T
	root   string
	exec   *enginetest.Exec
	env    map[string]string
	stdout bytes.Buffer
	stderr bytes.Buffer
}

func newHarness(t *testing.T) *harness {
	root := enginetest.Repo(t, map[string]string{"go.mod": "module example.com/pricing\n"}, map[string]string{"pricing.go": pricing})
	h := &harness{t: t, root: root, exec: &enginetest.Exec{}, env: map[string]string{}}
	return h
}

// withGremlins makes the fake gremlins report the recorded result, with
// every mutant given status.
func (h *harness) withGremlins(status string) {
	report := string(enginetest.ReadFile(h.t, "../engines/gremlins/testdata/report.json"))
	report = strings.ReplaceAll(report, `"LIVED"`, `"`+status+`"`)
	h.exec.Paths = map[string]string{"gremlins": "/bin/gremlins"}
	h.exec.Handler = func(c engine.Command) (engine.Outcome, error) {
		enginetest.WriteFile(h.t, enginetest.Arg(c.Args, "--output"), []byte(report))
		return engine.Outcome{}, nil
	}
}

func (h *harness) run(args ...string) int {
	h.stdout.Reset()
	h.stderr.Reset()
	app := &cli.App{Stdin: strings.NewReader(""), Stdout: &h.stdout, Stderr: &h.stderr, Exec: h.exec, Git: diffscope.ExecGit{},
		Getenv: func(k string) string { return h.env[k] }}
	return app.Run(context.Background(), append(args[:1:1], append([]string{"-C", h.root}, args[1:]...)...))
}

func (h *harness) bare(args ...string) int {
	h.stdout.Reset()
	h.stderr.Reset()
	app := &cli.App{Stdin: strings.NewReader(""), Stdout: &h.stdout, Stderr: &h.stderr, Exec: h.exec, Git: diffscope.ExecGit{}, Getenv: func(string) string { return "" }}
	return app.Run(context.Background(), args)
}

func TestUsageVersionAndUnknownCommand(t *testing.T) {
	h := newHarness(t)
	if code := h.bare(); code != cli.ExitError || !strings.Contains(h.stderr.String(), "Usage:") {
		t.Errorf("no args: %d %q", code, h.stderr.String())
	}
	if code := h.bare("help"); code != cli.ExitOK || !strings.Contains(h.stdout.String(), "Exit codes") {
		t.Errorf("help: %d", code)
	}
	if code := h.bare("version"); code != cli.ExitOK || !strings.HasPrefix(h.stdout.String(), "catchcheck ") {
		t.Errorf("version: %d %q", code, h.stdout.String())
	}
	if code := h.bare("frobnicate"); code != cli.ExitError || !strings.Contains(h.stderr.String(), "unknown command") {
		t.Errorf("unknown: %d", code)
	}
	if code := h.bare("run", "-h"); code != cli.ExitOK || !strings.Contains(h.stderr.String(), "-fail-on-escaped") {
		t.Errorf("run -h: %d %q", code, h.stderr.String())
	}
	if code := h.bare("run", "--no-such-flag"); code != cli.ExitError {
		t.Errorf("bad flag: %d", code)
	}
}

func TestRunReportsEscapedMutants(t *testing.T) {
	h := newHarness(t)
	h.withGremlins("LIVED")
	if code := h.run("run", "--base", "main", "--quiet"); code != cli.ExitOK {
		t.Fatalf("exit %d: %s %s", code, h.stdout.String(), h.stderr.String())
	}
	out := h.stdout.String()
	for _, want := range []string{"4 of 4 mutants on the changed lines escaped the tests", "Score on changed lines: 0% (0 of 4 detected)",
		"pricing.go:6  conditionals boundary: `>=` became `>`", "report.md", "catchcheck verify"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if code := h.run("run", "--base", "main", "--quiet", "--fail-on-escaped"); code != cli.ExitEscaped {
		t.Errorf("--fail-on-escaped: exit %d", code)
	}
	if code := h.run("run", "--base", "main", "--format", "json"); code != cli.ExitOK {
		t.Fatalf("json: exit %d", code)
	}
	var r mutant.Report
	if err := json.Unmarshal(h.stdout.Bytes(), &r); err != nil || len(r.Mutants) != 4 {
		t.Errorf("json output: %v, %d mutants", err, len(r.Mutants))
	}
	if !strings.Contains(h.stderr.String(), "==> gremlins") {
		t.Errorf("engine output not streamed without --quiet: %q", h.stderr.String())
	}
	if code := h.run("run", "--base", "main", "--quiet", "--format", "markdown"); code != cli.ExitOK || !strings.HasPrefix(h.stdout.String(), "# Mutation check") {
		t.Errorf("markdown: exit %d", code)
	}
}

func TestRunWithMissingToolIsNotAZeroScore(t *testing.T) {
	h := newHarness(t)
	code := h.run("run", "--base", "main", "--quiet")
	if code != cli.ExitEngineFailed {
		t.Fatalf("exit %d, want %d", code, cli.ExitEngineFailed)
	}
	out := h.stdout.String()
	if !strings.Contains(out, "No result") || !strings.Contains(out, "n/a") || strings.Contains(out, " 0%") {
		t.Errorf("output:\n%s", out)
	}
	if !strings.Contains(out, "go install github.com/go-gremlins/gremlins") {
		t.Errorf("no install hint:\n%s", out)
	}
}

func TestVerify(t *testing.T) {
	h := newHarness(t)
	if code := h.run("verify", "--quiet"); code != cli.ExitError || !strings.Contains(h.stderr.String(), "no baseline") {
		t.Fatalf("verify before run: %d %q", code, h.stderr.String())
	}
	h.withGremlins("LIVED")
	h.run("run", "--base", "main", "--quiet")
	if code := h.run("verify", "--quiet"); code != cli.ExitEscaped || !strings.Contains(h.stdout.String(), "still escaping: 4") {
		t.Errorf("verify with weak tests: %d\n%s", code, h.stdout.String())
	}
	h.withGremlins("KILLED")
	if code := h.run("verify", "--quiet"); code != cli.ExitOK || !strings.Contains(h.stdout.String(), "Re-check passed: 4 of 4") ||
		strings.Contains(h.stdout.String(), "meant to change") {
		t.Errorf("verify with strong tests: %d\n%s", code, h.stdout.String())
	}
	if code := h.run("verify", "--quiet", "--format", "json"); code != cli.ExitOK || !strings.Contains(h.stdout.String(), `"nowKilled"`) {
		t.Errorf("verify json: %d", code)
	}
	h.exec.Paths = nil
	if code := h.run("verify", "--quiet"); code != cli.ExitEngineFailed {
		t.Errorf("verify with a broken engine: exit %d", code)
	}
}

func TestBadOptions(t *testing.T) {
	h := newHarness(t)
	if code := h.run("run", "--base", "main", "--format", "xml"); code != cli.ExitError || !strings.Contains(h.stderr.String(), "unknown --format") {
		t.Errorf("bad format: %d %q", code, h.stderr.String())
	}
	if code := h.run("run", "--base", "main", "--engines", "cobol"); code != cli.ExitError || !strings.Contains(h.stderr.String(), "unknown engine") {
		t.Errorf("bad engine: %d", code)
	}
	if code := h.run("run", "--base", "nope"); code != cli.ExitError {
		t.Errorf("bad base: %d", code)
	}
	if code := h.run("verify", "--format", "xml"); code != cli.ExitError {
		t.Errorf("verify bad format: %d", code)
	}
}

func TestImport(t *testing.T) {
	h := newHarness(t)
	report, _ := filepath.Abs("../engines/gremlins/testdata/report.json")
	if code := h.run("import", "--engines", "go", "--report", report, "--base", "main"); code != cli.ExitOK {
		t.Fatalf("import: %d %s", code, h.stderr.String())
	}
	if !strings.Contains(h.stdout.String(), "4 of 4 mutants") {
		t.Errorf("import output:\n%s", h.stdout.String())
	}
	if code := h.run("import", "--engines", "go", "--report", report, "--all-lines", "--format", "json"); code != cli.ExitOK {
		t.Fatalf("import --all-lines: %d", code)
	}
	for _, args := range [][]string{
		{"import", "--report", report},
		{"import", "--engines", "go"},
		{"import", "--engines", "cobol", "--report", report},
		{"import", "--engines", "go", "--report", "missing.json"},
		{"import", "--engines", "go", "--report", report, "--base", "nope"},
	} {
		if code := h.run(args...); code != cli.ExitError {
			t.Errorf("%v: exit %d", args, code)
		}
	}
}

func TestChangedAndEngines(t *testing.T) {
	h := newHarness(t)
	enginetest.WriteFile(t, filepath.Join(h.root, "notes.txt"), []byte("a\nb\n"))
	if code := h.run("changed", "--base", "main"); code != cli.ExitOK {
		t.Fatalf("changed: %d %s", code, h.stderr.String())
	}
	out := h.stdout.String()
	if !strings.Contains(out, "gremlins") || !strings.Contains(out, "pricing.go: 1-10") || !strings.Contains(out, "notes.txt: 1-2") {
		t.Errorf("changed output:\n%s", out)
	}
	if code := h.run("changed", "--base", "nope"); code != cli.ExitError {
		t.Errorf("changed with bad base: %d", code)
	}
	h.exec.Paths = map[string]string{"mvn": "/opt/mvn"}
	if code := h.bare("engines"); code != cli.ExitOK {
		t.Fatal("engines failed")
	}
	if !strings.Contains(h.stdout.String(), "/opt/mvn") || !strings.Contains(h.stdout.String(), "not found") {
		t.Errorf("engines output:\n%s", h.stdout.String())
	}
}

type git struct{ ok map[string]bool }

func (g git) Run(_ context.Context, _ string, args ...string) (string, error) {
	ref := strings.TrimSuffix(args[len(args)-1], "^{commit}")
	if g.ok[ref] {
		return "sha", nil
	}
	return "", errors.New("unknown ref")
}

func TestResolveBase(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	ctx := context.Background()
	if b, _ := cli.ResolveBase(ctx, git{}, ".", "v2", env(nil)); b != "v2" {
		t.Errorf("flag ignored: %q", b)
	}
	g := git{ok: map[string]bool{"origin/release": true, "main": true}}
	if b, _ := cli.ResolveBase(ctx, g, ".", "", env(map[string]string{"GITHUB_BASE_REF": "release"})); b != "origin/release" {
		t.Errorf("GITHUB_BASE_REF ignored: %q", b)
	}
	if b, _ := cli.ResolveBase(ctx, g, ".", "", env(nil)); b != "main" {
		t.Errorf("fallback = %q", b)
	}
	if _, err := cli.ResolveBase(ctx, git{}, ".", "", env(nil)); err == nil || !strings.Contains(err.Error(), "--base HEAD") {
		t.Errorf("no base: %v", err)
	}
}

func TestMCPCommand(t *testing.T) {
	h := newHarness(t)
	var out, errOut bytes.Buffer
	app := &cli.App{
		Stdin:  strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}` + "\n"),
		Stdout: &out, Stderr: &errOut, Exec: h.exec, Git: diffscope.ExecGit{}, Getenv: func(string) string { return "" },
	}
	if code := app.Run(context.Background(), []string{"mcp", "-C", h.root}); code != cli.ExitOK {
		t.Fatalf("mcp: %d %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "mutation_check") {
		t.Errorf("tools/list output: %s", out.String())
	}
	if code := app.Run(context.Background(), []string{"mcp", "--bad"}); code != cli.ExitError {
		t.Errorf("mcp bad flag: %d", code)
	}
}

func TestMainUsesRealDependencies(t *testing.T) {
	var out bytes.Buffer
	if code := cli.Main(context.Background(), []string{"version"}, nil, &out, &out); code != cli.ExitOK || !strings.Contains(out.String(), "catchcheck") {
		t.Errorf("Main version: %d %q", code, out.String())
	}
}

func TestRunAllCaughtHasNoNextStep(t *testing.T) {
	h := newHarness(t)
	h.withGremlins("KILLED")
	if code := h.run("run", "--base", "main", "--quiet", "--fail-on-escaped"); code != cli.ExitOK {
		t.Fatalf("exit %d", code)
	}
	if strings.Contains(h.stdout.String(), "After adding tests") {
		t.Errorf("suggested verify with nothing to fix:\n%s", h.stdout.String())
	}
}

func TestEngineArg(t *testing.T) {
	h := newHarness(t)
	h.withGremlins("LIVED")
	if code := h.run("run", "--base", "main", "--quiet", "--engine-arg", "go=--workers=1", "--engine-arg", "gremlins=--dry-run"); code != cli.ExitOK {
		t.Fatalf("exit %d: %s", code, h.stderr.String())
	}
	if got := strings.Join(h.exec.Last(t).Args, " "); !strings.HasSuffix(got, "--workers=1 --dry-run") {
		t.Errorf("gremlins args: %s", got)
	}
	h.exec.Calls = nil
	h.run("verify", "--quiet")
	if got := strings.Join(h.exec.Last(t).Args, " "); !strings.HasSuffix(got, "--workers=1 --dry-run") {
		t.Errorf("verify did not reuse the run's arguments: %s", got)
	}
	for _, bad := range []string{"--workers=1", "go=", "cobol=-x"} {
		if code := h.run("run", "--base", "main", "--engine-arg", bad); code != cli.ExitError {
			t.Errorf("--engine-arg %q: exit %d", bad, code)
		}
	}
}

func TestVerifyDoesNotPassWithoutProof(t *testing.T) {
	h := newHarness(t)
	h.withGremlins("LIVED")
	h.run("run", "--base", "main", "--quiet")
	if code := h.run("verify", "--quiet", "--engines", "python"); code != cli.ExitEngineFailed {
		t.Errorf("verify with another engine: exit %d\n%s", code, h.stdout.String())
	}
	for _, want := range []string{"Re-check failed", "not re-checked: 4", "Engine gremlins failed: it was left out", "pricing.go:6  conditionals boundary: `>=` became `>` (not re-checked)"} {
		if !strings.Contains(h.stdout.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, h.stdout.String())
		}
	}
	enginetest.WriteFile(t, filepath.Join(h.root, "pricing.go"), []byte("package pricing\n"))
	if code := h.run("verify", "--quiet"); code != cli.ExitEscaped {
		t.Errorf("verify after deleting the code: exit %d\n%s", code, h.stdout.String())
	}
	for _, want := range []string{"4 mutants disappeared without being caught", "no longer present: 4\n", "(no longer present)", "check the new code with: catchcheck run"} {
		if !strings.Contains(h.stdout.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, h.stdout.String())
		}
	}
}

func TestAcceptedMutants(t *testing.T) {
	h := newHarness(t)
	h.withGremlins("LIVED")
	h.run("run", "--base", "main", "--quiet", "--format", "json")
	var r mutant.Report
	if err := json.Unmarshal(h.stdout.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	accepted := filepath.Join(h.root, ".catchcheck-accepted")
	var lines strings.Builder
	for _, m := range r.Mutants {
		lines.WriteString(m.Key + "  never happens\n")
	}
	enginetest.WriteFile(t, accepted, []byte(lines.String()))
	if code := h.run("run", "--base", "main", "--quiet", "--fail-on-escaped"); code != cli.ExitOK || !strings.Contains(h.stdout.String(), "4 mutants on the changed lines accepted without a test") {
		t.Errorf("run: exit %d\n%s", code, h.stdout.String())
	}
	if code := h.run("verify", "--quiet"); code != cli.ExitOK || !strings.Contains(h.stdout.String(), "0 of 4 escaped mutants are now caught, 4 accepted without a test") ||
		!strings.Contains(h.stdout.String(), "no longer present: 0, accepted: 4\n") {
		t.Errorf("verify: exit %d\n%s", code, h.stdout.String())
	}
	report, _ := filepath.Abs("../engines/gremlins/testdata/report.json")
	if code := h.run("import", "--engines", "go", "--report", report, "--base", "main"); code != cli.ExitOK || !strings.Contains(h.stdout.String(), "4 mutants on the changed lines accepted") {
		t.Errorf("import: exit %d\n%s", code, h.stdout.String())
	}
	enginetest.WriteFile(t, accepted, []byte("not a key\n"))
	for _, args := range [][]string{
		{"run", "--base", "main", "--quiet"}, {"verify", "--quiet"}, {"import", "--engines", "go", "--report", report, "--base", "main"},
	} {
		if code := h.run(args...); code != cli.ExitError || !strings.Contains(h.stderr.String(), ".catchcheck-accepted:1:") {
			t.Errorf("%s with a malformed file: exit %d %q", args[0], code, h.stderr.String())
		}
	}
}

func TestWarningsAreShown(t *testing.T) {
	h := newHarness(t)
	h.withGremlins("LIVED")
	enginetest.WriteFile(t, filepath.Join(h.root, "pricing_test.go"), []byte("package pricing\n\nvar a = 1\n"))
	enginetest.Git(t, h.root, "add", "pricing_test.go")
	enginetest.Git(t, h.root, "commit", "-q", "-m", "test")
	enginetest.WriteFile(t, filepath.Join(h.root, "pricing_test.go"), []byte("package pricing\n"))
	const want = "Warning: Tests got shorter. Check that they still test as much as before: `pricing_test.go` (1 line fewer)\n"
	if code := h.run("run", "--base", "main", "--quiet"); code != cli.ExitOK || !strings.Contains(h.stdout.String(), want) {
		t.Errorf("run: exit %d\n%s", code, h.stdout.String())
	}
	h.withGremlins("KILLED")
	if code := h.run("verify", "--quiet"); code != cli.ExitOK || !strings.Contains(h.stdout.String(), want) {
		t.Errorf("verify: exit %d\n%s", code, h.stdout.String())
	}
}
