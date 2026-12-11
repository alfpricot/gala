package release

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/alfpricot/gala/internal/config"
	"github.com/alfpricot/gala/internal/manager"
	"github.com/alfpricot/gala/internal/semver"
)

// checkVersionFiles is the plan-time agreement check: every version file of a
// package must already record the version its manifest (or, for go, its tag)
// does, or the release would tag one version and publish metadata saying
// another. manifests maps every package's manifest path to its package name.
func (e *Engine) checkVersionFiles(s spec, current semver.Version, manifests map[string]string) error {
	manifest := s.mgr.Manifest(s.absDir, e.root)
	for _, vf := range s.files {
		if vf.Path == manifest {
			return fmt.Errorf("%s: versionFile %q is the %s manifest, which gala already writes — remove it",
				e.cfg.Source, vf.Path, s.mgr.Name())
		}
		if owner, ok := manifests[vf.Path]; ok {
			return fmt.Errorf("%s: package %q lists versionFile %q, which is the manifest of package %q — "+
				"a file can carry only one version, so remove it from one of them",
				e.cfg.Source, s.name, vf.Path, owner)
		}
		v, err := manager.ReadVersionFile(e.root, vf)
		if err != nil {
			return fmt.Errorf("package %q: versionFile %w", s.name, err)
		}
		if semver.Compare(v, current) != 0 {
			source := "the package's current version"
			if manifest != "" {
				source = manifest
			}
			return fmt.Errorf("package %q: versionFile %s records %s (%s), but %s is at %s — "+
				"set it to %s by hand before releasing, so the release does not publish mismatched metadata",
				s.name, vf.Path, v, manager.Address(vf), source, current, current)
		}
	}
	return nil
}

// scope is one place hook commands run: the repository root (the top-level
// hooks) or a released package's directory (its own hooks).
type scope struct {
	dir   string
	hooks config.Hooks
	env   []string
}

// scopes lists the hook scopes for a release, packages first in declaration
// order and the repository last, so a top-level command sees every package's
// output.
func (e *Engine) scopes(due []*PackagePlan) []scope {
	var out []scope
	for _, pkg := range due {
		if len(pkg.Hooks.PreRelease)+len(pkg.Hooks.PostBump) > 0 {
			out = append(out, scope{dir: pkg.AbsDir, hooks: pkg.Hooks, env: hookEnv(due, pkg)})
		}
	}
	var single *PackagePlan
	if len(due) == 1 {
		single = due[0]
	}
	return append(out, scope{dir: e.root, hooks: e.cfg.Hooks, env: hookEnv(due, single)})
}

// hookEnv is what a hook command learns about the release: GALA_TAGS always,
// and the package's name, versions, and tag when the scope is one package.
func hookEnv(due []*PackagePlan, pkg *PackagePlan) []string {
	tags := make([]string, 0, len(due))
	for _, p := range due {
		tags = append(tags, p.NextTag)
	}
	env := []string{"GALA_TAGS=" + strings.Join(tags, " ")}
	if pkg != nil {
		env = append(env,
			"GALA_PACKAGE="+pkg.Name,
			"GALA_VERSION="+pkg.Next.String(),
			"GALA_PREVIOUS_VERSION="+pkg.Base.String(),
			"GALA_TAG="+pkg.NextTag,
		)
	}
	return env
}

// commands lists the scope's preRelease commands followed by its postBump
// commands, the order every check that covers all of a scope's commands uses.
func (s scope) commands() []config.Command {
	return slices.Concat(s.hooks.PreRelease, s.hooks.PostBump)
}

// program resolves a command's program the way it will run: a bare name is
// looked up on PATH (named is false), and a name with a path separator is
// joined to the scope's directory unless it is absolute (named is true).
func (s scope) program(cmd config.Command) (program string, named bool) {
	name := cmd.Argv[0]
	if !strings.ContainsAny(name, `/\`) {
		return name, false
	}
	if !filepath.IsAbs(name) {
		name = filepath.Join(s.dir, filepath.FromSlash(name))
	}
	return name, true
}

// allowedPostBump reports whether a changed path is one a postBump command of
// any scope may change.
func allowedPostBump(scopes []scope, p string) bool {
	for _, s := range scopes {
		if s.hooks.MatchesPostBumpPath(p) {
			return true
		}
	}
	return false
}

// hookTools lists the executables a release needs beyond the managers: each
// hook command's program and each version-file lockfile tool. A command named
// by path (./tools/gen.sh) is returned separately, resolved against the
// directory it runs from.
func (e *Engine) hookTools(due []*PackagePlan) (onPath []string, byPath []string) {
	for _, s := range e.scopes(due) {
		for _, cmd := range s.commands() {
			if name, named := s.program(cmd); named {
				byPath = append(byPath, name)
			} else {
				onPath = append(onPath, name)
			}
		}
	}
	for _, c := range manager.VersionFileLocks(e.root, dueVersionFiles(due)) {
		onPath = append(onPath, c.Name)
	}
	return onPath, byPath
}

// checkHookPaths resolves each path-named hook the way os/exec will at run
// time: on Windows that tries the PATHEXT extensions (./scripts/build finds
// build.cmd), and elsewhere it requires the executable bit.
func checkHookPaths(byPath []string) error {
	for _, p := range byPath {
		resolved, err := exec.LookPath(p)
		if err != nil {
			return fmt.Errorf("hook command %s was not found or is not executable: %w", p, err)
		}
		if err := startableOnWindows(runtime.GOOS, resolved, os.Getenv("PATHEXT")); err != nil {
			return err
		}
	}
	return nil
}

// startableOnWindows refuses a path-named hook whose extension Windows cannot
// start directly. LookPath accepts any existing file that has an extension,
// but CreateProcess runs only executables and batch files, so a ./gen.ps1 or
// ./gen.sh would pass the preflight and then fail after the version writes.
func startableOnWindows(goos, program, pathext string) error {
	if goos != "windows" {
		return nil
	}
	if pathext == "" {
		pathext = ".COM;.EXE;.BAT;.CMD"
	}
	ext := strings.ToLower(filepath.Ext(program))
	for _, e := range strings.Split(strings.ToLower(pathext), ";") {
		if e != "" && e == ext {
			return nil
		}
	}
	return fmt.Errorf("hook command %s cannot be started directly on Windows (%s is not in PATHEXT) — "+
		"name its interpreter as the program instead, such as `pwsh -File %s`",
		program, ext, filepath.ToSlash(program))
}

// checkBatchArgs refuses hook arguments that cmd.exe would interpret. On
// Windows a .cmd or .bat program (npm, npx, and pnpm are npm.cmd and the
// like) runs through cmd.exe, which expands %VAR% even inside quotes and
// treats & | < > ^ as operators, so the "nothing is expanded" promise only
// holds if such arguments never reach it.
func (e *Engine) checkBatchArgs(due []*PackagePlan) error {
	// Elsewhere a .cmd or .bat file is an ordinary executable that receives
	// its arguments unchanged.
	if runtime.GOOS != "windows" {
		return nil
	}
	for _, s := range e.scopes(due) {
		for _, cmd := range s.commands() {
			program, _ := s.program(cmd)
			resolved, err := exec.LookPath(program)
			if err != nil {
				continue // reported by the tool and path checks
			}
			if err := batchArgError(resolved, cmd.Argv[1:]); err != nil {
				return fmt.Errorf("hook command %q: %w", cmd.Line, err)
			}
		}
	}
	return nil
}

// batchUnsafe are the characters cmd.exe interprets in a batch file's
// arguments: % expands variables even inside quotes, a " breaks the quoting
// os/exec adds, and the rest are operators outside quotes.
const batchUnsafe = "%\"&|<>^\r\n"

// batchArgError reports an argument cmd.exe would interpret when program is a
// batch file; any other program receives its arguments unchanged.
func batchArgError(program string, args []string) error {
	switch strings.ToLower(filepath.Ext(program)) {
	case ".cmd", ".bat":
	default:
		return nil
	}
	for _, a := range args {
		if strings.ContainsAny(a, batchUnsafe) {
			return fmt.Errorf("argument %q would be interpreted by cmd.exe, because %s is a batch file — "+
				"move that argument into a package script (`npm run …`) or a checked-in script, or name an "+
				"interpreter that is an .exe as the program, such as `pwsh -File script.ps1`",
				a, filepath.Base(program))
		}
	}
	return nil
}

// dueVersionFiles collects every due package's extra version files.
func dueVersionFiles(due []*PackagePlan) []config.VersionFile {
	var out []config.VersionFile
	for _, pkg := range due {
		out = append(out, pkg.Files...)
	}
	return out
}

// runCommands runs one scope's commands in order and stops at the first
// failure. A runner that can stream (the production one) echoes each line into
// the transcript as the command prints it and enforces the configured
// timeout; any other runner returns the output when the command ends, and it
// is echoed then.
func (e *Engine) runCommands(key string, s scope, cmds []config.Command) error {
	for _, cmd := range cmds {
		where := e.where(s)
		e.note("%-7s %s%s", hookLabel(key), cmd.Line, where)
		var err error
		switch r := e.opts.Exec.(type) {
		case manager.HookRunner:
			out := &indentWriter{w: e.opts.out(), prefix: "          "}
			_, err = r.RunHook(manager.HookSpec{
				Dir: s.dir, Env: s.env, Name: cmd.Argv[0], Args: cmd.Argv[1:],
				Timeout: e.cfg.HookTimeout, Out: out,
			})
			out.Flush()
		default:
			var text string
			if r, ok := e.opts.Exec.(manager.EnvRunner); ok {
				text, err = r.RunEnv(s.dir, s.env, cmd.Argv[0], cmd.Argv[1:]...)
			} else {
				text, err = e.opts.Exec.Run(s.dir, cmd.Argv[0], cmd.Argv[1:]...)
			}
			if err == nil {
				for _, line := range strings.Split(strings.TrimRight(text, "\r\n"), "\n") {
					if strings.TrimSpace(line) != "" {
						e.note("        %s", strings.TrimRight(line, "\r"))
					}
				}
			}
		}
		if err != nil {
			return fmt.Errorf("%s command %q%s failed: %w", key, cmd.Line, where, err)
		}
	}
	return nil
}

// indentWriter indents every complete line it receives and skips blank ones,
// so a hook's output reads as part of the release transcript while it runs. A
// bare carriage return ends a line too, so a tool that redraws a progress bar
// shows each redraw as it is printed instead of one long line at exit.
type indentWriter struct {
	w      io.Writer
	prefix string
	buf    []byte
}

func (i *indentWriter) Write(p []byte) (int, error) {
	i.buf = append(i.buf, p...)
	for {
		nl := bytes.IndexAny(i.buf, "\r\n")
		if nl < 0 {
			return len(p), nil
		}
		i.line(string(i.buf[:nl]))
		i.buf = i.buf[nl+1:]
	}
}

// Flush writes a final line that had no newline.
func (i *indentWriter) Flush() {
	if len(i.buf) > 0 {
		i.line(string(i.buf))
		i.buf = nil
	}
}

func (i *indentWriter) line(l string) {
	l = strings.TrimRight(l, "\r")
	if strings.TrimSpace(l) == "" {
		return
	}
	_, _ = io.WriteString(i.w, i.prefix+l+"\n")
}

// preRelease runs every scope's preRelease commands after the preflights and
// before any write; they are checks, so they must leave the working tree
// clean.
func (e *Engine) preRelease(due []*PackagePlan) error {
	ran := false
	for _, s := range e.scopes(due) {
		if len(s.hooks.PreRelease) == 0 {
			continue
		}
		ran = true
		if err := e.runCommands("preRelease", s, s.hooks.PreRelease); err != nil {
			return fmt.Errorf("%w\n  nothing was written, committed, tagged, or pushed", err)
		}
	}
	if !ran {
		return nil
	}
	changed, err := e.repo.Status()
	if err != nil {
		return err
	}
	if len(changed) > 0 {
		return fmt.Errorf("preRelease commands changed the working tree; they run as checks before the version "+
			"writes and must not modify files (ignore build output in .gitignore):\n  %s", strings.Join(changed, "\n  "))
	}
	return nil
}

// postBumpFailure is the tail of every error that stops a release after its
// postBump commands ran: nothing is committed yet, but the writes are local.
const postBumpFailure = "\n  nothing was committed, tagged, or pushed; the working tree holds the version " +
	"writes — review them with git status and discard them with git restore before trying again"

// postBump runs every scope's postBump commands after the version writes,
// then refuses output that git ignores.
func (e *Engine) postBump(scopes []scope) error {
	// Ignored files under postBumpPaths that already exist (node_modules, a
	// build from an earlier step) are the user's, not output of these
	// commands, so the check compares against what was there before.
	before, err := e.ignoredPostBumpFiles(scopes)
	if err != nil {
		return fmt.Errorf("%w%s", err, postBumpFailure)
	}
	for _, s := range scopes {
		if err := e.runCommands("postBump", s, s.hooks.PostBump); err != nil {
			return fmt.Errorf("%w%s", err, postBumpFailure)
		}
	}
	if err := e.checkPostBumpIgnored(scopes, before); err != nil {
		return fmt.Errorf("%w%s", err, postBumpFailure)
	}
	return nil
}

// stamp is what identifies a file's content cheaply enough to tell whether a
// command rewrote it.
type stamp struct {
	size int64
	mod  time.Time
}

// ignoredPostBumpFiles lists the untracked files git ignores that match some
// scope's postBumpPaths, with their size and modification time.
func (e *Engine) ignoredPostBumpFiles(scopes []scope) (map[string]stamp, error) {
	var specs []string
	for _, s := range scopes {
		specs = append(specs, s.hooks.PostBumpPaths...)
	}
	files, err := e.repo.IgnoredUntracked(specs...)
	if err != nil {
		return nil, fmt.Errorf("cannot check .gitignore rules for postBump output: %w", err)
	}
	out := map[string]stamp{}
	for _, f := range files {
		if !allowedPostBump(scopes, f) {
			continue
		}
		var st stamp
		if info, err := os.Stat(filepath.Join(e.root, filepath.FromSlash(f))); err == nil {
			st = stamp{size: info.Size(), mod: info.ModTime()}
		}
		out[f] = st
	}
	return out, nil
}

// maxIgnoredShown caps how many files the refusal names, and how many paths
// go to one git check-ignore call, which an operating system limits by the
// length of the argument list.
const maxIgnoredShown = 20

// checkPostBumpIgnored refuses a postBump output that the release commit
// would leave out: staging takes what git status reports, and git status never
// reports an ignored file, so a file matching postBumpPaths that .gitignore
// hides (a generated dist/ directory, typically) would be tagged without it.
// Only files the commands created or rewrote count; before is what existed.
func (e *Engine) checkPostBumpIgnored(scopes []scope, before map[string]stamp) error {
	after, err := e.ignoredPostBumpFiles(scopes)
	if err != nil {
		return err
	}
	var left []string
	for f, st := range after {
		if prev, existed := before[f]; !existed || prev.size != st.size || !prev.mod.Equal(st.mod) {
			left = append(left, f)
		}
	}
	if len(left) == 0 {
		return nil
	}
	slices.Sort(left)
	shown := left
	if len(shown) > maxIgnoredShown {
		shown = shown[:maxIgnoredShown]
	}
	ignored, err := e.repo.Ignored(shown...)
	if err != nil {
		return fmt.Errorf("cannot check .gitignore rules for postBump output: %w", err)
	}
	rules := map[string]string{}
	for _, ig := range ignored {
		rules[ig.Path] = ig.Rule
	}
	lines := make([]string, 0, len(shown)+1)
	for _, f := range shown {
		if rule, ok := rules[f]; ok {
			lines = append(lines, fmt.Sprintf("%s (ignored by %s)", f, rule))
		} else {
			lines = append(lines, f) // the rule could not be named; the file still is
		}
	}
	if more := len(left) - len(shown); more > 0 {
		lines = append(lines, fmt.Sprintf("and %d more", more))
	}
	return fmt.Errorf("the release commit would leave out files a postBump command created or changed under "+
		"postBumpPaths, because git ignores them — remove or narrow each matching rule (source:line:pattern "+
		"below), or point postBumpPaths at tracked files:\n  %s", strings.Join(lines, "\n  "))
}

// where names a package scope's directory for messages; the root is implied.
func (e *Engine) where(s scope) string {
	if s.dir == e.root {
		return ""
	}
	rel, err := filepath.Rel(e.root, s.dir)
	if err != nil {
		return ""
	}
	return " (in " + filepath.ToSlash(rel) + ")"
}

func hookLabel(key string) string {
	if key == "preRelease" {
		return "check"
	}
	return "run"
}

// writeGitHubOutput appends the release's step outputs once the tags are
// pushed. It marks the outputs written first, so Run never follows a failed
// write with released=false for a release whose tags exist.
func (e *Engine) writeGitHubOutput(due []*PackagePlan) error {
	e.outputWritten = true
	return appendGitHubOutput(e.opts.GitHubOutput, e.cfg.Kind == config.KindApp, due)
}

// appendGitHubOutput appends step outputs for a workflow: released, and when
// a release happened, tag (the single tag of a one-package release), tags
// (one per line, an app's [[goModule]] tags included), and version (an app's
// new version). An empty file writes
// nothing.
func appendGitHubOutput(file string, app bool, due []*PackagePlan) error {
	if file == "" {
		return nil
	}
	var b strings.Builder
	if len(due) == 0 {
		b.WriteString("released=false\n")
	} else {
		b.WriteString("released=true\n")
		if len(due) == 1 {
			fmt.Fprintf(&b, "tag=%s\n", due[0].NextTag)
		}
		if app {
			fmt.Fprintf(&b, "version=%s\n", due[0].Next)
		}
		b.WriteString("tags<<GALA_TAGS\n")
		for _, tag := range allTags(due) {
			b.WriteString(tag + "\n")
		}
		b.WriteString("GALA_TAGS\n")
	}
	f, err := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("cannot open GITHUB_OUTPUT: %w", err)
	}
	if _, err := f.WriteString(b.String()); err != nil {
		_ = f.Close()
		return fmt.Errorf("cannot write GITHUB_OUTPUT: %w", err)
	}
	return f.Close()
}
