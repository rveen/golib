package fn

import (
	"io/fs"
	"strings"

	"github.com/rveen/golib/document"
	"github.com/rveen/ogdl/v2"
)

type FNode struct {
	Root   string
	RootFs fs.FS

	Path     string
	Revision string
	Type     string
	Data     *ogdl.Node
	Document *document.Document
	Content  []byte
	Params   map[string]string

	parts []string
	n     int

	// raw and noRead are the mode of the current Get: GetRaw reads without
	// parsing, GetMeta does not read. They are carried into a repository.
	raw, noRead bool

	// root is Root as it was before a Get went into a Git or SVN repository,
	// which sets Root to the repository. The next Get starts from it again.
	root string
}

// joinParts joins fn.parts[fn.n:] with sep. Returns "" if there are no remaining parts.
func (fn *FNode) joinParts(sep string) string {
	if fn.n >= len(fn.parts) {
		return ""
	}
	var b strings.Builder
	for i := fn.n; i < len(fn.parts); i++ {
		if i > fn.n {
			b.WriteString(sep)
		}
		b.WriteString(fn.parts[i])
	}
	return b.String()
}

// remainingPath returns the unprocessed portion of the path (fn.parts[fn.n:]) joined by "/".
func (fn *FNode) remainingPath() string { return fn.joinParts("/") }

// remainingPathDot returns the unprocessed portion of the path (fn.parts[fn.n:]) joined by ".".
func (fn *FNode) remainingPathDot() string { return fn.joinParts(".") }

// Return the path as data. Start with fn.Content and process remaining
// parts of path. If there are no remaining parts, the whole data file is returned.
//
// The file is what is loaded into fn.Content. A path naming nothing in the
// data is a 404, as a path naming no file is.
func (fn *FNode) data() error {

	fn.Data = ogdl.FromBytes(fn.Content)

	path := fn.remainingPathDot()
	if path != "" {
		fn.Data = fn.Data.Lookup(path)
		if fn.Data == nil {
			return notFound("404 (no such part: " + fn.remainingPath() + ")")
		}
	}
	return nil
}

// Return the path as a document. Start with fn.Content and process remaining
// parts of path. If there are no remaining parts, the whole document file is returned.
//
// The file is what is loaded into fn.Content
func (fn *FNode) document() error {

	var err error
	fn.Document, err = document.New(string(fn.Content))
	if err != nil {
		return err
	}

	// If the current part is "_" then we want the data view of this document.
	data := false
	if fn.n < len(fn.parts) && fn.parts[fn.n] == "_" {
		fn.Data = fn.Document.Data()
		fn.Type = "data"
		fn.n++
		data = true
	}

	path := fn.remainingPathDot()
	if path == "" {
		return nil
	}

	// A section or data key that is not there is a 404. Part used to return
	// an empty document, served as an empty page with 200, so a mistyped or
	// outdated section link looked like it had worked.
	if data {
		fn.Data = fn.Data.Lookup(path)
		if fn.Data == nil {
			return notFound("404 (no such part: " + fn.remainingPath() + ")")
		}
	} else {
		if !fn.Document.HasPart(path) {
			return notFound("404 (no such part: " + fn.remainingPath() + ")")
		}
		fn.Document = fn.Document.Part(path)
	}
	return nil
}

func (fn *FNode) fileType() string {
	return fileType(fn.Path)
}

// fileType returns the type of a file: "data" (.ogdl), "document" (.md), or
// "file" (anything else). The extension is matched in any case, as the index
// is chosen: README.MD was picked as a directory's readme, then served raw.
func fileType(path string) string {
	path = strings.ToLower(path)
	if strings.HasSuffix(path, ".md") {
		return "document"
	}
	if strings.HasSuffix(path, ".ogdl") {
		return "data"
	}
	return "file"
}
