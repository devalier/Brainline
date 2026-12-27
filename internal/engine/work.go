package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Agents never touch your folder. A git project gets its own branch in a
// separate copy; any other folder is copied. Your files change only when you
// accept the result and ask for it to be applied.

func git(ctx context.Context, dir string, args ...string) (string, error) {
	// Hooks are off so nothing an agent wrote can run while Brainline saves work.
	full := append([]string{"-c", "core.hooksPath=" + os.DevNull, "-c", "core.fsmonitor=false", "-c", "commit.gpgsign=false", "-c", "core.quotepath=false",
		"-c", "user.name=Brainline", "-c", "user.email=brainline@localhost"}, args...)
	c := exec.CommandContext(ctx, "git", full...)
	c.Dir = dir
	var out, errb bytes.Buffer
	c.Stdout, c.Stderr = &out, &errb
	if err := c.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return "", errors.New("Brainline needs git. Install it from git-scm.com")
		}
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return out.String(), fmt.Errorf("git %s: %s", args[0], msg)
	}
	return out.String(), nil
}

var slugRe = regexp.MustCompile(`[^a-z0-9]+`)

func slug(s string) string {
	s = strings.Trim(slugRe.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if len(s) > 32 {
		s = strings.Trim(s[:32], "-")
	}
	if s == "" {
		s = "work"
	}
	return s
}

func prepare(ctx context.Context, root, id string, s Spec) (Work, string, error) {
	dir := filepath.Join(root, id, "main")
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return Work{}, "", err
	}
	note := ""
	if s.Folder != "" {
		src, err := filepath.Abs(s.Folder)
		if err != nil {
			return Work{}, "", err
		}
		if src, err = filepath.EvalSymlinks(src); err != nil {
			return Work{}, "", fmt.Errorf("the folder %s can't be opened", s.Folder)
		}
		if i, err := os.Stat(src); err != nil || !i.IsDir() {
			return Work{}, "", fmt.Errorf("%s is not a folder", s.Folder)
		}
		top, err1 := git(ctx, src, "rev-parse", "--show-toplevel")
		base, err2 := git(ctx, src, "rev-parse", "HEAD")
		if err1 == nil && err2 == nil {
			top = strings.TrimSpace(top)
			if t, err := filepath.EvalSymlinks(filepath.FromSlash(top)); err == nil {
				top = t
			}
			sub, err := filepath.Rel(top, src)
			if err != nil {
				return Work{}, "", err
			}
			w := Work{Kind: "project", Repo: dir, Sub: sub, Path: filepath.Join(dir, sub), Source: top, Base: strings.TrimSpace(base), Branch: "brainline/" + slug(s.Objective) + "-" + id}
			if _, err := git(ctx, top, "worktree", "add", "-b", w.Branch, dir, w.Base); err != nil {
				return Work{}, "", err
			}
			if st, _ := git(ctx, src, "status", "--porcelain", "."); strings.TrimSpace(st) != "" {
				note = "Your project has changes that aren't committed. The agents start from the last commit and won't see them."
			}
			return w, note, exclude(ctx, dir)
		}
		if err := copyTree(src, dir); err != nil {
			os.RemoveAll(filepath.Join(root, id))
			return Work{}, "", err
		}
		return fresh(ctx, Work{Kind: "copy", Repo: dir, Path: dir, Source: src})
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Work{}, "", err
	}
	return fresh(ctx, Work{Kind: "new", Repo: dir, Path: dir})
}

func fresh(ctx context.Context, w Work) (Work, string, error) {
	if _, err := git(ctx, w.Repo, "init", "-q", "-b", "main"); err != nil {
		return w, "", err
	}
	// Keep line endings exactly as they are, also on Windows.
	if _, err := git(ctx, w.Repo, "config", "core.autocrlf", "false"); err != nil {
		return w, "", err
	}
	if err := exclude(ctx, w.Repo); err != nil {
		return w, "", err
	}
	if err := save(ctx, w.Repo, "Start"); err != nil {
		return w, "", err
	}
	b, err := git(ctx, w.Repo, "rev-parse", "HEAD")
	w.Base, w.Branch = strings.TrimSpace(b), "main"
	return w, "", err
}

// exclude keeps Brainline's own scratch files out of the result.
func exclude(ctx context.Context, repo string) error {
	p, err := git(ctx, repo, "rev-parse", "--git-path", "info/exclude")
	if err != nil {
		return err
	}
	f := strings.TrimSpace(p)
	if !filepath.IsAbs(f) {
		f = filepath.Join(repo, f)
	}
	b, _ := os.ReadFile(f)
	if strings.Contains(string(b), "/.brainline/") {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
		return err
	}
	return os.WriteFile(f, append(b, []byte("\n/.brainline/\n")...), 0o644)
}

func save(ctx context.Context, repo, msg string) error {
	if _, err := git(ctx, repo, "add", "-A"); err != nil {
		return err
	}
	_, err := git(ctx, repo, "commit", "-q", "--allow-empty", "-m", msg)
	return err
}

// restore undoes whatever a checker changed. Ignored files, such as installed
// packages, stay.
func restore(ctx context.Context, repo, commit string) error {
	if _, err := git(ctx, repo, "reset", "-q", "--hard", commit); err != nil {
		return err
	}
	_, err := git(ctx, repo, "clean", "-fdq")
	return err
}

func head(ctx context.Context, repo string) (string, error) {
	s, err := git(ctx, repo, "rev-parse", "HEAD")
	return strings.TrimSpace(s), err
}

func changes(ctx context.Context, w Work) string {
	s, _ := git(ctx, w.Repo, "diff", "--stat=100", w.Base, "HEAD")
	return s
}

// branchOff makes a second copy, so two agents can work without meeting.
func branchOff(ctx context.Context, w Work, n int, pass string) (Work, error) {
	v := w
	v.Repo = fmt.Sprintf("%s-v%d-%s", w.Repo, n, pass)
	v.Path = filepath.Join(v.Repo, w.Sub)
	v.Branch = fmt.Sprintf("%s-v%d-%s", w.Branch, n, pass)
	_, err := git(ctx, w.Repo, "worktree", "add", "-b", v.Branch, v.Repo, "HEAD")
	return v, err
}

const maxCopy = 300 << 20

func skip(name string) bool { return name == ".git" || name == "node_modules" || name == ".venv" }

func copyTree(src, dst string) error {
	home, _ := os.UserHomeDir()
	if h, err := filepath.EvalSymlinks(home); err == nil && h == src || filepath.Dir(src) == src {
		return errors.New("choose a smaller folder than your whole home folder or disk")
	}
	if r, err := filepath.Rel(src, dst); err == nil && !strings.HasPrefix(r, "..") {
		return errors.New("that folder contains Brainline's own files")
	}
	var size int64
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		r, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		if d.IsDir() {
			if r != "." && skip(d.Name()) {
				return fs.SkipDir
			}
			return os.MkdirAll(filepath.Join(dst, r), 0o755)
		}
		i, err := d.Info()
		if err != nil {
			return err
		}
		if !i.Mode().IsRegular() || skip(d.Name()) {
			return nil // links could point outside the folder
		}
		if size += i.Size(); size > maxCopy {
			return errors.New("that folder is larger than 300 MB. Choose a smaller one, or make it a git project")
		}
		return copyFile(p, filepath.Join(dst, r), i.Mode().Perm())
	})
}

func copyFile(from, to string, mode fs.FileMode) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}

// deliver puts the accepted result into your own folder. It changes nothing
// at all if anything there would be overwritten.
func deliver(ctx context.Context, w Work, objective string) error {
	switch w.Kind {
	case "project":
		st, err := git(ctx, w.Source, "status", "--porcelain", "--untracked-files=no")
		if err != nil {
			return err
		}
		if strings.TrimSpace(st) != "" {
			return errors.New("your project has changes that aren't committed. Commit them first, then try again")
		}
		if _, err := git(ctx, w.Source, "merge", "--no-ff", "-m", "Brainline: "+firstLine(objective), w.Branch); err != nil {
			_, _ = git(ctx, w.Source, "merge", "--abort")
			return fmt.Errorf("the work doesn't fit your project as it is now, so nothing was changed (%w)", err)
		}
		return nil
	case "copy":
		out, err := git(ctx, w.Repo, "diff", "--name-status", "--no-renames", "-z", w.Base, "HEAD")
		if err != nil {
			return err
		}
		f := strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
		type change struct {
			del  bool
			name string
		}
		var all []change
		root, err := os.OpenRoot(w.Source)
		if err != nil {
			return err
		}
		defer root.Close()
		for i := 0; i+1 < len(f); i += 2 {
			name := f[i+1]
			now, err := root.ReadFile(name)
			exists := err == nil
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			before, berr := git(ctx, w.Repo, "show", w.Base+":"+name)
			if exists != (berr == nil) || exists && string(now) != before {
				return fmt.Errorf("%s changed in your folder since the work began, so nothing was copied", name)
			}
			all = append(all, change{f[i] == "D", name})
		}
		for _, c := range all {
			if c.del {
				if err := root.Remove(c.name); err != nil {
					return err
				}
				continue
			}
			i, err := os.Lstat(filepath.Join(w.Repo, c.name))
			if err != nil || !i.Mode().IsRegular() {
				continue
			}
			b, err := os.ReadFile(filepath.Join(w.Repo, c.name))
			if err != nil {
				return err
			}
			if d := filepath.Dir(c.name); d != "." {
				if err := root.MkdirAll(d, 0o755); err != nil {
					return err
				}
			}
			if err := root.WriteFile(c.name, b, i.Mode().Perm()); err != nil {
				return err
			}
		}
		return nil
	}
	return nil
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return short(s, 72)
}

func now() int64 { return time.Now().UnixMilli() }
