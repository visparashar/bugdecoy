package pit

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/visparashar/bugdecoy/internal/engine"
)

// build is the build tool that runs PIT: Maven or Gradle.
type build struct {
	tool    string // "maven" or "gradle"
	wrapper string // "./mvnw", "./gradlew" or "" to use the tool from PATH
}

func detectBuild(root string) (build, error) {
	exists := func(name string) bool {
		_, err := os.Stat(filepath.Join(root, name))
		return err == nil
	}
	switch {
	case exists("pom.xml"):
		b := build{tool: "maven"}
		if exists("mvnw") {
			b.wrapper = "./mvnw"
		}
		return b, nil
	case exists("build.gradle") || exists("build.gradle.kts") || exists("settings.gradle") || exists("settings.gradle.kts"):
		b := build{tool: "gradle"}
		if exists("gradlew") {
			b.wrapper = "./gradlew"
		}
		return b, nil
	}
	return build{}, fmt.Errorf("no pom.xml or build.gradle at the project root; run from the root of a Maven or Gradle build")
}

func (b build) binary(req engine.Request) (string, error) {
	if b.wrapper != "" {
		return b.wrapper, nil
	}
	name := map[string]string{"maven": "mvn", "gradle": "gradle"}[b.tool]
	path, err := req.Exec.LookPath(name)
	if err != nil {
		return "", &engine.Failure{Engine: "pit", Reason: name + " was not found on PATH", Hint: "install " + b.tool + " or add its wrapper script"}
	}
	return path, nil
}

func (b build) reportPath(root, mod string) string {
	dir := filepath.Join(root, filepath.FromSlash(mod))
	if b.tool == "gradle" {
		return filepath.Join(dir, "build", "reports", "pitest", "mutations.xml")
	}
	return filepath.Join(dir, "target", "pit-reports", "mutations.xml")
}

// targets collects the class globs of the changed files and the test
// package globs of their modules.
func targets(root string, byModule map[string][]string) (classes, tests []string) {
	testSet := map[string]bool{}
	for _, mod := range engine.SortedKeys(byModule) {
		for _, f := range byModule[mod] {
			_, rel, _ := splitSource(f)
			classes = append(classes, ClassGlob(rel))
		}
		for _, g := range testGlobs(filepath.Join(root, filepath.FromSlash(mod))) {
			testSet[g] = true
		}
	}
	for g := range testSet {
		tests = append(tests, g)
	}
	sort.Strings(classes)
	sort.Strings(tests)
	if testSet["*"] {
		tests = []string{"*"}
	}
	return classes, collapse(tests)
}

func (b build) command(ctx context.Context, req engine.Request, byModule map[string][]string) (engine.Command, error) {
	bin, err := b.binary(req)
	if err != nil {
		return engine.Command{}, err
	}
	classes, tests := targets(req.Root, byModule)
	excluded := ExcludedMethods(req.Root, req.Scope, req.Files)
	modules := engine.SortedKeys(byModule)
	if b.tool == "gradle" {
		script := filepath.Join(req.WorkDir, "pit-init.gradle")
		if err := os.WriteFile(script, []byte(gradleInit(classes, tests, excluded)), 0o600); err != nil {
			return engine.Command{}, err
		}
		args := []string{"--init-script", script, "--console=plain"}
		for _, mod := range modules {
			args = append(args, gradleTask(mod))
		}
		args = append(args, req.Args...)
		return engine.Command{Dir: req.Root, Name: bin, Args: args}, nil
	}
	args := []string{"-B", "test-compile", "org.pitest:pitest-maven:mutationCoverage",
		"-DtargetClasses=" + strings.Join(classes, ","),
		"-DtargetTests=" + strings.Join(tests, ","),
		"-DoutputFormats=XML",
		"-DtimestampedReports=false",
		"-DfullMutationMatrix=true",
		"-DfailWhenNoMutations=false",
	}
	if len(excluded) > 0 {
		args = append(args, "-DexcludedMethods="+strings.Join(excluded, ","))
	}
	if needsJUnit5Plugin(req.Root) {
		jar, err := fetchJUnit5Plugin(ctx, req, bin)
		if err != nil {
			return engine.Command{}, err
		}
		args = append(args, "-DadditionalClasspathElements="+jar)
	}
	args = append(args, req.Args...)
	if len(modules) != 1 || modules[0] != "." {
		var pl []string
		for _, m := range modules {
			if m != "." {
				pl = append(pl, m)
			}
		}
		if len(pl) > 0 {
			args = append(args, "-pl", strings.Join(pl, ","), "-am")
		}
	}
	return engine.Command{Dir: req.Root, Name: bin, Args: args}, nil
}

// staleClasses reports whether a build failed because compiled classes left
// from an earlier build may no longer fit together, which happens after
// switching branches without a clean build. Without -Dverbose, PIT reports
// that case only as its coverage process dying, so that counts too: one
// rebuild from clean is cheap next to a run that cannot start.
func staleClasses(output string) bool {
	for _, s := range []string{
		"Coverage generation minion exited abnormally",
		"disagree on InnerClasses attribute",
		"IncompatibleClassChangeError",
		"NoSuchMethodError",
		"NoSuchFieldError",
		"AbstractMethodError",
	} {
		if strings.Contains(output, s) {
			return true
		}
	}
	return false
}

// cleanNote says what a clean rebuild does to the user's project.
func (b build) cleanNote() string {
	dir, tool := "target/", "mvn"
	if b.tool == "gradle" {
		dir, tool = "build/", "gradle"
	}
	return fmt.Sprintf("PIT stopped before testing, which usually means classes compiled on another branch are still in the build output, so the build was run once more from clean. This deleted the build output (%s) of the project, as `%s clean` does; your next build recreates it.", dir, tool)
}

// withClean returns cmd with the build's clean step added in front of the
// first goal or task, after the options that come before it.
func (b build) withClean(cmd engine.Command) engine.Command {
	at := 0
options:
	for at < len(cmd.Args) {
		switch cmd.Args[at] {
		case "-B", "--console=plain":
			at++
		case "--init-script":
			at = min(at+2, len(cmd.Args))
		default:
			break options
		}
	}
	var with []string
	with = append(with, cmd.Args[:at]...)
	with = append(with, "clean")
	with = append(with, cmd.Args[at:]...)
	cmd.Args = with
	return cmd
}

// JUnit5PluginVersion is the pitest-junit5-plugin the adapter adds when a
// Maven build uses JUnit 5 without configuring the plugin itself.
const JUnit5PluginVersion = "1.2.3"

// needsJUnit5Plugin reports whether the Maven build uses JUnit 5 but does not
// give PIT the JUnit 5 plugin. Most real projects are in this state, and PIT
// then runs no tests at all.
func needsJUnit5Plugin(root string) bool {
	var poms strings.Builder
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // an unreadable entry is skipped, not fatal
		}
		if d.IsDir() && (d.Name() == ".git" || d.Name() == "target" || d.Name() == "node_modules") {
			return filepath.SkipDir
		}
		if !d.IsDir() && d.Name() == "pom.xml" {
			if data, err := os.ReadFile(p); err == nil {
				poms.Write(data)
			}
		}
		return nil
	})
	text := poms.String()
	return !strings.Contains(text, "pitest-junit5-plugin") &&
		(strings.Contains(text, "junit-jupiter") || strings.Contains(text, "junit-bom"))
}

// fetchJUnit5Plugin downloads the plugin jar into the work directory with
// Maven itself, so it comes from the same repositories and proxy settings,
// and the user's pom stays untouched.
func fetchJUnit5Plugin(ctx context.Context, req engine.Request, mvn string) (string, error) {
	cmd := engine.Command{Dir: req.WorkDir, Name: mvn, Args: []string{"-B", "-q", "dependency:copy",
		"-Dartifact=org.pitest:pitest-junit5-plugin:" + JUnit5PluginVersion, "-DoutputDirectory=" + req.WorkDir}}
	res, err := req.Exec.Run(ctx, cmd, req.Log)
	if err != nil {
		return "", err
	}
	jar := filepath.Join(req.WorkDir, "pitest-junit5-plugin-"+JUnit5PluginVersion+".jar")
	if _, statErr := os.Stat(jar); res.ExitCode != 0 || statErr != nil {
		return "", &engine.Failure{Engine: "pit", Reason: "could not download pitest-junit5-plugin " + JUnit5PluginVersion,
			Hint: "add org.pitest:pitest-junit5-plugin as a dependency of pitest-maven in your pom instead",
			Log:  engine.Tail(res.Output, 20)}
	}
	return jar, nil
}

// gradleTask maps a module directory to its pitest task path, assuming the
// default layout in which project paths follow directories.
func gradleTask(mod string) string {
	if mod == "." {
		return "pitest"
	}
	return ":" + strings.ReplaceAll(mod, "/", ":") + ":pitest"
}

// GradlePluginVersion is the gradle-pitest-plugin applied to projects that
// do not apply it themselves.
const GradlePluginVersion = "1.19.0"

// gradleInit configures every project that applies the pitest plugin,
// without editing the user's build files.
func gradleInit(classes, tests, excludedMethods []string) string {
	quote := func(list []string) string {
		q := make([]string, len(list))
		for i, s := range list {
			q[i] = "'" + strings.ReplaceAll(s, "'", `\'`) + "'"
		}
		return "[" + strings.Join(q, ", ") + "]"
	}
	excludedLine := ""
	if len(excludedMethods) > 0 {
		excludedLine = "\n            excludedMethods = " + quote(excludedMethods)
	}
	return fmt.Sprintf(`// Written for one mutation run; the build files stay untouched.
// It applies the PIT plugin to Java projects that do not use it yet, and
// scopes it to the changed classes and methods.
initscript {
    repositories {
        gradlePluginPortal()
    }
    dependencies {
        classpath 'info.solidsoft.gradle.pitest:gradle-pitest-plugin:%s'
    }
}

allprojects {
    pluginManager.withPlugin('java') {
        if (!pluginManager.hasPlugin('info.solidsoft.pitest')) {
            apply plugin: info.solidsoft.gradle.pitest.PitestPlugin
        }
    }
    plugins.withId('info.solidsoft.pitest') {
        pitest {
            targetClasses = %s
            targetTests = %s
            outputFormats = ['XML']
            timestampedReports = false
            failWhenNoMutations = false
            fullMutationMatrix = true%s
            if (!junit5PluginVersion.isPresent()) {
                junit5PluginVersion = '%s'
            }
        }
    }
}
`, GradlePluginVersion, quote(classes), quote(tests), excludedLine, JUnit5PluginVersion)
}

// explain turns a failed build into a Failure with the most likely cause.
func explain(name string, b build, cmd engine.Command, output string) *engine.Failure {
	f := &engine.Failure{Engine: name, Reason: "the " + b.tool + " build running PIT failed", Log: engine.Tail(output, 40)}
	switch {
	case strings.Contains(output, "Task 'pitest' not found") || strings.Contains(output, "task 'pitest' not found"):
		f.Reason = "the Gradle build does not apply the PIT plugin"
		f.Hint = "add `id 'info.solidsoft.pitest' version '1.19.0'` to the plugins block, and `pitest { junit5PluginVersion = '1.2.3' }` for JUnit 5"
	case strings.Contains(output, "No test library found") || strings.Contains(output, "installed the pitest plugin") ||
		strings.Contains(output, "No tests found") && strings.Contains(output, "junit"):
		f.Reason = "PIT found no test framework support"
		f.Hint = "for JUnit 5, add org.pitest:pitest-junit5-plugin as a dependency of pitest-maven (or set junit5PluginVersion in Gradle)"
	case strings.Contains(output, "did not pass without mutation"):
		// The build's own tests passed, but some fail inside PIT, which runs
		// them in a different JVM (it sets java.awt.headless, for one).
		f.Reason = "some tests fail when PIT runs them, before any mutation"
		f.Hint = "make those tests pass under PIT"
		if classes := failingUnderPIT(output); len(classes) > 0 {
			f.Reason += ": " + strings.Join(classes, ", ")
			f.Hint += ", or leave them out of the check with " + "`--engine-arg pit=-DexcludedTestClasses=" + strings.Join(classes, ",") + "`"
		}
	case strings.Contains(output, "Coverage generation minion exited abnormally"):
		f.Reason = "PIT's test process stopped while measuring coverage, even after a clean build"
		f.Hint = "run again with `--engine-arg pit=-Dverbose=true` to see the error from PIT's test process; a test that ends the JVM or needs a setting the build gives it is the usual cause"
	case staleClasses(output):
		f.Reason = "compiled classes do not match each other, even after a clean build"
		f.Hint = "check that the project builds and its tests pass with a clean build of its own"
	case strings.Contains(output, "There are test failures"):
		f.Reason = "the tests fail without any mutation"
		f.Hint = "make the test suite pass first; mutation results are meaningless on a red build"
	default:
		f.Hint = "run `" + cmd.String() + "` to see the full error"
	}
	return f
}

var failingRe = regexp.MustCompile(`testClass=([\w.$]+), name=[^\n]*did not pass without mutation`)

// failingUnderPIT lists the test classes PIT reported as failing unmutated.
func failingUnderPIT(output string) []string {
	seen := map[string]bool{}
	var out []string
	for _, m := range failingRe.FindAllStringSubmatch(output, -1) {
		if !seen[m[1]] {
			seen[m[1]] = true
			out = append(out, m[1])
		}
	}
	return out
}
