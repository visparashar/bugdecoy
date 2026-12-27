package pit

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/visparashar/bugdecoy/internal/diffscope"
)

// ExcludedMethods returns the names of the methods in the changed Java files
// that hold no changed line, as globs for PIT's excludedMethods, together
// with the lambdas PIT generates inside them. PIT can only be scoped to whole
// classes, so without this a small change in a large class pays for every
// mutant in it.
//
// It errs towards mutating more: constructors and static initialisers are
// never skipped, a name is kept if any method of that name was changed, and
// when a file cannot be read or understood nothing is skipped at all.
func ExcludedMethods(root string, scope *diffscope.Scope, files []string) []string {
	if scope == nil {
		return nil
	}
	declared := map[string]bool{}
	changed := map[string]bool{}
	for _, f := range files {
		if !strings.HasSuffix(f, ".java") {
			return nil // Kotlin and others: keep whole classes
		}
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f)))
		if err != nil {
			return nil
		}
		methods, ok := javaMethods(string(data))
		if !ok {
			return nil
		}
		lines := scope.Files[f]
		for _, m := range methods {
			if m.name[0] >= 'A' && m.name[0] <= 'Z' {
				continue // a constructor: PIT calls it <init> and it is never skipped
			}
			declared[m.name] = true
			for l := m.start; l <= m.end; l++ {
				if lines.Has(l) {
					changed[m.name] = true
					break
				}
			}
		}
	}
	var out []string
	for name := range declared {
		if !changed[name] {
			out = append(out, name, "lambda$"+name+"$*")
		}
	}
	sort.Strings(out)
	return out
}

// method is one method or constructor declaration: its name and the lines
// from its first annotation or modifier to its closing brace.
type method struct {
	name       string
	start, end int
}

var (
	typeDecl  = regexp.MustCompile(`(^|[^\w$.])(class|interface|enum|record)\s+[\w$]`)
	anonymous = regexp.MustCompile(`\bnew\s+[\w$.<>?,\s\[\]]+\([^;]*\)\s*$`)
	throwsEnd = regexp.MustCompile(`\)\s*throws\s+[\w$.<>?,\s]+$`)
	ident     = regexp.MustCompile(`[\w$]+$`)
	notMethod = map[string]bool{
		"if": true, "for": true, "while": true, "switch": true, "catch": true, "synchronized": true,
		"try": true, "return": true, "new": true, "else": true, "do": true, "throw": true, "assert": true,
	}
)

type block struct {
	class  bool // a class, interface, enum or record body
	method int  // index into methods of the method this block is the body of, or -1
}

// javaMethods lists the methods declared in a Java source file. It is a
// scanner, not a parser: it blanks out comments and literals, follows the
// braces, and recognises a method body as a block that opens directly in a
// type body after a header ending in "name(...)" or "name(...) throws X".
// ok is false when the braces do not balance.
func javaMethods(src string) (methods []method, ok bool) {
	code := blankJava(src)
	var stack []block
	var header strings.Builder
	headerLine := 0 // line of the first non-space character of the header
	line := 1
	for i := 0; i < len(code); i++ {
		c := code[i]
		switch c {
		case '\n':
			line++
			header.WriteByte(' ')
			continue
		case ';':
			header.Reset()
			headerLine = 0
			continue
		case '{':
			h := strings.TrimSpace(header.String())
			b := block{method: -1}
			inType := len(stack) > 0 && stack[len(stack)-1].class
			switch {
			case typeDecl.MatchString(h) || anonymous.MatchString(h):
				b.class = true
			case len(stack) == 0:
				return nil, false // code outside any type
			case inType:
				if name, ok := methodName(h); ok {
					methods = append(methods, method{name: name, start: headerLine})
					b.method = len(methods) - 1
				}
			}
			stack = append(stack, b)
			header.Reset()
			headerLine = 0
			continue
		case '}':
			if len(stack) == 0 {
				return nil, false
			}
			top := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if top.method >= 0 {
				methods[top.method].end = line
			}
			header.Reset()
			headerLine = 0
			continue
		}
		if headerLine == 0 && c != ' ' && c != '\t' && c != '\r' {
			headerLine = line
		}
		header.WriteByte(c)
	}
	if len(stack) != 0 {
		return nil, false
	}
	return methods, true
}

// methodName reads the name from a method header such as
// "@Override public <T> List<T> sort(List<T> in) throws IOException".
func methodName(h string) (string, bool) {
	if loc := throwsEnd.FindStringIndex(h); loc != nil {
		h = h[:loc[0]+1]
	}
	if !strings.HasSuffix(h, ")") || strings.Contains(h, "->") {
		return "", false
	}
	depth := 0
	for i := len(h) - 1; i >= 0; i-- {
		switch h[i] {
		case ')':
			depth++
		case '(':
			depth--
			if depth == 0 {
				name := ident.FindString(strings.TrimRight(h[:i], " \t"))
				if name == "" || notMethod[name] {
					return "", false
				}
				return name, true
			}
		}
	}
	return "", false
}

// blankJava replaces comments, string, text block and character literals
// with spaces, keeping newlines, so that braces and semicolons inside them
// are not taken for code.
func blankJava(src string) string {
	b := []byte(src)
	blank := func(from, to int) {
		for k := from; k < to && k < len(b); k++ {
			if b[k] != '\n' {
				b[k] = ' '
			}
		}
	}
	for i := 0; i < len(b); i++ {
		switch {
		case b[i] == '/' && i+1 < len(b) && b[i+1] == '/':
			j := i
			for j < len(b) && b[j] != '\n' {
				j++
			}
			blank(i, j)
			i = j
		case b[i] == '/' && i+1 < len(b) && b[i+1] == '*':
			end := strings.Index(string(b[i+2:]), "*/")
			j := len(b)
			if end >= 0 {
				j = i + 2 + end + 2
			}
			blank(i, j)
			i = j - 1
		case b[i] == '"' && i+2 < len(b) && b[i+1] == '"' && b[i+2] == '"':
			end := strings.Index(string(b[i+3:]), `"""`)
			j := len(b)
			if end >= 0 {
				j = i + 3 + end + 3
			}
			blank(i, j)
			i = j - 1
		case b[i] == '"' || b[i] == '\'':
			q := b[i]
			j := i + 1
			for j < len(b) && b[j] != q && b[j] != '\n' {
				if b[j] == '\\' {
					j++
				}
				j++
			}
			blank(i, j+1)
			i = j
		}
	}
	return string(b)
}
