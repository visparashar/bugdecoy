package engine_test

import (
	"testing"

	"github.com/visparashar/catchcheck/internal/engine"
)

func TestIsTest(t *testing.T) {
	for path, want := range map[string]bool{
		"calc_test.go": true, "pkg/test_core.py": true, "pkg/core_test.py": true, "tests/api.rs": true,
		"src/test/java/CalcTest.java": true, "web/a.test.ts": true, "web/a.spec.tsx": true, "web/__tests__/a.js": true,
		"calc.go": false, "contest.go": false, "src/latest.py": false, "tests/data.json": false, "src/main/java/Test.java": false,
	} {
		if got := engine.IsTest(path); got != want {
			t.Errorf("IsTest(%q) = %v, want %v", path, got, want)
		}
	}
}
