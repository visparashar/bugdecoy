package engine

import (
	"path"
	"strings"
)

// IsTest reports whether a slash path looks like test code in one of the
// supported languages, by the naming rules of their usual test runners.
func IsTest(p string) bool {
	if !HasExt(p, ".go", ".py", ".rs", ".java", ".kt", ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".mts", ".cts") {
		return false
	}
	base := path.Base(p)
	name := strings.TrimSuffix(base, path.Ext(base))
	return strings.HasPrefix(name, "test_") || strings.HasSuffix(name, "_test") ||
		strings.HasSuffix(name, ".test") || strings.HasSuffix(name, ".spec") ||
		InDir(p, "test", "tests", "__tests__")
}
