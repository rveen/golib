package fn

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSvnDir(t *testing.T) {

	fnode := New("/files/go/src/github.com/rveen/golib/fn/test/svn")

	if err := fnode.svnDir(); err != nil {
		t.Fatal(err)
	}

	t.Log(fnode.Data.Text())
}

func TestSvnInfo(t *testing.T) {

	fnode := New("/files/go/src/github.com/rveen/golib/fn/test/svn")

	fnode.Path = "adir/dir.go"

	g, err := fnode.svnInfo()
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{"kind": "file", "size": "2840", "revision": "4", "author": "root", "message": "a"} {
		if got := g.Node(k).String(); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
}

func TestSvnType(t *testing.T) {

	fnode := New("/files/go/src/github.com/rveen/golib/fn/test/svn")

	for path, want := range map[string]string{"": "dir", "adir": "dir", "adir/dir.go": "file", "nope": ""} {
		fnode.Path = path
		if got := fnode.svnType(); got != want {
			t.Errorf("svnType(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestSvnLog(t *testing.T) {

	fnode := New("/files/go/src/github.com/rveen/golib/fn/test/svn")

	fnode.Path = "adir/dir.go"

	if err := fnode.svnLog(); err != nil {
		t.Fatal(err)
	}

	t.Log(fnode.Data.Text())
}

// svnRepo creates a throwaway repository with the given files committed, one
// commit per file, in order. Directories in a name are created as needed.
func svnRepo(t *testing.T, files ...string) string {
	t.Helper()
	if _, err := exec.LookPath("svnadmin"); err != nil {
		t.Skip("svnadmin not installed")
	}
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	wc := filepath.Join(dir, "wc")
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = wc
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	if out, err := exec.Command("svnadmin", "create", repo).CombinedOutput(); err != nil {
		t.Fatalf("svnadmin: %v\n%s", err, out)
	}
	if out, err := exec.Command("svn", "checkout", "-q", "file://"+repo, wc).CombinedOutput(); err != nil {
		t.Fatalf("svn checkout: %v\n%s", err, out)
	}
	for _, f := range files {
		p := filepath.Join(wc, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("# "+f+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		run("svn", "add", "-q", "--parents", "--force", f)
		run("svn", "commit", "-q", "--username", "tester", "-m", "Add "+f+" <&>\nsecond line")
	}
	return repo
}

func TestSvnDirCommitInfo(t *testing.T) {
	fnode := New(svnRepo(t, "a.txt", "docs/b.txt"))

	if err := fnode.svnDir(); err != nil {
		t.Fatal(err)
	}

	a := fnode.Data.Node("a.txt")
	if a == nil {
		t.Fatalf("a.txt missing:\n%s", fnode.Data.Text())
	}
	want := map[string]string{
		"type": "file", "size": "8", "revision": "1", "author": "tester",
		"msg": "Add a.txt &lt;&amp;&gt;", "age": "just now",
	}
	for k, v := range want {
		if got := a.Node(k).String(); got != v {
			t.Errorf("a.txt %s = %q, want %q", k, got, v)
		}
	}
	if got := a.Node("date").String(); len(got) != len("2006-01-02") {
		t.Errorf("a.txt date = %q", got)
	}

	docs := fnode.Data.Node("docs")
	if got := docs.Node("revision").String(); got != "2" {
		t.Errorf("docs revision = %q, want 2", got)
	}
	if got := docs.Node("msg").String(); got != "Add docs/b.txt &lt;&amp;&gt;" {
		t.Errorf("docs msg = %q", got)
	}
}

// README.md must be recognized like readme.md, and must not win over
// index.*, although 'svn list' returns it first (byte order).
func TestSvnDirReadmeCase(t *testing.T) {
	fnode := New(svnRepo(t, "README.md", "a.txt"))
	if err := fnode.svnDir(); err != nil {
		t.Fatal(err)
	}
	if fnode.Type != "document" || !strings.Contains(string(fnode.Content), "README.md") {
		t.Errorf("README.md not used: type %q content %q", fnode.Type, fnode.Content)
	}
	if fnode.Data.Node("README.md") != nil {
		t.Error("README.md should not be in the listing")
	}
	if fnode.Path != "" {
		t.Errorf("Path = %q, want it restored", fnode.Path)
	}

	fnode = New(svnRepo(t, "README.md", "index.md"))
	if err := fnode.svnDir(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(fnode.Content), "index.md") {
		t.Errorf("index.md should win over README.md, content %q", fnode.Content)
	}
	if fnode.Data.Node("README.md") == nil {
		t.Error("README.md should stay in the listing when index.md is used")
	}
}
