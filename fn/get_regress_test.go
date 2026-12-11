package fn

import (
	"strings"
	"testing"
)

// A path continuing into a data file addresses a node inside it.
func TestGetDataSubPath(t *testing.T) {
	for _, p := range []string{"data.ogdl/title", "data/title"} {
		f := New(testRoot)
		if err := f.Get(p); err != nil {
			t.Fatalf("Get(%s): %v", p, err)
		}
		if f.Type != "data" || f.Data == nil || f.Data.String() != "Yeah!" {
			t.Errorf("Get(%s): type %q data %v", p, f.Type, f.Data)
		}
	}
}

// A path continuing past a plain file is a 404, not a panic.
func TestGetPathAfterFile(t *testing.T) {
	f := New(testRoot)
	err := f.Get("adir/test.go/x")
	if err == nil || !strings.HasPrefix(err.Error(), "404") {
		t.Errorf("err = %v, want 404", err)
	}
}

// A path continuing into a directory's index document gets the addressed
// section of that document, with its content loaded. Sections are addressed
// by their heading hierarchy: '# Handbook' / '## cap1' is handbook/cap1.
func TestGetIndexSection(t *testing.T) {
	f := New(siteRoot(t))
	if err := f.Get("docs/handbook/cap1"); err != nil {
		t.Fatal(err)
	}
	if f.Document == nil {
		t.Fatal("no document")
	}
	html := f.Document.Html()
	if !strings.Contains(html, "first chapter") || strings.Contains(html, "Handbook") {
		t.Errorf("section cap1 = %q", html)
	}
}
