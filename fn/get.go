package fn

import (
	"io/fs"
	"path/filepath"
	"strings"
	"unicode"
)

// Get returns the FNode that corresponds to the path given.
//
// It receives an FNode where only the root of the file system is set.
func (fn *FNode) get(path string, raw, noRead bool) error {

	// Every Get starts afresh: nothing from an earlier Get on the same node
	// is kept. Data, Document, Params and the rest used to carry over, and a
	// Get after one into a repository started inside that repository.
	if fn.root != "" {
		fn.Root, fn.root = fn.root, ""
	}
	fn.Path, fn.Revision, fn.Type = "", "", ""
	fn.Data, fn.Document, fn.Content, fn.Params = nil, nil, nil, nil
	fn.raw, fn.noRead = raw, noRead

	// Split the path into its parts or elements
	fn.parts = parts(path)

	// Every segment is checked here, before navigation starts, not as it is
	// reached: the walk below hands the rest of the path over to a Git or SVN
	// repository, a _name_end wildcard or a '~', and none of those looked at
	// what they were given. repo.git/.conf/config.ogdl was served while the
	// same path on disk was refused. A hidden entry answers as absent.
	for _, part := range fn.parts {
		if part[0] == '.' {
			return notFound(". not allowed in paths")
		}
	}

	// fn.Root should be a directory. Load the dir info into fn.
	fn.Path = fn.Root
	fn.Type = "dir"

	// Navigate the file system part

	for fn.n = 0; fn.n < len(fn.parts); fn.n++ {

		part := fn.parts[fn.n]

		if part == "~" {
			if fi, err := fn.stat(fn.Path + "/_tilde"); err != nil || !fi.IsDir() {
				return notFound("404")
			}
			if fn.Params == nil {
				fn.Params = make(map[string]string)
			}
			fn.n++ // advance past ~ so remainingPath excludes it
			fn.Params["tilde"] = fn.remainingPath()
			fn.n = len(fn.parts) // consume all remaining parts
			fn.Path += "/_tilde"
			fn.Type = "dir"
			break
		}

		savePath := fn.Path
		fn.Path += "/" + part
		fn.Type = fn.info()

		// repo@rev: a revision on the repository's own path segment.
		if fn.Type == "" {
			if i := strings.IndexByte(part, '@'); i > 0 {
				fn.Path = savePath + "/" + part[:i]
				if fi, err := fn.stat(fn.Path); err == nil && fi.IsDir() {
					if t := fn.dirType(); t == "svn" || t == "git" {
						return fn.vcsDelegate(t, part[i:])
					}
				}
				fn.Path = savePath + "/" + part
			}
		}

		switch fn.Type {
		case "dir":
			// continue

		case "svn", "git":
			// The rest of the path is inside the repository
			return fn.vcsDelegate(fn.Type, "")

		case "file":
			// Blobs cannot be further navigated into, only data and document files,
			// which are detected by fn.info()
			if fn.n+1 < len(fn.parts) {
				return notFound("404 (extra path after file)")
			}

		case "document":
			if noRead {
				return nil
			}
			if err := fn.file(); err != nil {
				return err
			}

			if !raw {
				// Process remaining parts in document()
				fn.n++
				if err := fn.document(); err != nil {
					return err
				}
			}
			return nil

		case "data":
			if noRead {
				return nil
			}
			if err := fn.file(); err != nil {
				return err
			}

			if !raw {
				// Process remaining parts in data()
				fn.n++
				return fn.data()
			}
			return nil

		case "":
			// The segment names nothing directly in this directory. A wildcard
			// entry (_path) may still claim it; otherwise the path is wrong.
			//
			// This used to fall back to the directory's own index.* file, which
			// silently discarded the segment: /item/{id}/no-such-page rendered
			// the item page with HTTP 200. A directory reached *without* a
			// further segment still gets its index, from the "dir" case after
			// this loop — that is where the fallback belongs.
			//
			// Only names and types are read here, not the full listing with
			// an lstat per entry: in a large directory that was most of the
			// cost of every request for a missing file.
			fn.Path = savePath
			entries, err := fn.readDir()
			if err != nil {
				return err
			}

			genericPart := fn.generic(entries)

			if genericPart == "" {
				// info() has already established that this element is not
				// there. The index fallback exists for a path *continuing into
				// a document* (docs/cap1 -> a section of docs/index.md), and
				// only for that. Two things are not that, and both used to be
				// answered 200 with the wrong bytes:
				//
				//   - a request naming a file. GET /app/missing.js answered
				//     with app/index.html is a 200 nothing downstream can
				//     see through -- the browser reports a MIME error.
				//   - a directory whose index is a blob rather than a
				//     document. item/_id/index.htm has no sections to
				//     continue into, so /item/123/no-such-page rendered the
				//     item page and a typo looked like it had worked.
				//
				// Only document and data indexes absorb a further segment,
				// which is exactly what the cases above this one do with it.
				if namesAFile(part) {
					return notFound("404 (no such path: " + part + ")")
				}
				if err := fn.dir(); err != nil {
					return err
				}
				indexPath := fn.Path
				if !fn.index() || (fn.Type != "document" && fn.Type != "data") {
					fn.Path = indexPath
					fn.Type = ""
					return notFound("404 (no such path: " + part + ")")
				}
				// The unmatched segment and those after it address a part
				// of the index document (or data), as for any document.
				return fn.processFile(raw, noRead)
			} else {
				fn.Path += "/" + genericPart
			}
		}
	}

	switch fn.Type {

	case "document":
		return fn.document()

	case "file":
		if fn.n != len(fn.parts) {
			return notFound("404 (extra path after file)")
		}
		if noRead {
			return nil
		}
		return fn.file()

	case "dir":
		err := fn.dir()
		if err == nil && fn.index() {
			// Only when index() moved fn.Path onto a real file. Without an
			// index the node stays a directory: fn.Data holds the listing and
			// fn.Content stays empty, which is what a caller rendering a
			// directory listing needs. Calling file() here would only be an
			// os.ReadFile on a directory, discarded.
			return fn.processFile(raw, noRead)
		}
		return err
	}

	return notFound("404 (eop)")
}

func (fn *FNode) processFile(raw, noRead bool) error {

	if noRead {
		return nil
	}

	err := fn.file()

	if raw || err != nil {
		return err
	}

	switch fn.Type {
	case "document":
		return fn.document()
	case "data":
		return fn.data()
	}
	return nil
}

// generic matches an unresolved path segment against a wildcard directory: a
// directory whose name starts with '_' captures the segment into Params under
// its own name, and one ending in '_end' captures the whole remaining path.
//
// _tilde is deliberately not a candidate. It is reached only by a literal '~'
// segment, handled above in Get, and a directory containing one would otherwise
// swallow every unmatched sub-path: /item/{id}/typo resolved to
// item/_id/_tilde, which returned 200 and a rendered page. A path that names
// nothing must not look like it worked.
func (fn *FNode) generic(entries []fs.DirEntry) string {

	for _, entry := range entries {
		token := entry.Name()

		if token == "_tilde" || token[0] != '_' {
			continue
		}

		// Only a directory is a wildcard. A file such as _header.htm (a
		// partial included by templates) used to be taken for one: every
		// unmatched segment beside it then failed with "open .../_header.htm:
		// not a directory", an absolute path in place of a 404.
		if !fn.isDirEntry(entry) {
			continue
		}

		if fn.Params == nil {
			fn.Params = make(map[string]string)
		}

		fn.Type = "dir"

		if strings.HasSuffix(token, "_end") {
			fn.Params[token[1:len(token)-4]] = fn.remainingPath()
			fn.parts[fn.n] = token
			fn.n = len(fn.parts)
			return token
		}
		fn.Params[token[1:]] = fn.parts[fn.n]
		fn.parts[fn.n] = token
		return token
	}
	return ""
}

func parts(path string) []string {
	ss := strings.Split(path, "/")
	var st []string
	for _, s := range ss {
		if s != "" {
			st = append(st, s)
		}
	}
	return st
}

// namesAFile reports whether a path element is asking for a file by name,
// which is what separates GET /app/missing.js from GET /docs/cap1.
//
// The test is a filename extension containing at least one letter, not merely
// a dot. filepath.Ext("1.2") is ".2", so a plain dot test would turn docs/1.2
// -- a section number, a legitimate document part -- into a 404. Same for
// docs/v0.98. Requiring a letter keeps those resolving while catching .js,
// .css, .wasm, .map and the rest.
func namesAFile(part string) bool {
	ext := filepath.Ext(part)
	if len(ext) < 2 {
		return false
	}
	for _, r := range ext[1:] {
		if unicode.IsLetter(r) {
			return true
		}
	}
	return false
}
