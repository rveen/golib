package fn

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// fixtureRoot is the test/ directory beside this file, so the tests do not
// depend on an absolute path or on the working directory. Only files tracked
// in git are used.
var fixtureRoot = func() string {
	_, thisFile, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(thisFile), "test")
}()

// testRoot is the name the older tests use.
var testRoot = fixtureRoot

func getFixture(t *testing.T, path string) *FNode {
	t.Helper()
	f := New(fixtureRoot)
	if err := f.Get(path); err != nil {
		t.Fatalf("Get(%q): %v", path, err)
	}
	return f
}

func wantPath(t *testing.T, f *FNode, rel string) {
	t.Helper()
	if want := fixtureRoot + rel; f.Path != want {
		t.Errorf("Path = %q, want %q", f.Path, want)
	}
}

// A directory without an index is its listing.
func TestGetDir(t *testing.T) {
	f := getFixture(t, "adir")
	wantPath(t, f, "/adir")
	if f.Type != "dir" || len(f.Content) != 0 {
		t.Errorf("type %q, %d bytes of content", f.Type, len(f.Content))
	}
	if e := f.Data.Node("test.go"); e == nil || e.Lookup("type").String() != "file" {
		t.Errorf("listing:\n%s", f.Data.Text())
	}
}

// The root, with an index.htm, is that file.
func TestGetRootIndex(t *testing.T) {
	f := getFixture(t, "")
	wantPath(t, f, "/index.htm")
	if f.Type != "file" || len(f.Content) == 0 {
		t.Errorf("type %q, %d bytes", f.Type, len(f.Content))
	}
}

func TestGetFile(t *testing.T) {
	f := getFixture(t, "adir/test.go")
	wantPath(t, f, "/adir/test.go")
	if f.Type != "file" || !strings.HasPrefix(string(f.Content), "package") {
		t.Errorf("type %q content %.20q", f.Type, f.Content)
	}
}

func TestGetData(t *testing.T) {
	f := getFixture(t, "data.ogdl")
	if f.Type != "data" || f.Data.Lookup("title").String() != "Yeah!" {
		t.Errorf("type %q data\n%s", f.Type, f.Data.Text())
	}
}

// A document, by its name with or without the extension.
func TestGetDoc(t *testing.T) {
	for _, p := range []string{"doc.md", "doc"} {
		f := getFixture(t, p)
		wantPath(t, f, "/doc.md")
		if f.Type != "document" || f.Document == nil || !strings.Contains(f.Document.Html(), "Lorem ipsum") {
			t.Errorf("Get(%q): type %q", p, f.Type)
		}
	}
}

// doc/_ is the data view of a document: its headings.
func TestGetDocData(t *testing.T) {
	f := getFixture(t, "doc/_")
	if f.Type != "data" || f.Data.Node("cap_1") == nil {
		t.Errorf("type %q data\n%s", f.Type, f.Data.Text())
	}
}

// A section of a document, by its heading's id.
func TestGetDocPart(t *testing.T) {
	f := getFixture(t, "doc/cap_1")
	if f.Type != "document" || !strings.Contains(f.Document.Html(), "Lorem ipsum") {
		t.Errorf("type %q html %q", f.Type, f.Document.Html())
	}
}
