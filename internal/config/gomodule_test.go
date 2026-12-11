package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGoModules(t *testing.T) {
	const app = "kind = \"app\"\nmanager = \"cargo\"\n"

	cfg, err := load(t, app+"[[goModule]]\npath = \"./dataweave/\"\n\n[[goModule]]\npath = \".\"\n")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(cfg.GoModules, ","); got != "dataweave,." {
		t.Errorf("GoModules = %q, want cleaned paths in declaration order", got)
	}

	for name, c := range map[string]struct{ content, want string }{
		"monorepo": {
			"kind = \"monorepo\"\nmanager = \"go\"\n[[package]]\npath = \"a\"\n[[goModule]]\npath = \"b\"\n",
			"only valid for kind = \"app\"",
		},
		"missing path":   {app + "[[goModule]]\n", "missing the required key \"path\""},
		"outside":        {app + "[[goModule]]\npath = \"../x\"\n", "inside the repository"},
		"absolute":       {app + "[[goModule]]\npath = \"/x\"\n", "inside the repository"},
		"duplicate":      {app + "[[goModule]]\npath = \"a\"\n[[goModule]]\npath = \"a/\"\n", "duplicate goModule path \"a\""},
		"same tag names": {app + "[[goModule]]\npath = \"a\"\n[[goModule]]\npath = \"a/v2\"\n", "would both be tagged a/vX.Y.Z"},
		"unknown key":    {app + "[[goModule]]\npath = \"a\"\nprefix = \"x\"\n", "unknown key"},
	} {
		if _, err := load(t, c.content); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", name, err, c.want)
		}
	}
}

func TestValidateGoModules(t *testing.T) {
	cfg, err := load(t, "kind = \"app\"\nmanager = \"cargo\"\n[[goModule]]\npath = \"dataweave\"\n")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "dataweave"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Validate(root); err == nil || !strings.Contains(err.Error(), `goModule path "dataweave" has no go.mod`) {
		t.Errorf("a module directory without go.mod: err = %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "dataweave", "go.mod"), []byte("module x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Validate(root); err != nil {
		t.Errorf("a module directory with go.mod: %v", err)
	}
}

func TestGoTagPrefix(t *testing.T) {
	for dir, want := range map[string]string{
		".": "v", "v2": "v", "dataweave": "dataweave/v", "raml/v2": "raml/v", "a/b/v10": "a/b/v", "a/v1": "a/v1/v",
	} {
		if got := GoTagPrefix(dir); got != want {
			t.Errorf("GoTagPrefix(%q) = %q, want %q", dir, got, want)
		}
	}
}
