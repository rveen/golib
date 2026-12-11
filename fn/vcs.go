package fn

import (
	"errors"
	"path/filepath"
	"strings"
)

// vcs is a version-controlled repository that fn can browse: Subversion
// (svnVCS) or Git (gitVCS). Navigation inside a repository is the same for
// both; only the revision syntax and the commands that read the repository
// differ.
type vcs interface {
	// revision extracts the revision from fn.parts (the path inside the
	// repository, split at '/'), removes it from them, and sets fn.Revision.
	revision(fn *FNode) error
	// kind returns "dir", "file", "document", "data" or "" (not found) for
	// fn.Path at fn.Revision.
	kind(fn *FNode) string
	// file loads the file at fn.Path into fn.Content.
	file(fn *FNode) error
	// dir puts the listing of the directory at fn.Path into fn.Data, and
	// loads its index.* or readme.*, if any, into fn.Content (setting fn.Type).
	dir(fn *FNode) error
	// log puts the history of fn.Path into fn.Data.
	log(fn *FNode) error
}

// vcsDelegate resolves the rest of the path inside the repository at
// fn.Path, of type typ ("svn" or "git"). first, if not empty, is put before
// the remaining parts: it is the '@revision' given on the repository's own
// path segment (repo@rev/...).
func (fn *FNode) vcsDelegate(typ, first string) error {
	fn2 := New(fn.Path)
	fn2.Params = fn.Params
	fn2.raw, fn2.noRead = fn.raw, fn.noRead
	fn.n++
	path := fn.remainingPath()
	if first != "" {
		if path == "" {
			path = first
		} else {
			path = first + "/" + path
		}
	}

	var err error
	if typ == "git" {
		err = fn2.gitGet(path)
	} else {
		err = fn2.svnGet(path)
	}
	start := fn.Root // get() has already put back any earlier repository's
	*fn = *fn2
	fn.root = start
	return err
}

func (fn *FNode) vcsGet(path string, v vcs) error {

	fn.Root, _ = filepath.Abs(filepath.Clean(fn.Root))

	if err := fn.vcsNavigate(path, v); err != nil {
		return err
	}

	left := len(fn.parts) - fn.n

	// GetRaw (fn.raw) reads but does not parse; GetMeta (fn.noRead) resolves
	// the path and reads no file, as on the plain file system. Both used to be
	// ignored here: GetMeta read the whole file, which a caller wanting only
	// the type then read again.
	switch fn.Type {

	case "document":
		if fn.noRead {
			return nil
		}
		if err := v.file(fn); err != nil {
			return err
		}
		if fn.raw {
			return nil
		}
		return fn.document()

	case "data":
		if fn.noRead {
			return nil
		}
		if err := v.file(fn); err != nil {
			return err
		}
		if !fn.raw {
			fn.data()
		}
		return nil

	case "dir":
		if err := v.dir(fn); err != nil {
			return err
		}
		if fn.raw {
			// leave the index unparsed
		} else if fn.Type == "document" {
			if err := fn.document(); err != nil {
				return err
			}
		} else if fn.Type == "data" {
			fn.data()
		}
		if fn.Type != "dir" {
			fn.Type += "_dir"
		}
		return nil

	case "log":
		return v.log(fn)

	case "file":
		if left != 0 {
			return notFound("404 (extra path after file)")
		}
		if fn.noRead {
			return nil
		}
		return v.file(fn)

	case "":
		// vcsNavigate stopped at a part that does not exist.
		return notFound("404 (no such path: " + fn.remainingPath() + ")")
	}

	return errors.New("unknown: " + fn.Type)
}

// vcsNavigate walks the path inside the repository as far as it exists,
// setting fn.Path, fn.Type, fn.Revision and fn.n (the parts consumed).
//
// Revisions: '@' at the end means list revisions (fn.Type "log"); else
// part@rev defines the revision to get (see the revision methods).
func (fn *FNode) vcsNavigate(path string, v vcs) error {

	path = strings.TrimPrefix(path, "/")

	revs := false
	if strings.HasSuffix(path, "@") {
		revs = true
		path = path[:len(path)-1]
	}

	fn.parts = nil
	if path != "" {
		fn.parts = strings.Split(path, "/")
	}
	fn.n = 0
	fn.Path = ""
	fn.Revision = ""

	if err := v.revision(fn); err != nil {
		return err
	}

	if len(fn.parts) == 0 {
		fn.Type = v.kind(fn)
	}

	// Go step by step, we don't know where the file path ends.
	for _, part := range fn.parts {

		saveThis := fn.Path
		fn.Path = filepath.Clean(fn.Path + "/" + part)

		typ := v.kind(fn)
		fn.Type = typ

		if typ == "" {
			fn.Path = saveThis
			return nil
		}

		fn.n++

		if typ != "dir" {
			// Cannot navigate into a file here: what follows is a part of
			// a document or data file, or an error.
			break
		}
	}

	if revs && fn.Type != "" {
		fn.Type = "log"
	}
	return nil
}

// chooseIndex returns this directory's index.* or readme.* (any case, e.g.
// README.md) among the file names given, with the same ranking as on the
// plain file system, or "" if there is none.
func chooseIndex(files []string) string {
	index := ""
	bestRank := -1
	for _, name := range files {
		if rank := indexRank(name); rank >= 0 && (index == "" || rank < bestRank) {
			index, bestRank = name, rank
		}
	}
	return index
}
