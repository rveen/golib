package fn

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// benchRoot is a site with a large directory (2,000 files beside an index
// and a wildcard) and a deep path, for the cost of resolving a request.
func benchRoot(b *testing.B) string {
	b.Helper()
	root := b.TempDir()
	big := filepath.Join(root, "big")
	if err := os.MkdirAll(filepath.Join(big, "_id"), 0o755); err != nil {
		b.Fatal(err)
	}
	for i := 0; i < 2000; i++ {
		if err := os.WriteFile(filepath.Join(big, fmt.Sprintf("f%04d.txt", i)), []byte("x"), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	for _, f := range []string{"big/index.html", "big/_id/index.html", "a/b/c/d/e/page.html"} {
		p := filepath.Join(root, f)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte("<p>"), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	return root
}

func BenchmarkGet(b *testing.B) {
	root := benchRoot(b)
	for _, c := range []struct{ name, path string }{
		{"missing asset in big dir", "big/missing.js"},
		{"wildcard in big dir", "big/42"},
		{"file in big dir", "big/f1000.txt"},
		{"deep path", "a/b/c/d/e/page.html"},
	} {
		b.Run(c.name, func(b *testing.B) {
			for b.Loop() {
				New(root).GetMeta(c.path)
			}
		})
	}
}
