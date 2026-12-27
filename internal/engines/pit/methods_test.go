package pit

import (
	"reflect"
	"strings"
	"testing"

	"github.com/visparashar/bugdecoy/internal/diffscope"
	"github.com/visparashar/bugdecoy/internal/engine/enginetest"
)

const javaSource = `package a;

import java.util.List;

/** A class with { braces } in its comment. */
@SuppressWarnings("unchecked")
public class Prices {
    private static final String OPEN = "{";
    private final List<String> names = new java.util.ArrayList<>();

    static {
        System.out.println("}");
    }

    public Prices() {
        this.names.add("x");
    }

    @Override
    public String toString() {
        return OPEN + '}';
    }

    public <T> T first(List<T> in) throws IllegalStateException, java.io.IOException {
        if (in.isEmpty()) {
            throw new IllegalStateException();
        }
        Runnable r = () -> {
            System.out.println(in);
        };
        r.run();
        return in.get(0);
    }

    int total(int q) {
        Comparable<Integer> c = new Comparable<Integer>() {
            @Override
            public int compareTo(Integer o) {
                return o;
            }
        };
        return q * 10;
    }

    String block() {
        return """
            not a { brace
            """;
    }

    abstract static class Inner {
        abstract int size();

        int twice() {
            return size() * 2;
        }
    }

    enum Kind {
        A, B;

        boolean isA() {
            return this == A;
        }
    }
}
`

func TestJavaMethods(t *testing.T) {
	ms, ok := javaMethods(javaSource)
	if !ok {
		t.Fatal("not understood")
	}
	got := map[string][2]int{}
	for _, m := range ms {
		got[m.name] = [2]int{m.start, m.end}
	}
	want := map[string][2]int{
		"Prices":    {15, 17},
		"toString":  {19, 22},
		"first":     {24, 33},
		"compareTo": {37, 40},
		"total":     {35, 43},
		"block":     {45, 49},
		"twice":     {54, 56},
		"isA":       {62, 64},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v\nwant %v", got, want)
	}
}

func TestJavaMethodsRejectsUnbalancedCode(t *testing.T) {
	for _, src := range []string{"class A {", "class A { } }", "void f() { }", "class A { /* } */"} {
		if _, ok := javaMethods(src); ok {
			t.Errorf("%q was accepted", src)
		}
	}
}

func TestMethodName(t *testing.T) {
	cases := map[string]string{
		"@Override public String toString()":         "toString",
		"public <T> T first(List<T> in) throws X, Y": "first",
		"int  sum ( int a, int b )":                  "sum",
		"@A(value = \"x\") void annotated()":         "annotated",
		"if (x)":                                     "",
		"synchronized (lock)":                        "",
		"Runnable r = () ->":                         "",
		"static":                                     "",
		"for (int i = 0; i < n; i++)":                "",
		"void broken(int a":                          "",
		"(x)":                                        "",
	}
	for h, want := range cases {
		got, ok := methodName(h)
		if got != want || ok != (want != "") {
			t.Errorf("%q: got %q %v, want %q", h, got, ok, want)
		}
	}
}

func scopeOf(file string, ranges ...[2]int) *diffscope.Scope {
	ls := diffscope.LineSet{}
	for _, r := range ranges {
		ls.Add(r[0], r[1])
	}
	return &diffscope.Scope{Files: map[string]diffscope.LineSet{file: ls}}
}

func TestExcludedMethods(t *testing.T) {
	root := t.TempDir()
	const f = "src/main/java/a/Prices.java"
	enginetest.WriteFile(t, root+"/"+f, []byte(javaSource))
	all := []string{"block", "compareTo", "first", "isA", "toString", "total", "twice"}
	keep := func(names ...string) []string {
		var out []string
		for _, n := range all {
			skip := false
			for _, k := range names {
				skip = skip || n == k
			}
			if !skip {
				out = append(out, n, "lambda$"+n+"$*")
			}
		}
		return sortedCopy(out)
	}
	cases := []struct {
		name  string
		lines [][2]int
		want  []string
	}{
		{"one method", [][2]int{{26, 26}}, keep("first")},
		{"lambda body keeps its method", [][2]int{{30, 30}}, keep("first")},
		{"anonymous class keeps both", [][2]int{{39, 39}}, keep("total", "compareTo")},
		{"nested class method", [][2]int{{54, 54}}, keep("twice")},
		{"annotation line counts", [][2]int{{19, 19}}, keep("toString")},
		{"field change mutates no method", [][2]int{{8, 8}}, keep()},
		{"constructor is never skipped", [][2]int{{16, 16}}, keep()},
	}
	for _, c := range cases {
		got := ExcludedMethods(root, scopeOf(f, c.lines...), []string{f})
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v\nwant %v", c.name, got, c.want)
		}
	}
}

func TestExcludedMethodsKeepsEverythingWhenUnsure(t *testing.T) {
	root := t.TempDir()
	enginetest.WriteFile(t, root+"/A.java", []byte("class A { void f() { }"))
	enginetest.WriteFile(t, root+"/B.kt", []byte("class B"))
	enginetest.WriteFile(t, root+"/C.java", []byte("class C { void f() { } void g() { } }"))
	sc := scopeOf("C.java", [2]int{1, 1})
	for name, files := range map[string][]string{
		"unbalanced": {"A.java"},
		"kotlin":     {"B.kt", "C.java"},
		"missing":    {"Gone.java"},
	} {
		if got := ExcludedMethods(root, sc, files); got != nil {
			t.Errorf("%s: %v", name, got)
		}
	}
	if got := ExcludedMethods(root, nil, []string{"C.java"}); got != nil {
		t.Errorf("no scope: %v", got)
	}
	// A name is kept when any method of that name changed.
	enginetest.WriteFile(t, root+"/D.java", []byte("class D {\n void f() { }\n void f(int a) { }\n void g() { }\n}"))
	if got := ExcludedMethods(root, scopeOf("D.java", [2]int{2, 2}), []string{"D.java"}); !reflect.DeepEqual(got, []string{"g", "lambda$g$*"}) {
		t.Errorf("overloads: %v", got)
	}
}

func TestBlankJava(t *testing.T) {
	src := "a // x {\nb /* {\n} */ c \"{\\\"}\" '}' \"\"\"\n{\n\"\"\" d"
	got := blankJava(src)
	if strings.ContainsAny(got, "{}") || strings.Count(got, "\n") != strings.Count(src, "\n") {
		t.Errorf("blankJava(%q) = %q", src, got)
	}
	for _, kept := range []string{"a", "b", "c", "d"} {
		if !strings.Contains(got, kept) {
			t.Errorf("lost %q: %q", kept, got)
		}
	}
	if got := blankJava("x /* open"); strings.Contains(got, "open") {
		t.Errorf("unterminated comment kept: %q", got)
	}
	if got := blankJava("x \"\"\" open"); strings.Contains(got, "open") {
		t.Errorf("unterminated text block kept: %q", got)
	}
}

func sortedCopy(s []string) []string {
	out := append([]string(nil), s...)
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}
