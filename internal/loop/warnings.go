package loop

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/visparashar/catchcheck/internal/diffscope"
	"github.com/visparashar/catchcheck/internal/engine"
	"github.com/visparashar/catchcheck/internal/mutant"
)

// removals warns about deleted code and shrunken tests. Mutants are made from
// code that exists, so neither can show up as an escaped mutant.
func removals(scope *diffscope.Scope, engines []engine.Engine) []string {
	var code, tests []string
	for path, c := range scope.Removed {
		switch {
		case engine.IsTest(path):
			if c.Net > 0 {
				tests = append(tests, fmt.Sprintf("`%s` (%s fewer)", path, plural(c.Net, "line")))
			}
		case c.Pure > 0 && owned(path, engines):
			code = append(code, fmt.Sprintf("`%s` (%s)", path, plural(c.Pure, "line")))
		}
	}
	var out []string
	if len(code) > 0 {
		out = append(out, "Code was deleted, and deleted code cannot be mutated. Check that a test covers what should happen without it: "+some(code))
	}
	if len(tests) > 0 {
		out = append(out, "Tests got shorter. Check that they still test as much as before: "+some(tests))
	}
	return out
}

func owned(path string, engines []engine.Engine) bool {
	for _, e := range engines {
		if e.Owns(path) {
			return true
		}
	}
	return false
}

// generatedGo is the marker line Go tools agree on (go.dev/s/generatedcode).
var generatedGo = regexp.MustCompile(`^// Code generated .* DO NOT EDIT\.$`)

// dropGenerated takes generated Go files out of the scope and names them.
// Tests belong to the generator, and a fix there would be overwritten.
func dropGenerated(scope *diffscope.Scope) []string {
	var files []string
	for path := range scope.Files {
		if strings.HasSuffix(path, ".go") && isGenerated(filepath.Join(scope.Root, filepath.FromSlash(path))) {
			delete(scope.Files, path)
			delete(scope.Removed, path)
			files = append(files, "`"+path+"`")
		}
	}
	if len(files) == 0 {
		return nil
	}
	return []string{"Generated code was not checked: " + some(files)}
}

func isGenerated(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false // the engine will say what is wrong with it
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if generatedGo.MatchString(line) {
			return true
		}
		if strings.HasPrefix(line, "package ") {
			return false // the marker only counts above the code
		}
	}
	return false
}

// skipped warns about mutants on changed lines that an engine did not run.
func skipped(ms []mutant.Mutant) []string {
	var at []string
	for _, m := range ms {
		if m.Status == mutant.Skipped {
			at = append(at, fmt.Sprintf("`%s:%d` (%s)", m.File, m.Line, m.Engine))
		}
	}
	if len(at) == 0 {
		return nil
	}
	return []string{plural(len(at), "mutant") + " on the changed lines skipped by the engine and not tested: " + some(at)}
}

// some lists the first few items in order and counts the rest.
func some(items []string) string {
	const most = 5
	sort.Strings(items)
	if len(items) <= most {
		return strings.Join(items, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(items[:most], ", "), len(items)-most)
}
