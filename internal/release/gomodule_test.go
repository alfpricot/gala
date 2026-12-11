package release

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alfpricot/gala/internal/gittest"
)

// goModuleConfig is a cargo-style lockstep app (manager none, so no tool runs)
// that carries two nested Go modules.
const goModuleConfig = `kind = "app"
manager = "none"
publish = false
githubRelease = false
releaseBranches = ["main"]

[[goModule]]
path = "dataweave"

[[goModule]]
path = "raml"
`

// goModuleFixture commits the config and a go.mod in each module directory,
// with the module paths given, then one feature commit.
func goModuleFixture(t *testing.T, cfg string, modules map[string]string) (*gittest.Repo, string, func()) {
	t.Helper()
	r, bare, cleanup := fixture(t, cfg)
	for dir, mod := range modules {
		if err := r.WriteFile(filepath.Join(dir, "go.mod"), "module "+mod+"\n\ngo 1.26\n"); err != nil {
			cleanup()
			t.Fatal(err)
		}
	}
	if err := r.CommitAll("feat: add go bindings"); err != nil {
		cleanup()
		t.Fatal(err)
	}
	return r, bare, cleanup
}

func remoteTags(t *testing.T, r *gittest.Repo) string {
	t.Helper()
	out, err := r.Run("ls-remote", "--tags", "--refs", "origin")
	if err != nil {
		t.Fatal(err)
	}
	return out
}

var nestedModules = map[string]string{
	"dataweave": "example.com/grammars/dataweave",
	"raml":      "example.com/grammars/raml",
}

// TestGoModulesTaggedWithTheAppRelease: every declared module is tagged
// <dir>/v<version> at the release commit and pushed with the app's tag, and the
// outputs keep tag and version for the app while tags lists them all.
func TestGoModulesTaggedWithTheAppRelease(t *testing.T) {
	r, _, cleanup := goModuleFixture(t, goModuleConfig, nestedModules)
	defer cleanup()

	opts, out, _ := testOptions(r, nil)
	if err := Run(opts, ModePlan); err != nil {
		t.Fatal(err)
	}
	mustContain(t, out.String(), "go module tags: dataweave/v0.1.0, raml/v0.1.0", "the plan lists the module tags")

	opts, out, _ = testOptions(r, nil)
	if err := Run(opts, ModeDryRun); err != nil {
		t.Fatal(err)
	}
	mustContain(t, out.String(), "would tag     v0.1.0, dataweave/v0.1.0, raml/v0.1.0", "the dry run lists every tag")
	mustContain(t, out.String(), "+ 3 tags (atomic)", "the dry run counts every tag")
	if got := tags(t, r); got != "" {
		t.Fatalf("the dry run created tags: %q", got)
	}

	outputs := filepath.Join(t.TempDir(), "github_output")
	opts, out, warn := testOptions(r, nil)
	opts.GitHubOutput = outputs
	if err := Run(opts, ModeRelease); err != nil {
		t.Fatalf("release failed: %v\n%s", err, out.String())
	}
	if warn.String() != "" {
		t.Errorf("unexpected warnings: %s", warn.String())
	}

	head, err := r.HeadSHA()
	if err != nil {
		t.Fatal(err)
	}
	remote := remoteTags(t, r)
	for _, tag := range []string{"v0.1.0", "dataweave/v0.1.0", "raml/v0.1.0"} {
		at, err := r.Run("rev-list", "-n", "1", tag)
		if err != nil {
			t.Fatalf("tag %s missing: %v", tag, err)
		}
		if strings.TrimSpace(at) != head {
			t.Errorf("tag %s is at %s, want the release commit %s", tag, at, head)
		}
		mustContain(t, remote, "refs/tags/"+tag, "the remote tags")
	}
	info, err := r.Run("tag", "-l", "--format=%(objecttype) %(contents:subject)", "v0.1.0", "dataweave/v0.1.0")
	if err != nil {
		t.Fatal(err)
	}
	if lines := strings.Split(strings.TrimRight(info, "\n"), "\n"); len(lines) != 2 || lines[0] != lines[1] || lines[0] != "tag ## 0.1.0 (2026-10-27)" {
		t.Errorf("a module tag must be annotated with the release header like the app's tag: %q", info)
	}

	data, err := os.ReadFile(outputs)
	if err != nil {
		t.Fatal(err)
	}
	want := "released=true\ntag=v0.1.0\nversion=0.1.0\ntags<<GALA_TAGS\nv0.1.0\ndataweave/v0.1.0\nraml/v0.1.0\nGALA_TAGS\n"
	if string(data) != want {
		t.Errorf("outputs = %q, want %q", data, want)
	}

	// A resume on the release commit confirms and reports the module tags too.
	outputs = filepath.Join(t.TempDir(), "github_output")
	opts, out, _ = testOptions(r, nil)
	opts.GitHubOutput = outputs
	if err := Run(opts, ModeResume); err != nil {
		t.Fatalf("resume failed: %v", err)
	}
	mustContain(t, out.String(), "resume  v0.1.0, dataweave/v0.1.0, raml/v0.1.0", "resume names every tag")
	data, err = os.ReadFile(outputs)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != want {
		t.Errorf("resume outputs = %q, want %q", data, want)
	}
}

// TestGoModuleTagNames covers the root module (no second tag when the app's
// tag already is v<version>, a plain v tag otherwise) and a major-version
// directory, which is dropped from the tag name.
func TestGoModuleTagNames(t *testing.T) {
	t.Run("root module under a v prefix adds nothing", func(t *testing.T) {
		cfg := strings.Replace(goModuleConfig, `path = "raml"`, `path = "."`, 1)
		r, _, cleanup := goModuleFixture(t, cfg, map[string]string{
			"dataweave": "example.com/grammars/dataweave", ".": "example.com/grammars",
		})
		defer cleanup()
		opts, out, _ := testOptions(r, nil)
		if err := Run(opts, ModeRelease); err != nil {
			t.Fatalf("release failed: %v\n%s", err, out.String())
		}
		if got := tags(t, r); got != "dataweave/v0.1.0\nv0.1.0" {
			t.Errorf("tags = %q", got)
		}
	})

	t.Run("root module under another prefix gets its own v tag", func(t *testing.T) {
		cfg := strings.Replace(goModuleConfig, `releaseBranches = ["main"]`, `releaseBranches = ["main"]`+"\n"+`tagPrefix = "rel-"`, 1)
		cfg = strings.Replace(cfg, `path = "raml"`, `path = "."`, 1)
		r, _, cleanup := goModuleFixture(t, cfg, map[string]string{
			"dataweave": "example.com/grammars/dataweave", ".": "example.com/grammars",
		})
		defer cleanup()
		opts, out, _ := testOptions(r, nil)
		if err := Run(opts, ModeRelease); err != nil {
			t.Fatalf("release failed: %v\n%s", err, out.String())
		}
		if got := tags(t, r); got != "dataweave/v0.1.0\nrel-0.1.0\nv0.1.0" {
			t.Errorf("tags = %q", got)
		}
	})

	t.Run("major-version directory", func(t *testing.T) {
		cfg := strings.Replace(goModuleConfig, `path = "raml"`, `path = "raml/v2"`, 1)
		r, _, cleanup := goModuleFixture(t, cfg, map[string]string{
			"dataweave": "example.com/grammars/dataweave", "raml/v2": "example.com/grammars/raml/v2",
		})
		defer cleanup()
		opts, out, _ := testOptions(r, nil)
		if err := Run(opts, ModePlan); err != nil {
			t.Fatal(err)
		}
		mustContain(t, out.String(), "go module tags: dataweave/v0.1.0, raml/v0.1.0", "the /v2 directory is not in the tag")
	})
}

// TestGoModuleMajorVersionCheck: a release that reaches major 2 fails at plan
// time while a declared module's path lacks /v2, and passes once it has it. An
// undeclared root go.mod only warns.
func TestGoModuleMajorVersionCheck(t *testing.T) {
	breakAt1 := func(t *testing.T, r *gittest.Repo) {
		t.Helper()
		if err := r.Tag("v1.0.0"); err != nil {
			t.Fatal(err)
		}
		if err := r.CommitFile("api.txt", "new\n", "feat!: drop the old node names"); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("declared module without /v2", func(t *testing.T) {
		r, _, cleanup := goModuleFixture(t, goModuleConfig, nestedModules)
		defer cleanup()
		breakAt1(t, r)
		opts, _, _ := testOptions(r, nil)
		err := Run(opts, ModePlan)
		if err == nil {
			t.Fatal("a module path without /v2 must fail the plan for 2.0.0")
		}
		mustContain(t, err.Error(), `goModule "dataweave"`, "the error names the module")
		mustContain(t, err.Error(), "/v2", "the error names the suffix")
	})

	t.Run("declared modules with /v2", func(t *testing.T) {
		r, _, cleanup := goModuleFixture(t, goModuleConfig, map[string]string{
			"dataweave": "example.com/grammars/dataweave/v2", "raml": "example.com/grammars/raml/v2",
		})
		defer cleanup()
		breakAt1(t, r)
		opts, out, _ := testOptions(r, nil)
		if err := Run(opts, ModeRelease); err != nil {
			t.Fatalf("release failed: %v\n%s", err, out.String())
		}
		mustContain(t, tags(t, r), "dataweave/v2.0.0", "the module tag")
		mustContain(t, tags(t, r), "raml/v2.0.0", "the module tag")
	})

	t.Run("undeclared root go.mod warns", func(t *testing.T) {
		cfg := strings.SplitN(goModuleConfig, "\n[[goModule]]", 2)[0]
		r, _, cleanup := goModuleFixture(t, cfg, map[string]string{".": "example.com/grammars"})
		defer cleanup()
		breakAt1(t, r)
		opts, _, warn := testOptions(r, nil)
		if err := Run(opts, ModePlan); err != nil {
			t.Fatalf("an undeclared root go.mod must not fail the plan: %v", err)
		}
		mustContain(t, warn.String(), "not a declared [[goModule]]", "the warning")
		mustContain(t, warn.String(), `path = "."`, "the warning names the opt-in")
	})

	t.Run("declared root go.mod fails", func(t *testing.T) {
		cfg := strings.SplitN(goModuleConfig, "\n[[goModule]]", 2)[0] + "\n[[goModule]]\npath = \".\"\n"
		r, _, cleanup := goModuleFixture(t, cfg, map[string]string{".": "example.com/grammars"})
		defer cleanup()
		breakAt1(t, r)
		opts, _, _ := testOptions(r, nil)
		err := Run(opts, ModePlan)
		if err == nil {
			t.Fatal("a declared root module without /v2 must fail the plan")
		}
		mustContain(t, err.Error(), `goModule "."`, "the error names the module")
	})

	t.Run("undeclared root go.mod with another tagPrefix says nothing", func(t *testing.T) {
		cfg := strings.SplitN(goModuleConfig, "\n[[goModule]]", 2)[0] + "tagPrefix = \"app-v\"\n"
		r, _, cleanup := goModuleFixture(t, cfg, map[string]string{".": "example.com/grammars"})
		defer cleanup()
		if err := r.Tag("app-v1.0.0"); err != nil {
			t.Fatal(err)
		}
		if err := r.CommitFile("api.txt", "new\n", "feat!: drop the old node names"); err != nil {
			t.Fatal(err)
		}
		opts, out, warn := testOptions(r, nil)
		if err := Run(opts, ModePlan); err != nil {
			t.Fatal(err)
		}
		mustContain(t, out.String(), "app-v2.0.0", "the plan reaches 2.0.0")
		if warn.String() != "" {
			t.Errorf("Go never reads an app-v tag, so there is nothing to warn about: %s", warn.String())
		}
	})

	t.Run("undeclared root go.mod under 2.0 says nothing", func(t *testing.T) {
		cfg := strings.SplitN(goModuleConfig, "\n[[goModule]]", 2)[0]
		r, _, cleanup := goModuleFixture(t, cfg, map[string]string{".": "example.com/grammars"})
		defer cleanup()
		opts, _, warn := testOptions(r, nil)
		if err := Run(opts, ModePlan); err != nil {
			t.Fatal(err)
		}
		if warn.String() != "" {
			t.Errorf("unexpected warning: %s", warn.String())
		}
	})
}

// TestGoModuleBehindAnExistingTag: a module whose reachable tags already go
// past the next version still gets its tag, with a warning that @latest stays
// on the higher one.
func TestGoModuleBehindAnExistingTag(t *testing.T) {
	r, _, cleanup := goModuleFixture(t, goModuleConfig, nestedModules)
	defer cleanup()
	if err := r.Tag("dataweave/v1.5.0"); err != nil {
		t.Fatal(err)
	}
	opts, out, warn := testOptions(r, nil)
	if err := Run(opts, ModePlan); err != nil {
		t.Fatal(err)
	}
	mustContain(t, out.String(), "go module tags: dataweave/v0.1.0, raml/v0.1.0", "the plan still lists the tag")
	mustContain(t, warn.String(), `goModule "dataweave" already has the tag dataweave/v1.5.0`, "the warning")
	if strings.Contains(warn.String(), `goModule "raml"`) {
		t.Errorf("raml has no higher tag: %s", warn.String())
	}
}

// TestGoModuleTagAlreadyExists: a module tag that already exists stops the
// release before anything is written, like the app's own tag would.
func TestGoModuleTagAlreadyExists(t *testing.T) {
	r, _, cleanup := goModuleFixture(t, goModuleConfig, nestedModules)
	defer cleanup()
	if err := r.Tag("raml/v0.1.0"); err != nil {
		t.Fatal(err)
	}
	before, err := r.HeadSHA()
	if err != nil {
		t.Fatal(err)
	}
	opts, _, _ := testOptions(r, nil)
	err = Run(opts, ModeRelease)
	if err == nil {
		t.Fatal("an existing module tag must stop the release")
	}
	mustContain(t, err.Error(), "go module tag raml/v0.1.0 already exists locally", "the error names the tag")
	if strings.Contains(err.Error(), "not reachable") {
		t.Errorf("a module tag at HEAD must not be called unreachable: %v", err)
	}
	if after, _ := r.HeadSHA(); after != before {
		t.Error("the release committed before refusing")
	}
}

// TestResumeChecksGoModuleTags: resume refuses a module tag that never reached
// the remote, and warns about a declared module with no tag at HEAD.
func TestResumeChecksGoModuleTags(t *testing.T) {
	r, _, cleanup := goModuleFixture(t, goModuleConfig, nestedModules)
	defer cleanup()
	opts, out, _ := testOptions(r, nil)
	if err := Run(opts, ModeRelease); err != nil {
		t.Fatalf("release failed: %v\n%s", err, out.String())
	}

	// A config outside the checkout declares a module the release never tagged.
	extra := filepath.Join(t.TempDir(), "gala.toml")
	if err := os.WriteFile(extra, []byte(goModuleConfig+"\n[[goModule]]\npath = \"dataweave/bindings\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Its go.mod is untracked and excluded, so the tree stays clean.
	if err := os.WriteFile(filepath.Join(r.Dir, ".git", "info", "exclude"), []byte("dataweave/bindings/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := r.WriteFile("dataweave/bindings/go.mod", "module example.com/grammars/dataweave/bindings\n"); err != nil {
		t.Fatal(err)
	}
	opts, out, warn := testOptions(r, nil)
	opts.ConfigPath = extra
	if err := Run(opts, ModeResume); err != nil {
		t.Fatalf("resume failed: %v\n%s", err, out.String())
	}
	mustContain(t, warn.String(), `goModule "dataweave/bindings" has no tag dataweave/bindings/v0.1.0 at HEAD`, "the warning")

	if _, err := r.Run("push", "origin", "--delete", "raml/v0.1.0"); err != nil {
		t.Fatal(err)
	}
	opts, _, _ = testOptions(r, nil)
	err := Run(opts, ModeResume)
	if err == nil {
		t.Fatal("a module tag missing on the remote must stop the resume")
	}
	mustContain(t, err.Error(), "tag raml/v0.1.0 is not on remote", "the error names the tag")
}
