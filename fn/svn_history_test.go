package fn

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// svnHistoryRepo creates a repository where docs/a.md is added in r1,
// docs/b.txt in r2, docs/a.md is renamed to docs/c.md in r3 and docs/b.txt
// is deleted in r4.
func svnHistoryRepo(t *testing.T) string {
	t.Helper()
	repo := svnRepo(t, "docs/a.md", "docs/b.txt")
	u := "file://" + repo
	for _, args := range [][]string{
		{"mv", "-q", "--username", "mover", "-m", "rename\nsecond line", u + "/docs/a.md", u + "/docs/c.md"},
		{"rm", "-q", "--username", "tester", "-m", "delete", u + "/docs/b.txt"},
	} {
		if out, err := exec.Command("svn", args...).CombinedOutput(); err != nil {
			t.Fatalf("svn %v: %v\n%s", args, err, out)
		}
	}
	return repo
}

func TestSvnTypeAtRevision(t *testing.T) {
	fnode := New(svnHistoryRepo(t))
	for _, c := range []struct{ rev, path, want string }{
		{"", "", "dir"},
		{"", "docs", "dir"},
		{"", "docs/c.md", "document"},
		{"", "docs/b.txt", ""}, // deleted in HEAD
		{"2", "docs/b.txt", "file"},
		{"2", "docs/a.md", "document"},
		{"2", "docs/c.md", ""}, // not yet there
	} {
		fnode.Revision, fnode.Path = c.rev, c.path
		if got := fnode.svnType(); got != c.want {
			t.Errorf("svnType(%q@%s) = %q, want %q", c.path, c.rev, got, c.want)
		}
	}
}

// svnInfo reports the path's last change, not the requested revision.
func TestSvnInfoLastChange(t *testing.T) {
	fnode := New(svnHistoryRepo(t))

	check := func(rev, path string, want map[string]string) {
		t.Helper()
		fnode.Revision, fnode.Path = rev, path
		g, err := fnode.svnInfo()
		if err != nil {
			t.Fatalf("svnInfo(%s@%s): %v", path, rev, err)
		}
		for k, v := range want {
			if got := g.Node(k).String(); got != v {
				t.Errorf("svnInfo(%s@%s) %s = %q, want %q", path, rev, k, got, v)
			}
		}
	}

	// b.txt is deleted in HEAD, but exists in r3, where it was last changed in r2.
	check("3", "docs/b.txt", map[string]string{
		"kind": "file", "size": "13", "revision": "2", "author": "tester",
		"message": "Add docs/b.txt <&>\nsecond line",
	})
	check("", "docs/c.md", map[string]string{
		"kind": "file", "revision": "3", "author": "mover", "message": "rename\nsecond line",
	})
	check("", "docs", map[string]string{"kind": "dir", "revision": "4", "message": "delete"})
	if g, _ := fnode.svnInfo(); g.Node("size") != nil {
		t.Error("a directory has no size")
	}
	if d := func() string { fnode.Path = "docs/c.md"; g, _ := fnode.svnInfo(); return g.Node("date").String() }(); len(d) != len("2006-01-02 15:04:05 -0700") {
		t.Errorf("date = %q", d)
	}

	fnode.Revision, fnode.Path = "", "docs/b.txt"
	if _, err := fnode.svnInfo(); err == nil {
		t.Error("svnInfo of a path deleted in HEAD should fail without a revision")
	}
}

// Paths that no longer exist in HEAD are still readable at an older revision.
func TestSvnGetDeletedPath(t *testing.T) {
	repo := svnHistoryRepo(t)

	fnode := New(repo)
	if err := fnode.svnGet("docs@2/b.txt"); err != nil {
		t.Fatal(err)
	}
	if fnode.Type != "file" || !strings.Contains(string(fnode.Content), "docs/b.txt") {
		t.Errorf("type %q content %q", fnode.Type, fnode.Content)
	}

	fnode = New(repo)
	if err := fnode.svnGet("docs@2"); err != nil {
		t.Fatal(err)
	}
	if fnode.Data.Node("b.txt") == nil || fnode.Data.Node("a.md") == nil {
		t.Errorf("listing of docs@2:\n%s", fnode.Data.Text())
	}

	fnode = New(repo)
	if err := fnode.svnGet("docs/b.txt"); err == nil || !strings.HasPrefix(err.Error(), "404") {
		t.Errorf("deleted path in HEAD: err = %v, want 404", err)
	}
}

// The log of a renamed file traces its path back through the rename, and the
// log of a deleted file is available from a revision where it existed.
func TestSvnLogHistory(t *testing.T) {
	repo := svnHistoryRepo(t)

	fnode := New(repo)
	if err := fnode.svnGet("docs/c.md@"); err != nil {
		t.Fatal(err)
	}
	if fnode.Type != "log" {
		t.Fatalf("type = %q", fnode.Type)
	}
	rels := map[string]string{}
	for _, e := range fnode.Data.Node("log").Out {
		rels[e.Node("@revision").String()] = e.Node("urlRel").String()
		if base := e.Node("urlBase").String(); base != repo {
			t.Errorf("urlBase = %q, want %q", base, repo)
		}
	}
	if rels["3"] != "/docs/c.md" || rels["1"] != "/docs/a.md" {
		t.Errorf("urlRel per revision = %v", rels)
	}

	fnode = New(repo)
	if err := fnode.svnGet("docs/b.txt@2@"); err != nil {
		t.Fatal(err)
	}
	if got := fnode.Data.Node("log").Node("logentry").Node("@revision").String(); got != "2" {
		t.Errorf("log of deleted path: revision %q\n%s", got, fnode.Data.Text())
	}
}

// A path continuing into a document in SVN addresses a section of it. The
// navigation used to walk on into the document as if it were a directory.
func TestSvnDocumentSection(t *testing.T) {
	repo := svnRepo(t, "a.txt")
	doc := filepath.Join(t.TempDir(), "doc.md")
	if err := os.WriteFile(doc, []byte("# Handbook\n\n## cap1\n\nFirst chapter.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("svn", "import", "-q", "-m", "doc", doc, "file://"+repo+"/doc.md").CombinedOutput(); err != nil {
		t.Fatalf("svn import: %v\n%s", err, out)
	}

	fnode := New(repo)
	if err := fnode.svnGet("doc.md/handbook/cap1"); err != nil {
		t.Fatal(err)
	}
	if fnode.Type != "document" || !strings.Contains(fnode.Document.Html(), "First chapter") {
		t.Errorf("type %q section %q", fnode.Type, fnode.Document.Html())
	}
}

// repo@rev: a revision on the repository's own path segment.
func TestSvnRevisionOnRepoSegment(t *testing.T) {
	repo := svnHistoryRepo(t)
	parent, name := filepath.Dir(repo), filepath.Base(repo)

	fnode := New(parent)
	if err := fnode.Get(name + "@2/docs/b.txt"); err != nil {
		t.Fatal(err)
	}
	if fnode.Revision != "2" || !strings.Contains(string(fnode.Content), "docs/b.txt") {
		t.Errorf("revision %q content %q", fnode.Revision, fnode.Content)
	}

	fnode = New(parent)
	if err := fnode.Get(name + "@"); err != nil {
		t.Fatal(err)
	}
	if fnode.Type != "log" {
		t.Errorf("type = %q, want log", fnode.Type)
	}
}
