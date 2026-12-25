// Package stryker adapts StrykerJS, the mutation testing tool for JavaScript
// and TypeScript.
//
// StrykerJS scopes natively: --mutate accepts "file:start-end" line ranges,
// so it is given exactly the changed lines.
package stryker

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/visparashar/catchcheck/internal/diffscope"
	"github.com/visparashar/catchcheck/internal/engine"
	"github.com/visparashar/catchcheck/internal/mutant"
)

var sourceExts = []string{".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".mts", ".cts"}

// Engine drives StrykerJS through npx, using the project's own install.
type Engine struct{}

// Name implements engine.Engine.
func (Engine) Name() string { return "stryker" }

// Language implements engine.Engine.
func (Engine) Language() string { return "JavaScript/TypeScript" }

// Tool implements engine.Engine.
func (Engine) Tool() string { return "StrykerJS" }

// Owns accepts JS/TS sources that are not tests, type declarations or
// build output.
func (Engine) Owns(path string) bool {
	if !engine.HasExt(path, sourceExts...) || strings.HasSuffix(path, ".d.ts") {
		return false
	}
	base := filepath.Base(path)
	for _, marker := range []string{".test.", ".spec.", ".config."} {
		if strings.Contains(base, marker) {
			return false
		}
	}
	return !engine.InDir(path, "node_modules", "__tests__", "__mocks__", "test", "tests", "dist", "build", "coverage", "reports", ".stryker-tmp")
}

// Run implements engine.Engine. It runs Stryker once per package.json root.
func (e Engine) Run(ctx context.Context, req engine.Request) ([]mutant.Mutant, error) {
	npx, err := req.Exec.LookPath("npx")
	if err != nil {
		return nil, &engine.Failure{Engine: e.Name(), Reason: "npx was not found", Hint: "install Node.js 18 or newer"}
	}
	packages, orphans := engine.GroupByModule(req.Root, req.Files, "package.json")
	var all []mutant.Mutant
	for _, pkg := range engine.SortedKeys(packages) {
		dir := filepath.Join(req.Root, filepath.FromSlash(pkg))
		if !hasStryker(dir) {
			return nil, &engine.Failure{Engine: e.Name(),
				Reason: "@stryker-mutator/core is not installed in " + pkg,
				Hint:   "run: npm install --save-dev @stryker-mutator/core plus the runner for your test framework, then `npx stryker init`"}
		}
		reportPath := filepath.Join(dir, "reports", "mutation", "mutation.json")
		_ = os.Remove(reportPath) // never read a stale report
		args := []string{"--no-install", "stryker", "run",
			"--mutate", MutateArg(req.Scope, pkg, packages[pkg]),
			"--reporters", "json,clear-text"}
		args = append(args, runnerArgs(dir)...)
		args = append(args, req.Args...)
		cmd := engine.Command{Dir: dir, Name: npx, Args: args}
		res, err := req.Exec.Run(ctx, cmd, req.Log)
		if err != nil {
			return nil, err
		}
		if res.ExitCode != 0 {
			return nil, &engine.Failure{Engine: e.Name(), Reason: fmt.Sprintf("stryker exited with code %d in %s", res.ExitCode, pkg),
				Hint: "the test suite must pass and stryker.config must name a test runner", Log: engine.Tail(res.Output, 30)}
		}
		data, err := os.ReadFile(reportPath)
		if err != nil {
			return nil, &engine.Failure{Engine: e.Name(), Reason: "stryker wrote no JSON report", Log: engine.Tail(res.Output, 30)}
		}
		ms, err := Parse(data, pkg)
		if err != nil {
			return nil, err
		}
		all = append(all, ms...)
	}
	if len(orphans) > 0 {
		return all, &engine.Failure{Engine: e.Name(), Reason: "no package.json found above " + strings.Join(orphans, ", "), Files: orphans}
	}
	return all, nil
}

// Import implements engine.Importer for a mutation.json report.
func (Engine) Import(_ string, reportPath string) ([]mutant.Mutant, error) {
	data, err := os.ReadFile(reportPath)
	if err != nil {
		return nil, err
	}
	return Parse(data, ".")
}

// configFiles are the names Stryker looks for when no config is given.
var configFiles = []string{
	"stryker.conf.js", "stryker.conf.mjs", "stryker.conf.cjs", "stryker.conf.json",
	"stryker.config.js", "stryker.config.mjs", "stryker.config.cjs", "stryker.config.json",
	".stryker.conf.js", ".stryker.conf.mjs", ".stryker.conf.cjs", ".stryker.conf.json",
}

// runners are the Stryker test runner plugins, best first.
var runners = []string{"vitest", "jest", "mocha", "jasmine", "karma", "tap"}

// runnerArgs lets projects without a Stryker config work out of the box: it
// picks the installed test runner plugin and per-test coverage. A project
// with its own config keeps full control.
func runnerArgs(dir string) []string {
	for _, f := range configFiles {
		if _, err := os.Stat(filepath.Join(dir, f)); err == nil {
			return nil
		}
	}
	for _, r := range runners {
		if _, err := os.Stat(filepath.Join(dir, "node_modules", "@stryker-mutator", r+"-runner")); err == nil {
			return []string{"--testRunner", r, "--coverageAnalysis", "perTest"}
		}
	}
	return nil // Stryker's command runner runs `npm test`
}

func hasStryker(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, "node_modules", "@stryker-mutator", "core"))
	return err == nil
}

// MutateArg builds Stryker's --mutate value: one "file:start-end" entry per
// run of changed lines, with paths relative to the package directory.
func MutateArg(scope *diffscope.Scope, pkg string, files []string) string {
	var parts []string
	sorted := append([]string(nil), files...)
	sort.Strings(sorted)
	for _, f := range sorted {
		rel := engine.RelTo(pkg, f)
		for _, r := range scope.Files[f].Ranges() {
			parts = append(parts, fmt.Sprintf("%s:%d-%d", rel, r.Start, r.End))
		}
	}
	return strings.Join(parts, ",")
}

// report mirrors the mutation-testing-report-schema fields that are used.
type report struct {
	Files map[string]struct {
		Source  string `json:"source"`
		Mutants []struct {
			MutatorName string   `json:"mutatorName"`
			Replacement string   `json:"replacement"`
			Status      string   `json:"status"`
			CoveredBy   []string `json:"coveredBy"`
			KilledBy    []string `json:"killedBy"`
			Location    struct {
				Start struct{ Line, Column int } `json:"start"`
				End   struct{ Line, Column int } `json:"end"`
			} `json:"location"`
		} `json:"mutants"`
	} `json:"files"`
	TestFiles map[string]struct {
		Tests []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"tests"`
	} `json:"testFiles"`
}

// Parse maps a Stryker JSON report onto mutants. pkg is the package directory
// relative to the project root; Stryker reports paths relative to it.
func Parse(data []byte, pkg string) ([]mutant.Mutant, error) {
	var r report
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, fmt.Errorf("reading stryker report: %w", err)
	}
	testNames := map[string]string{}
	for file, tf := range r.TestFiles {
		for _, t := range tf.Tests {
			name := t.Name
			if file != "" {
				name = filepath.Base(file) + " > " + name
			}
			testNames[t.ID] = name
		}
	}
	var out []mutant.Mutant
	for file, f := range r.Files {
		lines := strings.Split(f.Source, "\n")
		for _, m := range f.Mutants {
			start, end := m.Location.Start, m.Location.End
			original := lineAt(lines, start.Line)
			snippet := extract(lines, start.Line, start.Column, end.Line, end.Column)
			mutated := ""
			if start.Line == end.Line && original != "" {
				raw := lines[start.Line-1]
				if a, b := start.Column-1, end.Column-1; a >= 0 && b <= len(raw) && a <= b {
					mutated = strings.TrimSpace(raw[:a] + m.Replacement + raw[b:])
				}
			}
			out = append(out, mutant.Mutant{
				Engine:      "stryker",
				File:        engine.Join(pkg, filepath.ToSlash(file)),
				Line:        start.Line,
				Column:      start.Column,
				Mutator:     m.MutatorName,
				Kind:        kind(m.MutatorName, snippet, m.Replacement),
				Description: describe(m.MutatorName, snippet, m.Replacement),
				Original:    original,
				Mutated:     mutated,
				Status:      status(m.Status),
				CoveredBy:   names(m.CoveredBy, testNames),
				KilledBy:    names(m.KilledBy, testNames),
			})
		}
	}
	return out, nil
}

// kind uses the operator change for operator mutators, because Stryker's
// EqualityOperator covers both boundary (>= to >) and negation (>= to <).
func kind(mutator, snippet, replacement string) mutant.Kind {
	switch mutator {
	case "EqualityOperator", "ArithmeticOperator", "LogicalOperator", "AssignmentOperator":
		if k := mutant.ClassifyChange(snippet, replacement); k != mutant.KindOther {
			return k
		}
	}
	return mutant.Classify(mutator, "")
}

func describe(mutator, snippet, replacement string) string {
	snippet = oneLine(snippet, 60)
	replacement = oneLine(replacement, 60)
	if snippet == "" {
		return fmt.Sprintf("%s: inserted `%s`", mutator, replacement)
	}
	if replacement == "" || replacement == "{}" {
		return fmt.Sprintf("%s: removed `%s`", mutator, snippet)
	}
	from, to := mutant.DiffCore(snippet, replacement)
	if from != "" && to != "" && len(from) < len(snippet) {
		return fmt.Sprintf("%s: `%s` became `%s` in `%s`", mutator, from, to, snippet)
	}
	return fmt.Sprintf("%s: `%s` became `%s`", mutator, snippet, replacement)
}

func oneLine(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > max {
		s = s[:max-3] + "..."
	}
	return s
}

func lineAt(lines []string, n int) string {
	if n < 1 || n > len(lines) {
		return ""
	}
	return strings.TrimSpace(lines[n-1])
}

// extract returns the source between two 1-based line/column positions.
func extract(lines []string, sl, sc, el, ec int) string {
	if sl < 1 || el > len(lines) || sl > el {
		return ""
	}
	if sl == el {
		l := lines[sl-1]
		if sc-1 < 0 || ec-1 > len(l) || sc > ec {
			return ""
		}
		return l[sc-1 : ec-1]
	}
	var b strings.Builder
	first := lines[sl-1]
	if sc-1 <= len(first) {
		b.WriteString(first[sc-1:])
	}
	for i := sl; i < el-1; i++ {
		b.WriteString("\n" + lines[i])
	}
	last := lines[el-1]
	if ec-1 <= len(last) {
		b.WriteString("\n" + last[:ec-1])
	}
	return b.String()
}

func names(ids []string, byID map[string]string) []string {
	var out []string
	for _, id := range ids {
		if n, ok := byID[id]; ok {
			out = append(out, n)
		} else {
			out = append(out, id)
		}
	}
	return out
}

func status(s string) mutant.Status {
	switch s {
	case "Killed":
		return mutant.Killed
	case "Survived":
		return mutant.Survived
	case "NoCoverage":
		return mutant.NoCoverage
	case "Timeout":
		return mutant.Timeout
	case "CompileError":
		return mutant.NotViable
	case "Ignored", "Pending":
		return mutant.Skipped
	default: // RuntimeError
		return mutant.Error
	}
}
