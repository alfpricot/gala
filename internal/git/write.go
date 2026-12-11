package git

import (
	"fmt"
	"strings"
)

// Add stages exactly the given repo-relative paths.
func (g *Repo) Add(paths ...string) error {
	if len(paths) == 0 {
		return nil
	}
	args := append([]string{"add", "--"}, paths...)
	_, err := g.Run(args...)
	return err
}

// Commit creates a commit from what is already staged: subject first, body as
// a second paragraph. Both are passed with -m, so no editor ever opens.
func (g *Repo) Commit(subject, body string) error {
	args := []string{"commit", "-m", subject}
	if body != "" {
		args = append(args, "-m", body)
	}
	_, err := g.Run(args...)
	return err
}

// TagAnnotated creates an annotated tag with the given message. The message
// is a changelog header such as "## 1.2.0 (2026-10-27)", and git's default
// cleanup mode strips every line starting with # as a comment, which would
// leave the tag empty; --cleanup=whitespace keeps those lines and only trims
// surrounding whitespace.
func (g *Repo) TagAnnotated(name, message string) error {
	if strings.HasPrefix(name, "-") {
		return fmt.Errorf("refusing to create a tag whose name starts with -: %q", name)
	}
	_, err := g.Run("tag", "-a", "--cleanup=whitespace", name, "-m", message)
	return err
}

// DeleteTag removes a local tag.
func (g *Repo) DeleteTag(name string) error {
	if strings.HasPrefix(name, "-") {
		return fmt.Errorf("refusing to delete a tag whose name starts with -: %q", name)
	}
	_, err := g.Run("tag", "-d", name)
	return err
}

// ResetKeep moves HEAD and the files the intervening commits changed back to
// a commit, keeping local edits to every other file. When a local edit touches
// one of the files that would change, git refuses and nothing moves. The
// argument must be a commit hash so it can never be read as an option.
func (g *Repo) ResetKeep(hash string) error {
	if !isHash(hash) {
		return fmt.Errorf("refusing to reset to %q: not a commit hash", hash)
	}
	_, err := g.Run("reset", "--keep", "-q", hash)
	return err
}

// PushAtomic pushes refs (branch and tags) in one atomic push: they land
// together or not at all.
func (g *Repo) PushAtomic(remote string, refs ...string) error {
	if err := checkRefs(refs); err != nil {
		return err
	}
	args := append([]string{"push", "--atomic", remote}, refs...)
	_, err := g.Run(args...)
	return err
}

// Push performs a plain push. Non-fast-forward rejection is left to git: the
// caller warns and prints the manual merge command, it never forces.
func (g *Repo) Push(remote, refspec string) error {
	if strings.HasPrefix(refspec, "-") {
		return fmt.Errorf("refusing to push a refspec that starts with -: %q", refspec)
	}
	_, err := g.Run("push", remote, refspec)
	return err
}

func checkRefs(refs []string) error {
	for _, r := range refs {
		if r == "" || strings.HasPrefix(r, "-") {
			return fmt.Errorf("refusing to push invalid ref %q", r)
		}
	}
	return nil
}
