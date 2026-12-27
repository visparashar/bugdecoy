package pit

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/visparashar/bugdecoy/internal/diffscope"
	"github.com/visparashar/bugdecoy/internal/engine"
	"github.com/visparashar/bugdecoy/internal/engine/enginetest"
	"github.com/visparashar/bugdecoy/internal/mutant"
)

func TestOwns(t *testing.T) {
	e := Engine{}
	for path, want := range map[string]bool{
		"src/main/java/com/x/Foo.java":          true,
		"core/src/main/kotlin/com/x/Bar.kt":     true,
		"src/test/java/com/x/FooTest.java":      false,
		"src/main/java/com/x/package-info.java": false,
		"src/main/java/module-info.java":        false,
		"src/main/resources/a.java":             false,
		"Foo.java":                              false,
	} {
		if got := e.Owns(path); got != want {
			t.Errorf("Owns(%q) = %v", path, got)
		}
	}
	if e.Name() != "pit" || e.Language() != "Java/Kotlin" || e.Tool() != "PIT" {
		t.Error("identity is wrong")
	}
}

func TestSplitSourceAndClassGlob(t *testing.T) {
	mod, rel, ok := splitSource("lib/core/src/main/java/com/x/Foo.java")
	if !ok || mod != "lib/core" || rel != "com/x/Foo.java" {
		t.Errorf("splitSource = %q %q %v", mod, rel, ok)
	}
	if mod, _, _ := splitSource("src/main/kotlin/A.kt"); mod != "." {
		t.Errorf("root module = %q", mod)
	}
	if g := ClassGlob("com/x/Foo.java"); g != "com.x.Foo*" {
		t.Errorf("ClassGlob = %q", g)
	}
	if g := ClassGlob("Util.kt"); g != "Util*" {
		t.Errorf("ClassGlob default package = %q", g)
	}
}

func TestTestGlobs(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"src/test/java/com/x/ATest.java", "src/test/java/com/x/deep/BTest.java", "src/test/kotlin/org/y/CTest.kt", "src/test/java/com/x/data.txt"} {
		enginetest.WriteFile(t, filepath.Join(dir, f), nil)
	}
	if got := testGlobs(dir); !reflect.DeepEqual(got, []string{"com.x.*", "org.y.*"}) {
		t.Errorf("testGlobs = %v", got)
	}
	if got := testGlobs(t.TempDir()); !reflect.DeepEqual(got, []string{"*"}) {
		t.Errorf("no tests = %v", got)
	}
	flat := t.TempDir()
	enginetest.WriteFile(t, filepath.Join(flat, "src/test/java/RootTest.java"), nil)
	if got := testGlobs(flat); !reflect.DeepEqual(got, []string{"*"}) {
		t.Errorf("default package = %v", got)
	}
}

func TestTestNames(t *testing.T) {
	got := tests("com.x.FooTest.[engine:junit-jupiter]/[class:com.x.FooTest]/[method:works()]|" +
		"com.x.FooTest.[engine:junit-jupiter]/[class:com.x.FooTest]/[nested-class:Inner]/[test-template:cases(int)]|" +
		"works(com.x.LegacyTest)|plain|plain|")
	want := []string{"FooTest.works()", "FooTest.cases(int)", "LegacyTest.works()", "plain"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("tests = %v, want %v", got, want)
	}
}

func TestParseRecordedReport(t *testing.T) {
	data := enginetest.ReadFile(t, "testdata/mutations.xml")
	ms, err := Parse(data, func(p string) string { return "src/main/java/" + p })
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 5 {
		t.Fatalf("got %d mutants, want 5", len(ms))
	}
	var boundary *mutant.Mutant
	for i, m := range ms {
		if m.Mutator == "ConditionalsBoundaryMutator" {
			boundary = &ms[i]
		}
	}
	if boundary == nil {
		t.Fatal("boundary mutant missing")
	}
	want := mutant.Mutant{
		Engine: "pit", File: "src/main/java/com/example/pricing/PriceCalculator.java", Line: 7,
		Function: "PriceCalculator.total", Mutator: "ConditionalsBoundaryMutator", Kind: mutant.KindBoundary,
		Description: "changed conditional boundary", Status: mutant.Survived,
		CoveredBy: []string{"PriceCalculatorTest.totalIsPositive()"},
	}
	if !reflect.DeepEqual(*boundary, want) {
		t.Errorf("boundary =\n%+v\nwant\n%+v", *boundary, want)
	}
	skipped, err := Parse(data, func(string) string { return "" })
	if err != nil || len(skipped) != 0 {
		t.Errorf("unresolved files should be dropped: %v, %v", skipped, err)
	}
	if _, err := Parse([]byte("<mutations"), nil); err == nil {
		t.Error("no error for invalid XML")
	}
}

func TestStatus(t *testing.T) {
	for s, want := range map[string]mutant.Status{
		"KILLED": mutant.Killed, "SURVIVED": mutant.Survived, "NO_COVERAGE": mutant.NoCoverage,
		"TIMED_OUT": mutant.Timeout, "MEMORY_ERROR": mutant.Timeout, "NON_VIABLE": mutant.NotViable, "RUN_ERROR": mutant.Error,
	} {
		if got := status(s); got != want {
			t.Errorf("status(%q) = %q", s, got)
		}
	}
}

func TestImportIndexesSources(t *testing.T) {
	root := t.TempDir()
	enginetest.WriteFile(t, filepath.Join(root, "app/src/main/java/com/example/pricing/PriceCalculator.java"), []byte("x"))
	enginetest.WriteFile(t, filepath.Join(root, "app/target/src/main/java/com/example/pricing/PriceCalculator.java"), []byte("x"))
	ms, err := Engine{}.Import(root, "testdata/mutations.xml")
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 5 || ms[0].File != "app/src/main/java/com/example/pricing/PriceCalculator.java" {
		t.Errorf("import = %d mutants, first file %q", len(ms), ms[0].File)
	}
	if _, err := (Engine{}).Import(root, "missing.xml"); err == nil {
		t.Error("no error for a missing report")
	}
}

func project(t *testing.T, files ...string) string {
	root := t.TempDir()
	for _, f := range files {
		enginetest.WriteFile(t, filepath.Join(root, f), nil)
	}
	return root
}

func request(root string, exec engine.Executor, files ...string) engine.Request {
	return engine.Request{Root: root, Scope: &diffscope.Scope{}, Files: files, WorkDir: root, Exec: exec}
}

func TestMavenSingleModule(t *testing.T) {
	root := project(t, "pom.xml", "src/test/java/com/example/pricing/PriceCalculatorTest.java")
	report := enginetest.ReadFile(t, "testdata/mutations.xml")
	exec := &enginetest.Exec{Paths: map[string]string{"mvn": "/usr/bin/mvn"}}
	exec.Handler = func(c engine.Command) (engine.Outcome, error) {
		enginetest.WriteFile(t, filepath.Join(c.Dir, "target/pit-reports/mutations.xml"), report)
		return engine.Outcome{}, nil
	}
	enginetest.WriteFile(t, filepath.Join(root, "src/main/java/com/example/pricing/PriceCalculator.java"), nil)
	req := request(root, exec, "src/main/java/com/example/pricing/PriceCalculator.java")
	req.Args = []string{"-DexcludedTestClasses=*SlowTest"}
	ms, err := Engine{}.Run(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 5 || ms[0].File != "src/main/java/com/example/pricing/PriceCalculator.java" {
		t.Fatalf("got %d mutants: %+v", len(ms), ms)
	}
	c := exec.Last(t)
	args := strings.Join(c.Args, " ")
	for _, want := range []string{
		"org.pitest:pitest-maven:mutationCoverage",
		"-DtargetClasses=com.example.pricing.PriceCalculator*",
		"-DtargetTests=com.example.pricing.*",
		"-DfullMutationMatrix=true",
		"-DexcludedTestClasses=*SlowTest",
	} {
		if !strings.Contains(args, want) {
			t.Errorf("args lack %q: %s", want, args)
		}
	}
	if strings.Contains(args, "-pl") || c.Name != "/usr/bin/mvn" {
		t.Errorf("unexpected command %s %s", c.Name, args)
	}
}

func TestMavenMultiModuleUsesWrapperAndProjectList(t *testing.T) {
	root := project(t, "pom.xml", "mvnw", "core/pom.xml", "api/pom.xml")
	exec := &enginetest.Exec{}
	_, err := Engine{}.Run(context.Background(), request(root, exec,
		"core/src/main/java/a/A.java", "api/src/main/java/b/B.java"))
	if err != nil {
		t.Fatal(err)
	}
	c := exec.Last(t)
	if c.Name != "./mvnw" || enginetest.Arg(c.Args, "-pl") != "api,core" || !strings.Contains(strings.Join(c.Args, " "), "-am") {
		t.Errorf("command = %s %v", c.Name, c.Args)
	}
	if got := enginetest.Arg(c.Args, "-DtargetClasses"); got != "a.A*,b.B*" {
		t.Errorf("targetClasses = %q", got)
	}
}

func TestGradle(t *testing.T) {
	root := project(t, "settings.gradle", "gradlew", "app/build.gradle")
	report := enginetest.ReadFile(t, "testdata/mutations.xml")
	exec := &enginetest.Exec{Handler: func(c engine.Command) (engine.Outcome, error) {
		enginetest.WriteFile(t, filepath.Join(c.Dir, "app/build/reports/pitest/mutations.xml"), report)
		return engine.Outcome{}, nil
	}}
	req := request(root, exec, "app/src/main/java/com/example/pricing/PriceCalculator.java")
	req.Args = []string{"--offline"}
	ms, err := Engine{}.Run(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 5 || !strings.HasPrefix(ms[0].File, "app/src/main/java/") {
		t.Fatalf("got %d mutants", len(ms))
	}
	c := exec.Last(t)
	if c.Name != "./gradlew" || strings.Join(c.Args[len(c.Args)-2:], " ") != ":app:pitest --offline" {
		t.Errorf("command = %s %v", c.Name, c.Args)
	}
	script := string(enginetest.ReadFile(t, enginetest.Arg(c.Args, "--init-script")))
	for _, want := range []string{"plugins.withId('info.solidsoft.pitest')", "targetClasses = ['com.example.pricing.PriceCalculator*']", "outputFormats = ['XML']"} {
		if !strings.Contains(script, want) {
			t.Errorf("init script lacks %q:\n%s", want, script)
		}
	}
	if gradleTask(".") != "pitest" || gradleTask("a/b") != ":a:b:pitest" {
		t.Error("gradleTask is wrong")
	}
}

func TestRunFailures(t *testing.T) {
	var f *engine.Failure
	_, err := Engine{}.Run(context.Background(), request(t.TempDir(), &enginetest.Exec{}, "src/main/java/A.java"))
	if !errors.As(err, &f) || !strings.Contains(f.Reason, "no pom.xml") {
		t.Errorf("no build: %v", err)
	}
	_, err = Engine{}.Run(context.Background(), request(project(t, "pom.xml"), &enginetest.Exec{}, "src/main/java/A.java"))
	if !errors.As(err, &f) || !strings.Contains(f.Reason, "mvn was not found") {
		t.Errorf("no mvn: %v", err)
	}
	cases := map[string]string{
		"Task 'pitest' not found in root project": "does not apply the PIT plugin",
		"No test library found":                   "no test framework support",
		"Tests did not pass without mutation":     "some tests fail when PIT runs them",
		"[ERROR] There are test failures.":        "tests fail without any mutation",
		"something else":                          "build running PIT failed",
	}
	for output, want := range cases {
		exec := &enginetest.Exec{Paths: map[string]string{"mvn": "mvn"}, Handler: func(engine.Command) (engine.Outcome, error) {
			return engine.Outcome{ExitCode: 1, Output: output}, nil
		}}
		_, err := Engine{}.Run(context.Background(), request(project(t, "pom.xml"), exec, "src/main/java/A.java"))
		if !errors.As(err, &f) || !strings.Contains(f.Reason, want) || f.Hint == "" {
			t.Errorf("%q: %v", output, err)
		}
	}
	startErr := &enginetest.Exec{Paths: map[string]string{"mvn": "mvn"}, Handler: func(engine.Command) (engine.Outcome, error) {
		return engine.Outcome{}, errors.New("boom")
	}}
	if _, err := (Engine{}).Run(context.Background(), request(project(t, "pom.xml"), startErr, "src/main/java/A.java")); err == nil || errors.As(err, &f) {
		t.Errorf("start error: %v", err)
	}
}

func TestStaleReportIsRemoved(t *testing.T) {
	root := project(t, "pom.xml")
	stale := filepath.Join(root, "target/pit-reports/mutations.xml")
	enginetest.WriteFile(t, stale, enginetest.ReadFile(t, "testdata/mutations.xml"))
	ms, err := Engine{}.Run(context.Background(), request(root, &enginetest.Exec{Paths: map[string]string{"mvn": "mvn"}}, "src/main/java/A.java"))
	if err != nil || len(ms) != 0 {
		t.Errorf("stale report was read: %d mutants, %v", len(ms), err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Error("stale report still exists")
	}
}

func TestDetectBuildVariants(t *testing.T) {
	for _, marker := range []string{"build.gradle", "build.gradle.kts", "settings.gradle", "settings.gradle.kts"} {
		b, err := detectBuild(project(t, marker))
		if err != nil || b.tool != "gradle" || b.wrapper != "" {
			t.Errorf("%s: %+v, %v", marker, b, err)
		}
	}
}

func TestMavenProjectList(t *testing.T) {
	for name, tc := range map[string]struct {
		files []string
		pl    string
	}{
		"one sub-module":  {[]string{"core/src/main/java/a/A.java"}, "core"},
		"root and module": {[]string{"src/main/java/a/A.java", "core/src/main/java/b/B.java"}, "core"},
	} {
		exec := &enginetest.Exec{Paths: map[string]string{"mvn": "mvn"}}
		if _, err := (Engine{}).Run(context.Background(), request(project(t, "pom.xml"), exec, tc.files...)); err != nil {
			t.Fatal(err)
		}
		if got := enginetest.Arg(exec.Last(t).Args, "-pl"); got != tc.pl {
			t.Errorf("%s: -pl %q, want %q", name, got, tc.pl)
		}
	}
}

func TestExplainNoTestsFoundNeedsJUnit(t *testing.T) {
	f := explain("pit", build{tool: "maven"}, engine.Command{Name: "mvn"}, "No tests found for the selected classes")
	if f.Reason != "the maven build running PIT failed" {
		t.Errorf("reason = %q", f.Reason)
	}
	f = explain("pit", build{tool: "maven"}, engine.Command{Name: "mvn"}, "No tests found ... junit")
	if f.Reason != "PIT found no test framework support" {
		t.Errorf("reason = %q", f.Reason)
	}
}

func TestParseFallbacks(t *testing.T) {
	data := `<mutations>
<mutation status='KILLED'><sourceFile>Main.java</sourceFile><mutatedClass>Main</mutatedClass><mutatedMethod>run</mutatedMethod><lineNumber>3</lineNumber><mutator>org.pitest.X</mutator><killingTest>works(MainTest)</killingTest><description>d</description></mutation>
<mutation status='SURVIVED'><sourceFile>Main.java</sourceFile><mutatedClass>Main</mutatedClass><mutatedMethod>run</mutatedMethod><lineNumber>4</lineNumber><mutator>org.pitest.Y</mutator><succeedingTests>a(MainTest)|b(MainTest)</succeedingTests><description>d</description></mutation>
</mutations>`
	var seen []string
	ms, err := Parse([]byte(data), func(p string) string { seen = append(seen, p); return "src/main/java/" + p })
	if err != nil || len(ms) != 2 {
		t.Fatalf("Parse = %v, %v", ms, err)
	}
	if seen[0] != "Main.java" {
		t.Errorf("default-package path = %q", seen[0])
	}
	if !reflect.DeepEqual(ms[0].KilledBy, []string{"MainTest.works()"}) || !reflect.DeepEqual(ms[0].CoveredBy, []string{"MainTest.works()"}) {
		t.Errorf("killed by %v, covered by %v", ms[0].KilledBy, ms[0].CoveredBy)
	}
	if !reflect.DeepEqual(ms[1].CoveredBy, []string{"MainTest.a()", "MainTest.b()"}) || ms[1].Function != "Main.run" {
		t.Errorf("covered by %v, function %q", ms[1].CoveredBy, ms[1].Function)
	}
}

func TestIndexAndTestGlobsSkipNoise(t *testing.T) {
	root := t.TempDir()
	enginetest.WriteFile(t, filepath.Join(root, "build/src/main/java/a/A.java"), nil)
	enginetest.WriteFile(t, filepath.Join(root, "node_modules/x/src/main/java/a/A.java"), nil)
	enginetest.WriteFile(t, filepath.Join(root, "lib/src/main/java/a/A.java"), nil)
	if got := indexSources(root); !reflect.DeepEqual(got, map[string]string{"a/A.java": "lib/src/main/java/a/A.java"}) {
		t.Errorf("indexSources = %v", got)
	}
	enginetest.WriteFile(t, filepath.Join(root, "src/test/java/a/ATest.java"), nil)
	enginetest.WriteFile(t, filepath.Join(root, "src/test/java/fixtures/data.json"), nil)
	if got := testGlobs(root); !reflect.DeepEqual(got, []string{"a.*"}) {
		t.Errorf("testGlobs = %v", got)
	}
}

func TestNeedsJUnit5Plugin(t *testing.T) {
	for name, tc := range map[string]struct {
		poms map[string]string
		want bool
	}{
		"junit 5, no plugin":   {map[string]string{"pom.xml": "<artifactId>junit-jupiter</artifactId>"}, true},
		"bom in a module":      {map[string]string{"pom.xml": "<modules/>", "core/pom.xml": "<artifactId>junit-bom</artifactId>"}, true},
		"plugin configured":    {map[string]string{"pom.xml": "junit-jupiter pitest-junit5-plugin"}, false},
		"junit 4":              {map[string]string{"pom.xml": "<artifactId>junit</artifactId>"}, false},
		"ignored build output": {map[string]string{"pom.xml": "x", "target/pom.xml": "junit-jupiter"}, false},
		"only poms are read":   {map[string]string{"pom.xml": "x", "README.md": "junit-jupiter"}, false},
	} {
		root := t.TempDir()
		for p, c := range tc.poms {
			enginetest.WriteFile(t, filepath.Join(root, p), []byte(c))
		}
		if got := needsJUnit5Plugin(root); got != tc.want {
			t.Errorf("%s: needsJUnit5Plugin = %v", name, got)
		}
	}
}

func TestMavenAddsJUnit5Plugin(t *testing.T) {
	root := project(t)
	enginetest.WriteFile(t, filepath.Join(root, "pom.xml"), []byte("<artifactId>junit-jupiter</artifactId>"))
	exec := &enginetest.Exec{Paths: map[string]string{"mvn": "mvn"}}
	exec.Handler = func(c engine.Command) (engine.Outcome, error) {
		if c.Args[2] == "dependency:copy" {
			enginetest.WriteFile(t, filepath.Join(enginetest.Arg(c.Args, "-DoutputDirectory"), "pitest-junit5-plugin-"+JUnit5PluginVersion+".jar"), nil)
		}
		return engine.Outcome{}, nil
	}
	req := request(root, exec, "src/main/java/A.java")
	req.WorkDir = t.TempDir()
	if _, err := (Engine{}).Run(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	fetch, pit := exec.Calls[0], exec.Calls[1]
	if enginetest.Arg(fetch.Args, "-Dartifact") != "org.pitest:pitest-junit5-plugin:"+JUnit5PluginVersion || fetch.Dir != req.WorkDir {
		t.Errorf("fetch = %+v", fetch)
	}
	if got := enginetest.Arg(pit.Args, "-DadditionalClasspathElements"); got != filepath.Join(req.WorkDir, "pitest-junit5-plugin-"+JUnit5PluginVersion+".jar") {
		t.Errorf("additionalClasspathElements = %q", got)
	}
}

func TestMavenJUnit5PluginDownloadFails(t *testing.T) {
	root := project(t)
	enginetest.WriteFile(t, filepath.Join(root, "pom.xml"), []byte("junit-jupiter"))
	for name, handler := range map[string]func(engine.Command) (engine.Outcome, error){
		"exit 1": func(engine.Command) (engine.Outcome, error) {
			return engine.Outcome{ExitCode: 1, Output: "offline"}, nil
		},
		"no jar":     func(engine.Command) (engine.Outcome, error) { return engine.Outcome{}, nil },
		"cant start": func(engine.Command) (engine.Outcome, error) { return engine.Outcome{}, errors.New("boom") },
	} {
		exec := &enginetest.Exec{Paths: map[string]string{"mvn": "mvn"}, Handler: handler}
		req := request(root, exec, "src/main/java/A.java")
		req.WorkDir = t.TempDir()
		_, err := Engine{}.Run(context.Background(), req)
		if err == nil || len(exec.Calls) != 1 {
			t.Errorf("%s: err %v after %d commands", name, err, len(exec.Calls))
		}
	}
}

func TestGradleInitAppliesPluginAndJUnit5(t *testing.T) {
	script := gradleInit([]string{"a.B*"}, []string{"a.*"}, []string{"skip", "lambda$skip$*"})
	for _, want := range []string{
		"classpath 'info.solidsoft.gradle.pitest:gradle-pitest-plugin:" + GradlePluginVersion + "'",
		"apply plugin: info.solidsoft.gradle.pitest.PitestPlugin",
		"junit5PluginVersion = '" + JUnit5PluginVersion + "'",
		"targetTests = ['a.*']",
		"excludedMethods = ['skip', 'lambda$skip$*']",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("init script lacks %q", want)
		}
	}
}

func TestExplainMissingTestPlugin(t *testing.T) {
	f := explain("pit", build{tool: "maven"}, engine.Command{}, "Please check you have correctly installed the pitest plugin for your project's test library")
	if f.Reason != "PIT found no test framework support" {
		t.Errorf("reason = %q", f.Reason)
	}
}

func TestExplainNamesTestsFailingUnderPIT(t *testing.T) {
	out := "PIT >> SEVERE : Description [testClass=org.example.SystemTest, name=[engine:junit-jupiter]/[method:headless()]] did not pass without mutation.\n" +
		"PIT >> SEVERE : Description [testClass=org.example.SystemTest, name=[method:other()]] did not pass without mutation.\n" +
		"PIT >> SEVERE : Description [testClass=org.example.Other$Inner, name=[method:x()]] did not pass without mutation.\n"
	f := explain("pit", build{tool: "maven"}, engine.Command{Name: "mvn"}, out)
	if f.Reason != "some tests fail when PIT runs them, before any mutation: org.example.SystemTest, org.example.Other$Inner" {
		t.Errorf("reason = %q", f.Reason)
	}
	if f.Hint != "make those tests pass under PIT, or leave them out of the check with `--engine-arg pit=-DexcludedTestClasses=org.example.SystemTest,org.example.Other$Inner`" {
		t.Errorf("hint = %q", f.Hint)
	}
	f = explain("pit", build{tool: "maven"}, engine.Command{Name: "mvn"}, "Tests did not pass without mutation.")
	if f.Reason != "some tests fail when PIT runs them, before any mutation" || f.Hint != "make those tests pass under PIT" {
		t.Errorf("without class names: %q / %q", f.Reason, f.Hint)
	}
}

func TestStaleClassesRebuildFromClean(t *testing.T) {
	root := project(t, "pom.xml", "src/test/java/com/example/pricing/PriceCalculatorTest.java")
	report := enginetest.ReadFile(t, "testdata/mutations.xml")
	stale := "java.lang.IncompatibleClassChangeError: a.FooTest and a.FooTest$Inner disagree on InnerClasses attribute"
	exec := &enginetest.Exec{Paths: map[string]string{"mvn": "/usr/bin/mvn"}}
	exec.Handler = func(c engine.Command) (engine.Outcome, error) {
		if len(exec.Calls) == 1 {
			return engine.Outcome{ExitCode: 1, Output: stale}, nil
		}
		enginetest.WriteFile(t, filepath.Join(c.Dir, "target/pit-reports/mutations.xml"), report)
		return engine.Outcome{}, nil
	}
	var notes []string
	req := request(root, exec, "src/main/java/com/example/pricing/PriceCalculator.java")
	req.Note = func(s string) { notes = append(notes, s) }
	ms, err := Engine{}.Run(context.Background(), req)
	if err != nil || len(ms) != 5 {
		t.Fatalf("got %d mutants, %v", len(ms), err)
	}
	if len(exec.Calls) != 2 {
		t.Fatalf("ran %d commands, want a retry", len(exec.Calls))
	}
	if got := exec.Calls[1].Args[:3]; strings.Join(got, " ") != "-B clean test-compile" {
		t.Errorf("retry args start %v", got)
	}
	if strings.Contains(strings.Join(exec.Calls[0].Args, " "), "clean") {
		t.Error("the first run should not clean")
	}
	if len(notes) != 1 || !strings.Contains(notes[0], "deleted the build output (target/)") || !strings.Contains(notes[0], "`mvn clean`") {
		t.Errorf("notes: %q", notes)
	}
	if n := (build{tool: "gradle"}).cleanNote(); !strings.Contains(n, "(build/)") || !strings.Contains(n, "`gradle clean`") {
		t.Errorf("gradle note: %q", n)
	}

	// Still stale after the clean build: one retry only, then a clear failure.
	exec = &enginetest.Exec{Paths: map[string]string{"mvn": "/usr/bin/mvn"}, Handler: func(engine.Command) (engine.Outcome, error) {
		return engine.Outcome{ExitCode: 1, Output: "java.lang.NoSuchMethodError: a.B.c()"}, nil
	}}
	_, err = Engine{}.Run(context.Background(), request(root, exec, "src/main/java/com/example/pricing/PriceCalculator.java"))
	var f *engine.Failure
	if !errors.As(err, &f) || !strings.Contains(f.Reason, "even after a clean build") || len(exec.Calls) != 2 {
		t.Errorf("after a clean retry: %v, %d calls", err, len(exec.Calls))
	}

	// PIT's coverage process dying is retried too, and explained if it persists.
	exec = &enginetest.Exec{Paths: map[string]string{"mvn": "/usr/bin/mvn"}, Handler: func(engine.Command) (engine.Outcome, error) {
		return engine.Outcome{ExitCode: 1, Output: "Coverage generation minion exited abnormally! (UNKNOWN_ERROR)"}, nil
	}}
	_, err = Engine{}.Run(context.Background(), request(root, exec, "src/main/java/com/example/pricing/PriceCalculator.java"))
	if !errors.As(err, &f) || !strings.Contains(f.Hint, "-Dverbose=true") || len(exec.Calls) != 2 {
		t.Errorf("coverage process died: %v, %d calls", err, len(exec.Calls))
	}

	// Other failures are not retried.
	exec = &enginetest.Exec{Paths: map[string]string{"mvn": "/usr/bin/mvn"}, Handler: func(engine.Command) (engine.Outcome, error) {
		return engine.Outcome{ExitCode: 1, Output: "BUILD FAILURE"}, nil
	}}
	_, _ = Engine{}.Run(context.Background(), request(root, exec, "src/main/java/com/example/pricing/PriceCalculator.java"))
	if len(exec.Calls) != 1 {
		t.Errorf("an ordinary failure was retried %d times", len(exec.Calls)-1)
	}
}

func TestWithClean(t *testing.T) {
	gradle := engine.Command{Args: []string{"--init-script", "/w/pit.gradle", "--console=plain", ":app:pitest", "--offline"}}
	if got := strings.Join(build{tool: "gradle"}.withClean(gradle).Args, " "); got != "--init-script /w/pit.gradle --console=plain clean :app:pitest --offline" {
		t.Errorf("gradle: %s", got)
	}
	if strings.Join(gradle.Args, " ") != "--init-script /w/pit.gradle --console=plain :app:pitest --offline" {
		t.Error("withClean changed its input")
	}
	for args, want := range map[string]string{
		"test-compile x":          "clean test-compile x",
		"-B":                      "-B clean",
		"--init-script":           "--init-script clean",
		"-B -B goal":              "-B -B clean goal",
		"-B --init-script s goal": "-B --init-script s clean goal",
	} {
		got := strings.Join(build{}.withClean(engine.Command{Args: strings.Fields(args)}).Args, " ")
		if got != want {
			t.Errorf("withClean(%q) = %q, want %q", args, got, want)
		}
	}
	for _, out := range []string{"NoSuchFieldError: x", "AbstractMethodError", "IncompatibleClassChangeError", "Coverage generation minion exited abnormally! (UNKNOWN_ERROR)"} {
		if !staleClasses(out) {
			t.Errorf("%q not seen as stale classes", out)
		}
	}
	if staleClasses("Tests failed") {
		t.Error("an ordinary failure seen as stale classes")
	}
}
