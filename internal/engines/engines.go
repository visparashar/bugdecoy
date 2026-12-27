// Package engines lists the language adapters. Adding a language means
// writing an engine.Engine and adding it to All.
package engines

import (
	"fmt"
	"sort"
	"strings"

	"github.com/visparashar/bugdecoy/internal/engine"
	"github.com/visparashar/bugdecoy/internal/engines/cargomutants"
	"github.com/visparashar/bugdecoy/internal/engines/gremlins"
	"github.com/visparashar/bugdecoy/internal/engines/mutmut"
	"github.com/visparashar/bugdecoy/internal/engines/pit"
	"github.com/visparashar/bugdecoy/internal/engines/stryker"
)

// All returns every adapter, in the order they run.
func All() []engine.Engine {
	return []engine.Engine{
		pit.Engine{},
		gremlins.Engine{},
		mutmut.Engine{},
		stryker.Engine{},
		cargomutants.Engine{},
	}
}

// Select returns the adapters named in names, or all of them when names is
// empty. Languages may be used as aliases ("java", "go", "python", "js",
// "ts", "rust").
func Select(names []string) ([]engine.Engine, error) {
	if len(names) == 0 {
		return All(), nil
	}
	aliases := map[string]string{
		"java": "pit", "kotlin": "pit", "jvm": "pit",
		"go": "gremlins", "golang": "gremlins",
		"python": "mutmut", "py": "mutmut",
		"js": "stryker", "javascript": "stryker", "ts": "stryker", "typescript": "stryker", "node": "stryker",
		"rust": "cargo-mutants", "cargo": "cargo-mutants",
	}
	byName := map[string]engine.Engine{}
	for _, e := range All() {
		byName[e.Name()] = e
	}
	var out []engine.Engine
	seen := map[string]bool{}
	for _, n := range names {
		n = strings.ToLower(strings.TrimSpace(n))
		if a, ok := aliases[n]; ok {
			n = a
		}
		e, ok := byName[n]
		if !ok {
			return nil, fmt.Errorf("unknown engine %q (known: %s)", n, strings.Join(Names(), ", "))
		}
		if !seen[n] {
			seen[n] = true
			out = append(out, e)
		}
	}
	return out, nil
}

// Names lists the adapter names, sorted.
func Names() []string {
	var out []string
	for _, e := range All() {
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out
}
