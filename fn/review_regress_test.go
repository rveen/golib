package fn

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

// writeTree creates files (name -> content) under a new temporary root.
func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, body := range files {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func wantNotFound(t *testing.T, what string, err error) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: no error, want a 404", what)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s: %v does not match fs.ErrNotExist", what, err)
	}
	if !strings.HasPrefix(err.Error(), "404") && !strings.HasPrefix(err.Error(), ". not allowed") {
		t.Errorf("%s: message %q changed", what, err)
	}
}

// A path that names nothing matches fs.ErrNotExist, so a caller can answer
// 404 without reading the message, which keeps its "404 (...)" form.
func TestNotFoundMatchesErrNotExist(t *testing.T) {
	root := writeTree(t, map[string]string{"app/index.html": "<p>app"})
	for _, p := range []string{"nope", "app/missing.js", "app/index.html/x"} {
		wantNotFound(t, p, New(root).Get(p))
	}
}

// Dot segments are refused wherever they are, not only where the walk on
// disk reaches them: inside a repository, and in what a _name_end wildcard
// or a '~' captures.
func TestDotSegmentsRefusedEverywhere(t *testing.T) {
	repo := svnRepo(t, ".conf/config.ogdl", "a.txt")
	f := New(filepath.Dir(repo))
	if err := f.Get("repo/a.txt"); err != nil {
		t.Fatalf("repo/a.txt: %v", err)
	}
	wantNotFound(t, "repo/.conf/config.ogdl", New(filepath.Dir(repo)).Get("repo/.conf/config.ogdl"))

	root := writeTree(t, map[string]string{
		"x/_rest_end/index.htm": "rest",
		"y/_tilde/index.htm":    "tilde",
	})
	wantNotFound(t, "_end capture", New(root).Get("x/a/.secret"))
	wantNotFound(t, "~ capture", New(root).Get("y/~/a/.secret"))
}

// A file whose name starts with '_' is not a wildcard. A partial such as
// _header.htm used to capture every unmatched segment beside it, and the
// request failed with an OS error naming the absolute path.
func TestUnderscoreFileIsNotAWildcard(t *testing.T) {
	root := writeTree(t, map[string]string{
		"site/index.html":     "<p>site",
		"site/_header.htm":    "header",
		"item/_a.htm":         "partial, sorts before _id",
		"item/_id/index.html": "item",
	})

	err := New(root).Get("site/missing.js")
	wantNotFound(t, "site/missing.js", err)
	if strings.Contains(err.Error(), root) {
		t.Errorf("error exposes the file system path: %v", err)
	}

	f := New(root)
	if err := f.Get("item/42"); err != nil {
		t.Fatalf("item/42: %v", err)
	}
	if f.Params["id"] != "42" || string(f.Content) != "item" {
		t.Errorf("item/42: params %v content %q", f.Params, f.Content)
	}
}

// GetMeta reads nothing and GetRaw parses nothing inside a repository, as on
// the plain file system.
func TestRepoHonoursMetaAndRaw(t *testing.T) {
	repo := svnRepo(t, "a.txt", "doc.md")
	dir := filepath.Dir(repo)

	f := New(dir)
	if err := f.GetMeta("repo/a.txt"); err != nil {
		t.Fatal(err)
	}
	if f.Type != "file" || len(f.Content) != 0 {
		t.Errorf("GetMeta: type %q, %d bytes read", f.Type, len(f.Content))
	}

	f = New(dir)
	if err := f.GetMeta("repo/doc.md"); err != nil {
		t.Fatal(err)
	}
	if f.Type != "document" || len(f.Content) != 0 || f.Document != nil {
		t.Errorf("GetMeta(doc): type %q, %d bytes, document %v", f.Type, len(f.Content), f.Document != nil)
	}

	f = New(dir)
	if err := f.GetRaw("repo/doc.md"); err != nil {
		t.Fatal(err)
	}
	if f.Document != nil || !strings.Contains(string(f.Content), "doc.md") {
		t.Errorf("GetRaw(doc): document parsed %v, content %q", f.Document != nil, f.Content)
	}
}

// The log follows a path through a move of a directory above it, from the
// changed paths of 'svn log -v' alone.
func TestSvnLogFollowsDirectoryMove(t *testing.T) {
	repo := svnRepo(t, "d/a.md")
	u := "file://" + repo
	if out, err := exec.Command("svn", "mv", "-q", "-m", "move d", u+"/d", u+"/e").CombinedOutput(); err != nil {
		t.Fatalf("svn mv: %v\n%s", err, out)
	}

	f := New(repo)
	if err := f.svnGet("e/a.md@"); err != nil {
		t.Fatal(err)
	}
	rels := map[string]string{}
	for _, e := range f.Data.Node("log").Out {
		rels[e.Node("@revision").String()] = e.Node("urlRel").String()
	}
	if rels["2"] != "/e/a.md" || rels["1"] != "/d/a.md" {
		t.Errorf("urlRel per revision = %v", rels)
	}
}

// Commit messages in a listing are found for a repository whose path needs
// escaping in a URL.
func TestSvnMessagesWithSpaceInPath(t *testing.T) {
	repo := svnRepo(t, "a.txt")
	moved := filepath.Join(t.TempDir(), "my repo")
	if err := os.Rename(repo, moved); err != nil {
		t.Fatal(err)
	}

	f := New(moved)
	if err := f.svnGet(""); err != nil {
		t.Fatal(err)
	}
	if msg := f.Data.Lookup("'a.txt'.msg").String(); !strings.HasPrefix(msg, "Add a.txt") {
		t.Errorf("msg = %q\n%s", msg, f.Data.Text())
	}
}

// An fs.FS directory that looks like a repository is a plain directory: the
// repository tools read paths on disk only.
func TestFSDirectoryIsNeverARepository(t *testing.T) {
	fsys := fstest.MapFS{
		"r/format":   {Data: []byte("5\n")},
		"r/hooks/x":  {Data: []byte("")},
		"r/notes.md": {Data: []byte("# Notes\n")},
	}
	f := NewFS(fsys)
	if err := f.Get("r/notes.md"); err != nil {
		t.Fatal(err)
	}
	if f.Type != "document" {
		t.Errorf("type = %q", f.Type)
	}
}

// The document type is recognised in any case, as the readme is chosen.
func TestUpperCaseReadmeIsADocument(t *testing.T) {
	root := writeTree(t, map[string]string{"d/README.MD": "# Readme\n"})
	f := New(root)
	if err := f.Get("d"); err != nil {
		t.Fatal(err)
	}
	if f.Type != "document" || f.Document == nil {
		t.Errorf("type = %q, document %v", f.Type, f.Document != nil)
	}
}

// GetRaw on a directory without an index reports a directory, not an empty
// file. formats/nomo/plugin relies on it to pass directories on.
func TestGetRawKeepsDirectoryType(t *testing.T) {
	root := writeTree(t, map[string]string{"plain/a.txt": "a", "page/index.md": "# Page\n"})

	f := New(root)
	if err := f.GetRaw("plain"); err != nil {
		t.Fatal(err)
	}
	if f.Type != "dir" || f.Data == nil {
		t.Errorf("GetRaw(plain): type %q, listing %v", f.Type, f.Data != nil)
	}

	f = New(root)
	if err := f.GetRaw("page"); err != nil {
		t.Fatal(err)
	}
	if f.Type != "file" || string(f.Content) != "# Page\n" || f.Document != nil {
		t.Errorf("GetRaw(page): type %q content %q parsed %v", f.Type, f.Content, f.Document != nil)
	}
}

// A node can be used for several Gets: each starts afresh, from the root it
// was made with, even after one that went into a repository.
func TestNodeReuse(t *testing.T) {
	repo := svnRepo(t, "a.txt")
	dir := filepath.Dir(repo)
	if err := os.WriteFile(filepath.Join(dir, "doc.md"), []byte("# Doc\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "item", "_id"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "item", "_id", "index.htm"), []byte("item"), 0o644); err != nil {
		t.Fatal(err)
	}

	f := New(dir)
	if err := f.Get("doc"); err != nil || f.Document == nil {
		t.Fatalf("doc: %v", err)
	}
	if err := f.Get("item/42"); err != nil {
		t.Fatal(err)
	}
	if f.Document != nil || f.Params["id"] != "42" {
		t.Errorf("after item/42: document left over %v, params %v", f.Document != nil, f.Params)
	}

	if err := f.GetMeta("repo/a.txt"); err != nil {
		t.Fatal(err)
	}
	if f.Params != nil {
		t.Errorf("params left over: %v", f.Params)
	}
	if err := f.Get("repo/a.txt"); err != nil {
		t.Fatalf("Get after GetMeta into a repository: %v", err)
	}
	if string(f.Content) != "# a.txt\n" {
		t.Errorf("content %q", f.Content)
	}
	if err := f.Get("doc"); err != nil || f.Root != dir {
		t.Errorf("Get(doc) after a repository: %v, root %q", err, f.Root)
	}
}

// A repository directory with an index has the same shape as on disk: the
// node is the index file, of its own type, with the listing in Data. It used
// to be typed "<type>_dir" on the directory: index.ogdl gave "data_dir" and
// index.html "file_dir", which gserver served as raw bytes.
func TestRepoDirectoryIndexShape(t *testing.T) {
	repo := svnRepo(t, "a/index.ogdl", "a/x.txt", "b/index.html", "b/y.txt", "c/readme.md", "c/z.txt")
	for _, c := range []struct{ dir, typ, path string }{
		{"a", "data", "/a/index.ogdl"},
		{"b", "file", "/b/index.html"},
		{"c", "document", "/c/readme.md"},
	} {
		f := New(filepath.Dir(repo))
		if err := f.Get("repo/" + c.dir); err != nil {
			t.Fatalf("%s: %v", c.dir, err)
		}
		if f.Type != c.typ || f.Path != c.path || len(f.Content) == 0 {
			t.Errorf("%s: type %q path %q, %d bytes; want %q %q", c.dir, f.Type, f.Path, len(f.Content), c.typ, c.path)
		}
	}

	f := New(filepath.Dir(repo))
	if err := f.Get("repo/c"); err != nil {
		t.Fatal(err)
	}
	if f.Data.Node("z.txt") == nil || f.Document == nil {
		t.Errorf("readme directory: listing %v, document %v", f.Data.Node("z.txt") != nil, f.Document != nil)
	}
}

// A key that a data file does not have is a 404, in the file and in the data
// view of a document.
func TestMissingDataKeyIsNotFound(t *testing.T) {
	root := writeTree(t, map[string]string{"d.ogdl": "title\n  Yeah!\n", "doc.md": "# Cap 1\n\nText.\n"})
	for _, p := range []string{"d.ogdl/title", "doc/_/cap_1"} {
		if err := New(root).Get(p); err != nil {
			t.Errorf("Get(%s): %v", p, err)
		}
	}
	for _, p := range []string{"d.ogdl/nope", "d/nope", "doc/_/nope"} {
		wantNotFound(t, p, New(root).Get(p))
	}
}

// A wildcard directory may be a symbolic link to a directory, and a '~' needs
// a _tilde directory, not a file of that name.
func TestWildcardThroughSymlinkAndTildeFile(t *testing.T) {
	root := writeTree(t, map[string]string{
		"shared/index.htm": "shared",
		"x/keep.txt":       "k",
		"y/_tilde":         "a file, not a directory",
	})
	if err := os.Symlink(filepath.Join(root, "shared"), filepath.Join(root, "x", "_id")); err != nil {
		t.Skip(err)
	}

	f := New(root)
	if err := f.Get("x/42"); err != nil {
		t.Fatal(err)
	}
	if f.Params["id"] != "42" || string(f.Content) != "shared" {
		t.Errorf("params %v content %q", f.Params, f.Content)
	}

	wantNotFound(t, "y/~/a", New(root).Get("y/~/a"))
}
