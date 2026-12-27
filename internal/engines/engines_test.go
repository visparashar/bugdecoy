package engines_test

import (
	"strings"
	"testing"

	"github.com/visparashar/bugdecoy/internal/engines"
)

func TestSelect(t *testing.T) {
	all, err := engines.Select(nil)
	if err != nil || len(all) != 5 {
		t.Fatalf("Select(nil) = %d engines, %v", len(all), err)
	}
	got, err := engines.Select([]string{"Java", " ts", "pit", "rust", "golang", "py"})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range got {
		names = append(names, e.Name())
	}
	if strings.Join(names, ",") != "pit,stryker,cargo-mutants,gremlins,mutmut" {
		t.Errorf("Select = %v", names)
	}
	if _, err := engines.Select([]string{"cobol"}); err == nil || !strings.Contains(err.Error(), "known:") {
		t.Errorf("unknown engine: %v", err)
	}
	if strings.Join(engines.Names(), ",") != "cargo-mutants,gremlins,mutmut,pit,stryker" {
		t.Errorf("Names = %v", engines.Names())
	}
}

func TestEveryFileHasAtMostOneOwner(t *testing.T) {
	for _, p := range []string{"src/main/java/A.java", "a.go", "a.py", "a.ts", "src/lib.rs", "README.md"} {
		owners := 0
		for _, e := range engines.All() {
			if e.Owns(p) {
				owners++
			}
		}
		if owners > 1 {
			t.Errorf("%s has %d owners", p, owners)
		}
	}
}
