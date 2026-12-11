package fn

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// gitTestRepo creates dir/repo.git, a bare repository with default branch
// main and this history:
//
//	c1 "add docs"            README.md, data.ogdl, docs/a.md, docs/b.txt
//	                         (tags: v1.0 annotated, feature lightweight)
//	c2 "rename\nsecond line" docs/a.md -> docs/c.md, by "mover"
//	c3 "delete"              docs/b.txt removed         (main)
//	c4 "add x"               x.txt, on branch feature/x
//
// It returns dir and the commit IDs c1..c4.
func gitTestRepo(t *testing.T) (string, []string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo.git")
	wc := filepath.Join(t.TempDir(), "wc")

	env := append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_EMAIL=t@example.com")
	run := func(author string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = wc
		cmd.Env = append(env, "GIT_AUTHOR_NAME="+author, "GIT_COMMITTER_NAME="+author)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(name, content string) {
		t.Helper()
		p := filepath.Join(wc, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.MkdirAll(wc, 0o755); err != nil {
		t.Fatal(err)
	}
	run("tester", "init", "-q", "--bare", "-b", "main", repo)
	run("tester", "init", "-q", "-b", "main", ".")

	write("README.md", "# Readme\n\nThe repository.\n")
	write("data.ogdl", "title\n  Yeah!\n")
	write("docs/a.md", "# Handbook\n\n## cap1\n\nFirst chapter.\n")
	write("docs/b.txt", "b\n")
	run("tester", "add", ".")
	run("tester", "commit", "-q", "-m", "add docs")
	c1 := run("tester", "rev-parse", "HEAD")
	run("tester", "tag", "-a", "-m", "release 1.0", "v1.0")
	run("tester", "tag", "feature")

	run("mover", "mv", "docs/a.md", "docs/c.md")
	run("mover", "commit", "-q", "-m", "rename\nsecond line")
	c2 := run("tester", "rev-parse", "HEAD")

	run("tester", "rm", "-q", "docs/b.txt")
	run("tester", "commit", "-q", "-m", "delete")
	c3 := run("tester", "rev-parse", "HEAD")

	run("tester", "switch", "-q", "-c", "feature/x")
	write("x.txt", "x\n")
	run("tester", "add", ".")
	run("tester", "commit", "-q", "-m", "add x")
	c4 := run("tester", "rev-parse", "HEAD")

	run("tester", "push", "-q", "--all", repo)
	run("tester", "push", "-q", "--tags", repo)

	return dir, []string{c1, c2, c3, c4}
}

func TestGitDetected(t *testing.T) {
	dir, _ := gitTestRepo(t)
	f := New(dir)
	f.Path = filepath.Join(dir, "repo.git")
	if got := f.dirType(); got != "git" {
		t.Errorf("dirType = %q, want git", got)
	}
}

func TestGitType(t *testing.T) {
	dir, c := gitTestRepo(t)
	root := filepath.Join(dir, "repo.git")

	for _, tc := range []struct{ rev, path, want string }{
		{"", "", "dir"},
		{"", "docs", "dir"},
		{"", "docs/c.md", "document"},
		{"", "data.ogdl", "data"},
		{"", "docs/b.txt", ""}, // deleted on main
		{"", "x.txt", ""},      // only on feature/x
		{"feature/x", "x.txt", "file"},
		{"v1.0", "docs/b.txt", "file"},
		{c[0][:7], "docs/a.md", "document"},
	} {
		f := New(root)
		f.parts = nil
		if tc.rev != "" {
			f.parts = []string{"@" + tc.rev}
		}
		g := &gitVCS{}
		if err := g.revision(f); err != nil {
			t.Fatalf("revision %q: %v", tc.rev, err)
		}
		f.Path = tc.path
		if got := g.kind(f); got != tc.want {
			t.Errorf("kind(%s@%s) = %q, want %q", tc.path, tc.rev, got, tc.want)
		}
	}
}

// All the forms of the revision syntax, through Get from the directory
// holding the repository.
func TestGitRevisionSyntax(t *testing.T) {
	dir, c := gitTestRepo(t)

	for _, tc := range []struct{ path, want, rev string }{
		{"repo.git/@feature/x/x.txt", "x\n", "feature/x"},
		{"repo.git/x.txt@feature/x", "x\n", "feature/x"},
		{"repo.git@feature/x/x.txt", "x\n", "feature/x"},
		{"repo.git/@refs/heads/feature/x/x.txt", "x\n", "refs/heads/feature/x"},
		{"repo.git/docs/b.txt@v1.0", "b\n", "v1.0"},
		{"repo.git/docs@v1.0/b.txt", "b\n", "v1.0"},
		{"repo.git/docs/b.txt@feature", "b\n", "feature"}, // the tag, not feature/x
		{"repo.git/docs/b.txt@" + c[0][:8], "b\n", c[0][:8]},
		{"repo.git/docs/b.txt@" + c[0], "b\n", c[0]},
	} {
		f := New(dir)
		if err := f.Get(tc.path); err != nil {
			t.Errorf("Get(%s): %v", tc.path, err)
			continue
		}
		if string(f.Content) != tc.want || f.Revision != tc.rev {
			t.Errorf("Get(%s): content %q revision %q, want %q %q", tc.path, f.Content, f.Revision, tc.want, tc.rev)
		}
	}

	for _, path := range []string{
		"repo.git/x.txt",                // not on main
		"repo.git/docs/b.txt",           // deleted on main
		"repo.git/docs/c.md@feature",    // the tag is before the rename
		"repo.git/x.txt@nope",           // no such revision
		"repo.git/x.txt@HEAD~1",         // no expressions
		"repo.git/docs/b.txt@deadbeef0", // no such commit
		"repo.git/x.txt@feature/x/more", // extra path after file
	} {
		f := New(dir)
		if err := f.Get(path); err == nil || !strings.HasPrefix(err.Error(), "404") {
			t.Errorf("Get(%s): err = %v, want 404", path, err)
		}
	}
}

// A revision from the URL can never become a git option.
func TestGitRevisionInjection(t *testing.T) {
	dir, _ := gitTestRepo(t)
	out := filepath.Join(dir, "injected")
	for _, rev := range []string{"--output=" + out, "-h", "--upload-pack=touch " + out} {
		f := New(dir)
		if err := f.Get("repo.git/README.md@" + rev); err == nil {
			t.Errorf("revision %q accepted", rev)
		}
	}
	if _, err := os.Stat(out); err == nil {
		t.Error("injected option was executed")
	}
}

func TestGitDocumentAndData(t *testing.T) {
	dir, _ := gitTestRepo(t)

	f := New(dir)
	if err := f.Get("repo.git/docs/c.md/handbook/cap1"); err != nil {
		t.Fatal(err)
	}
	if f.Type != "document" || !strings.Contains(f.Document.Html(), "First chapter") {
		t.Errorf("type %q section %q", f.Type, f.Document.Html())
	}

	f = New(dir)
	if err := f.Get("repo.git/data.ogdl/title"); err != nil {
		t.Fatal(err)
	}
	if f.Type != "data" || f.Data.String() != "Yeah!" {
		t.Errorf("type %q data %v", f.Type, f.Data)
	}
}

func TestGitDir(t *testing.T) {
	dir, c := gitTestRepo(t)

	// The root has a README.md: it is the content, not in the list.
	f := New(dir)
	if err := f.Get("repo.git"); err != nil {
		t.Fatal(err)
	}
	// As on disk, the node is the readme itself, with the listing in Data.
	if f.Type != "document" || f.Path != "/README.md" || !strings.Contains(string(f.Content), "The repository") {
		t.Errorf("root: type %q path %q content %q", f.Type, f.Path, f.Content)
	}
	if f.Data.Node("README.md") != nil {
		t.Error("README.md should not be in the listing")
	}
	if d := f.Data.Node("docs"); d.Node("type").String() != "dir" || d.Node("revision").String() != c[2] {
		t.Errorf("docs entry:\n%s", d.Text())
	}
	if d := f.Data.Node("data.ogdl"); d.Node("size").String() != "14" || d.Node("msg").String() != "add docs" {
		t.Errorf("data.ogdl entry:\n%s", d.Text())
	}

	f = New(dir)
	if err := f.Get("repo.git/docs"); err != nil {
		t.Fatal(err)
	}
	if f.Type != "dir" || f.Data.Node("b.txt") != nil {
		t.Fatalf("docs on main:\n%s", f.Data.Text())
	}
	cm := f.Data.Node("c.md")
	want := map[string]string{"type": "file", "revision": c[1], "author": "mover", "msg": "rename", "age": "just now"}
	for k, v := range want {
		if got := cm.Node(k).String(); got != v {
			t.Errorf("c.md %s = %q, want %q", k, got, v)
		}
	}

	// At v1.0, before the rename and the delete.
	f = New(dir)
	if err := f.Get("repo.git/docs@v1.0"); err != nil {
		t.Fatal(err)
	}
	if f.Data.Node("a.md") == nil || f.Data.Node("b.txt").Node("revision").String() != c[0] {
		t.Errorf("docs at v1.0:\n%s", f.Data.Text())
	}
}

// When the last commits are not found in time, the listing is still there,
// without commit info, and nothing incomplete is cached.
func TestGitDirTimeout(t *testing.T) {
	dir, _ := gitTestRepo(t)

	saved := gitListTimeout
	gitListTimeout = time.Nanosecond
	defer func() { gitListTimeout = saved }()

	f := New(dir)
	if err := f.Get("repo.git/docs@v1.0"); err != nil {
		t.Fatal(err)
	}
	if f.Data.Node("a.md") == nil || f.Data.Node("a.md").Node("revision") != nil {
		t.Fatalf("listing without commit info expected:\n%s", f.Data.Text())
	}

	gitListTimeout = saved
	f = New(dir)
	if err := f.Get("repo.git/docs@v1.0"); err != nil {
		t.Fatal(err)
	}
	if f.Data.Node("a.md").Node("revision") == nil {
		t.Errorf("incomplete result was cached:\n%s", f.Data.Text())
	}
}

func TestGitLog(t *testing.T) {
	dir, c := gitTestRepo(t)

	// A file's log follows its rename.
	f := New(dir)
	if err := f.Get("repo.git/docs/c.md@"); err != nil {
		t.Fatal(err)
	}
	if f.Type != "log" {
		t.Fatalf("type = %q", f.Type)
	}
	rels := map[string]string{}
	for _, e := range f.Data.Node("log").Out {
		rels[e.Node("@revision").String()] = e.Node("urlRel").String()
		if b := e.Node("urlBase").String(); b != filepath.Join(dir, "repo.git") {
			t.Errorf("urlBase = %q", b)
		}
	}
	if len(rels) != 2 || rels[c[1]] != "/docs/c.md" || rels[c[0]] != "/docs/a.md" {
		t.Errorf("urlRel per commit: %v", rels)
	}
	first := f.Data.Node("log").Node("logentry")
	if first.Node("msg").String() != "rename\nsecond line" || first.Node("author").String() != "mover" {
		t.Errorf("first entry:\n%s", first.Text())
	}
	if p := first.Node("paths").Node("path"); p.Node("@action").String() != "R" || p.Node("@copyfrom_path").String() != "/docs/a.md" {
		t.Errorf("rename entry paths:\n%s", first.Node("paths").Text())
	}

	// A deleted file's log, from a revision where it exists.
	f = New(dir)
	if err := f.Get("repo.git/docs/b.txt@v1.0@"); err != nil {
		t.Fatal(err)
	}
	if n := f.Data.Node("log").Len(); n != 1 {
		t.Errorf("log of b.txt at v1.0: %d entries", n)
	}

	// A directory's log, on a branch.
	f = New(dir)
	if err := f.Get("repo.git/@feature/x@"); err != nil {
		t.Fatal(err)
	}
	if n := f.Data.Node("log").Len(); n != 4 {
		t.Errorf("log of feature/x: %d entries, want 4", n)
	}
}

func TestGitRefs(t *testing.T) {
	dir, c := gitTestRepo(t)

	f := New(dir)
	if err := f.Get("repo.git/@refs"); err != nil {
		t.Fatal(err)
	}
	if f.Type != "refs" {
		t.Fatalf("type = %q", f.Type)
	}
	for name, want := range map[string][2]string{
		"main":      {"branch", c[2]},
		"feature/x": {"branch", c[3]},
		"v1.0":      {"tag", c[0]}, // annotated: the commit, not the tag object
		"feature":   {"tag", c[0]},
	} {
		r := f.Data.Node(name)
		if r == nil || r.Node("type").String() != want[0] || r.Node("revision").String() != want[1] {
			t.Errorf("ref %s:\n%v", name, f.Data.Text())
		}
	}
	if f.Data.Node("main").Node("default").String() != "true" || f.Data.Node("feature/x").Node("default") != nil {
		t.Error("main should be the only default branch")
	}
	if f.Data.Node("v1.0").Node("msg").String() != "release 1.0" {
		t.Errorf("v1.0 msg = %q", f.Data.Node("v1.0").Node("msg").String())
	}
}

func TestGitInfo(t *testing.T) {
	dir, c := gitTestRepo(t)
	root := filepath.Join(dir, "repo.git")

	f := New(root)
	f.Path = "docs/c.md"
	g, err := f.gitInfo()
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{"kind": "file", "size": "36", "revision": c[1], "author": "mover", "message": "rename\nsecond line"} {
		if got := g.Node(k).String(); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}

	// b.txt at feature/x does not exist; at v1.0 it was last changed in c1.
	f = New(root)
	f.Path, f.Revision = "docs/b.txt", "feature/x"
	if _, err := f.gitInfo(); err == nil {
		t.Error("deleted path should fail")
	}
	f.Path, f.Revision = "docs/b.txt", "v1.0"
	if g, err := f.gitInfo(); err != nil || g.Node("revision").String() != c[0] {
		t.Errorf("b.txt at v1.0: %v %v", err, g)
	}

	f = New(root)
	f.Path = "docs"
	if g, err := f.gitInfo(); err != nil || g.Node("kind").String() != "dir" || g.Node("size") != nil || g.Node("revision").String() != c[2] {
		t.Errorf("docs: %v\n%v", err, g)
	}
}
