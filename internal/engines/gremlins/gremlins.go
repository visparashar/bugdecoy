// Package gremlins adapts Gremlins, the mutation testing tool for Go.
//
// Gremlins scopes natively: --diff <ref> makes it mutate only the lines that
// changed since ref, so no time is spent outside the change.
package gremlins

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/visparashar/catchcheck/internal/engine"
	"github.com/visparashar/catchcheck/internal/mutant"
)

const binary = "gremlins"

// Engine drives Gremlins.
type Engine struct{}

// Name implements engine.Engine.
func (Engine) Name() string { return "gremlins" }

// Language implements engine.Engine.
func (Engine) Language() string { return "Go" }

// Tool implements engine.Engine.
func (Engine) Tool() string { return "Gremlins" }

// Owns accepts non-test Go files outside vendor and testdata directories.
func (Engine) Owns(path string) bool {
	return strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") &&
		!engine.InDir(path, "vendor", "testdata")
}

// Run implements engine.Engine. It runs Gremlins once per Go module.
func (e Engine) Run(ctx context.Context, req engine.Request) ([]mutant.Mutant, error) {
	bin, err := req.Exec.LookPath(binary)
	if err != nil {
		return nil, &engine.Failure{Engine: e.Name(), Reason: "the gremlins command was not found",
			Hint: "install it with: go install github.com/go-gremlins/gremlins/cmd/gremlins@latest"}
	}
	modules, orphans := engine.GroupByModule(req.Root, req.Files, "go.mod")
	var all []mutant.Mutant
	for i, mod := range engine.SortedKeys(modules) {
		out := filepath.Join(req.WorkDir, fmt.Sprintf("gremlins-%d.json", i))
		cmd := engine.Command{
			Dir:  filepath.Join(req.Root, filepath.FromSlash(mod)),
			Name: bin,
			Args: append([]string{"unleash", "--diff", req.Scope.MergeBase, "--output", out}, req.Args...),
		}
		res, err := req.Exec.Run(ctx, cmd, req.Log)
		if err != nil {
			return nil, err
		}
		switch res.ExitCode {
		case 0, 10, 11, 12:
		case 20: // --diff touched no file Gremlins walked: nothing to mutate here
			continue
		default:
			return nil, &engine.Failure{Engine: e.Name(),
				Reason: fmt.Sprintf("gremlins exited with code %d in module %s", res.ExitCode, mod),
				Hint:   "run `" + cmd.String() + "` in that directory to see the full error; the tests must pass before mutation testing",
				Log:    engine.Tail(res.Output, 30)}
		}
		ms, err := parseFile(out, mod)
		if err != nil {
			return nil, &engine.Failure{Engine: e.Name(), Reason: err.Error(), Log: engine.Tail(res.Output, 30)}
		}
		all = append(all, ms...)
	}
	if len(orphans) > 0 {
		return all, &engine.Failure{Engine: e.Name(), Reason: "no go.mod found above " + strings.Join(orphans, ", "), Files: orphans}
	}
	return all, nil
}

// Import implements engine.Importer for a report written with --output.
func (Engine) Import(_ string, reportPath string) ([]mutant.Mutant, error) {
	return parseFile(reportPath, ".")
}

// report mirrors the parts of Gremlins' --output JSON that are used.
type report struct {
	GoModule string `json:"go_module"`
	Files    []struct {
		FileName  string `json:"file_name"`
		Mutations []struct {
			ID       string   `json:"id"`
			Function string   `json:"function"`
			Type     string   `json:"type"`
			Status   string   `json:"status"`
			Original string   `json:"original"`
			Mutated  string   `json:"mutated"`
			TestsRun []string `json:"tests_run"`
			Line     int      `json:"line"`
			Column   int      `json:"column"`
		} `json:"mutations"`
	} `json:"files"`
}

func parseFile(path, mod string) ([]mutant.Mutant, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("gremlins wrote no report: %w", err)
	}
	return Parse(data, mod)
}

// Parse maps a Gremlins JSON report onto mutants. mod is the module directory
// relative to the project root; Gremlins reports paths relative to it.
func Parse(data []byte, mod string) ([]mutant.Mutant, error) {
	var r report
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, fmt.Errorf("reading gremlins report: %w", err)
	}
	var out []mutant.Mutant
	for _, f := range r.Files {
		for _, m := range f.Mutations {
			original, mutated := strings.TrimSpace(m.Original), strings.TrimSpace(m.Mutated)
			from, to := mutant.DiffCore(original, mutated)
			desc := humanType(m.Type)
			if from != "" || to != "" {
				desc += fmt.Sprintf(": `%s` became `%s`", from, to)
			}
			out = append(out, mutant.Mutant{
				Engine:      "gremlins",
				File:        engine.Join(mod, filepath.ToSlash(f.FileName)),
				Line:        m.Line,
				Column:      m.Column,
				Function:    m.Function,
				Mutator:     m.Type,
				Kind:        mutant.Classify(m.Type, ""),
				Description: desc,
				Original:    original,
				Mutated:     mutated,
				Status:      status(m.Status),
				CoveredBy:   m.TestsRun,
			})
		}
	}
	return out, nil
}

func humanType(t string) string {
	return strings.ToLower(strings.ReplaceAll(t, "_", " "))
}

func status(s string) mutant.Status {
	switch s {
	case "KILLED":
		return mutant.Killed
	case "LIVED":
		return mutant.Survived
	case "NOT COVERED":
		return mutant.NoCoverage
	case "TIMED OUT", "RUN TIMED OUT":
		return mutant.Timeout
	case "NOT VIABLE":
		return mutant.NotViable
	case "SKIPPED":
		return mutant.Skipped
	default: // ERRORED, FLAKY and anything newer
		return mutant.Error
	}
}
