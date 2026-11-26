package fn

import (
	"errors"
	"fmt"
	"html"
	"log"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/rveen/ogdl/v2"
)

func (fn *FNode) svnGet(path string) error {

	fn.Root, _ = filepath.Abs(filepath.Clean(fn.Root))

	log.Printf("svnGet: fn.Root [%s] fn.Path [%s] path [%s]\n", fn.Root, fn.Path, path)

	for {
		err := fn.svnNavigate(path)
		if err != nil {
			return err
		}

		left := len(fn.parts) - fn.n

		switch fn.Type {

		case "document":
			fn.svnFile()
			return fn.document()

		case "data":
			fn.svnFile()
			fn.data()
			return nil

		case "dir":
			// check _token
			// check index / readme
			fn.svnDir()
			if fn.Type == "document" {
				if err := fn.document(); err != nil {
					return err
				}
			} else if fn.Type == "data" {
				fn.data()
			}
			if fn.Type != "dir" {
				fn.Type += "_dir"
			}
			log.Printf("svnGet: dir but at the end: %s for path %s\n", fn.Type, fn.Path)
			return nil

		case "log":
			fn.svnLog()
			return nil

		case "file":
			if left != 0 {
				return errors.New("not navigable")
			}
			return fn.svnFile()

		default:
			return errors.New("unknown: " + fn.Type)
		}
	}
}

func (fn *FNode) svnNavigate(path string) error {

	// Handle revisions
	// @ at the end means list revisions (in fn.Data, fn.Type => "log")
	// else, part@token at any place in the path defines the revision to get.

	path = strings.TrimPrefix(path, "/")

	revs := false
	if strings.HasSuffix(path, "@") {
		revs = true
		path = path[:len(path)-1]
	}

	if path != "" {
		fn.parts = strings.Split(path, "/")
	}
	fn.n = 0
	fn.Path = ""

	// Extract revision if any
	fn.Revision = ""
	for i, part := range fn.parts {
		n := strings.IndexByte(part, '@')
		if n != -1 {
			log.Println("nav: revision found", n, part[:n], part[n+1:], part)
			fn.parts[i] = part[:n]
			fn.Revision = part[n+1:]
			break
		}
	}

	// Go step by step, we don't know where the file path ends.
	for _, part := range fn.parts {

		saveThis := fn.Path
		fn.Path += "/" + part
		fn.Path = filepath.Clean(fn.Path)

		typ := fn.svnType()
		fn.Type = typ

		log.Println("svn part: type ", fn.Path, typ)

		if typ == "" {
			fn.Path = saveThis
			return nil
		}

		fn.n++

		if typ == "file" {
			// Cannot navigate into a file here
			if revs {
				fn.Type = "log"
			}
			return nil
		}
	}

	fn.Type = fn.svnType()
	if revs {
		fn.Type = "log"
	}
	log.Printf("svnNav: fn.Root [%s] fn.Path [%s] fn.Type [%s]\n", fn.Root, fn.Path, fn.Type)

	return nil
}

// svnRev returns the effective SVN revision string for use in svnlook/svn commands.
// An empty revision is normalized to "HEAD".
func (fn *FNode) svnRev() string {
	if fn.Revision == "" {
		return "HEAD"
	}
	return fn.Revision
}

// svnFile loads the file in fn.Path into fn.Content
func (fn *FNode) svnFile() error {

	const maxSVNFileSize = 100 * 1024 * 1024 // 100 MB

	log.Printf("svnFile fn.Root [%s] fn.Path [%s] fn.Revision [%s]\n", fn.Root, fn.Path, fn.Revision)

	rev := fn.svnRev()

	// Check file size before loading to avoid OOM for large files
	var sizeOut []byte
	var sizeErr error
	if rev == "HEAD" {
		sizeOut, sizeErr = exec.Command("svnlook", "filesize", fn.Root, fn.Path).Output()
	} else {
		sizeOut, sizeErr = exec.Command("svnlook", "-r", rev, "filesize", fn.Root, fn.Path).Output()
	}
	if sizeErr == nil {
		n, _ := strconv.ParseInt(strings.TrimSpace(string(sizeOut)), 10, 64)
		if n > maxSVNFileSize {
			return fmt.Errorf("svn file too large to serve: %d bytes (limit %d)", n, maxSVNFileSize)
		}
	}

	var err error
	if rev == "HEAD" {
		fn.Content, err = exec.Command("svnlook", "cat", fn.Root, fn.Path).Output()
	} else {
		fn.Content, err = exec.Command("svnlook", "-r", rev, "cat", fn.Root, fn.Path).Output()
	}

	log.Printf("svnFile: fn.Content size %d\n", len(fn.Content))

	return err
}

func (fn *FNode) svnDir() error {

	path := fn.Path
	if path == "" {
		path = "."
	}

	rev := fn.svnRev()

	b, err := exec.Command("svn", "list", "--xml", "-r", rev, "file:///"+fn.Root+"/"+path).Output()

	if err != nil {
		return err
	}

	g := fromXML(b)
	g = g.Lookup("lists.list")
	dd := ogdl.New(nil)

	// Pick this directory's index.* or readme.* (any case, e.g. README.md),
	// with the same ranking as on the plain file system. It must be chosen
	// before walking the list: 'svn list' sorts by byte order, so README.md
	// comes before index.md.
	index := ""
	bestRank := -1
	for _, e := range g.Out {
		if e.ThisString() != "entry" || e.Node("@kind").String() == "dir" {
			continue
		}
		name := e.Node("name").String()
		if rank := indexRank(name); rank >= 0 && (index == "" || rank < bestRank) {
			index, bestRank = name, rank
		}
	}

	type entryRev struct {
		node *ogdl.Node
		rev  string
	}
	var pending []entryRev      // entries waiting for their commit message
	var revs []string           // distinct revisions, in order of appearance
	msgs := map[string]string{} // revision -> message
	now := time.Now()

	for _, e := range g.Out {
		if e.ThisString() != "entry" {
			continue
		}
		fileName := e.Node("name").String()
		if fileName == index {
			continue // shown as the page content, not in the list
		}

		d := dd.Add(fileName)
		d.Add("name").Add(fileName)
		if e.Node("@kind").String() == "dir" {
			d.Add("type").Add("dir")
		} else {
			d.Add("type").Add("file")
			d.Add("size").Add(e.Node("size").String())
		}

		// Last commit that touched this entry
		c := e.Node("commit")
		if c == nil {
			continue
		}
		rev := c.Node("@revision").String()
		d.Add("revision").Add(rev)
		d.Add("author").Add(c.Node("author").String())
		if t, err := time.Parse(time.RFC3339Nano, c.Node("date").String()); err == nil {
			d.Add("date").Add(t.Local().Format("2006-01-02"))
			d.Add("age").Add(ago(t, now))
		}
		if rev != "" {
			if _, ok := msgs[rev]; !ok {
				msgs[rev] = ""
				revs = append(revs, rev)
			}
			pending = append(pending, entryRev{d, rev})
		}
	}

	// Commit messages are not part of 'svn list': fetch them for all the
	// revisions seen above with one 'svn log' call. Not fatal if it fails.
	if len(revs) > 0 {
		fn.svnMessages(revs, msgs)
		for _, p := range pending {
			p.node.Add("msg").Add(msgs[p.rev])
		}
	}

	if index != "" {
		// Read content of index.* or readme.*
		path := fn.Path
		fn.Path += "/" + index
		fn.Type = fileType(index)
		fn.svnFile()
		fn.Path = path
	}

	fn.Data = dd
	return nil
}

// svnMessages fills msgs with the commit message of each revision in revs,
// using a single 'svn log -c r1,r2,...' on the repository root. Only the first
// line of each message is kept, HTML-escaped, since it goes directly into
// directory listing templates.
func (fn *FNode) svnMessages(revs []string, msgs map[string]string) {
	b, err := exec.Command("svn", "log", "--xml", "-c", strings.Join(revs, ","), "file:///"+fn.Root).Output()
	if err != nil {
		log.Printf("svnMessages: %v", err)
		return
	}
	g := fromXML(b).Node("log")
	if g == nil {
		return
	}
	for _, n := range g.Out {
		if n.ThisString() != "logentry" {
			continue
		}
		msg := strings.TrimSpace(n.Node("msg").String())
		if i := strings.IndexByte(msg, '\n'); i != -1 {
			msg = strings.TrimSpace(msg[:i])
		}
		msgs[n.Node("@revision").String()] = html.EscapeString(msg)
	}
}

// ago returns a short, GitHub-like relative time ("3 days ago").
func ago(t, now time.Time) string {
	d := now.Sub(t)
	unit := func(n int, s string) string {
		if n == 1 {
			return "1 " + s + " ago"
		}
		return strconv.Itoa(n) + " " + s + "s ago"
	}
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return unit(int(d.Minutes()), "minute")
	case d < 24*time.Hour:
		return unit(int(d.Hours()), "hour")
	case d < 30*24*time.Hour:
		return unit(int(d.Hours()/24), "day")
	case d < 365*24*time.Hour:
		return unit(int(d.Hours()/(24*30)), "month")
	default:
		return unit(int(d.Hours()/(24*365)), "year")
	}
}

func (fn *FNode) svnLog() error {

	log.Printf("svnLog [%s] [%s] [%s]", fn.Root, fn.Path, fn.Revision)

	path := strings.TrimPrefix(fn.Path, "/")

	rev := fn.svnRev()

	var b []byte
	var err error

	if rev == "HEAD" {
		b, err = exec.Command("svn", "log", "-v", "--xml", "file:///"+fn.Root, path).Output()
	} else {
		b, err = exec.Command("svn", "log", "-r", rev, "-v", "--xml", "file:///"+fn.Root, path).Output()
	}

	if err != nil {
		log.Println("svnLog error", err.Error())
		return err
	}

	g := fromXML(b)

	if g == nil || g.Len() == 0 {
		log.Println("svnLog error, g empty")
		return errors.New("no svn log")
	}

	// Trace the path (it may have been moved)
	// Get all the revision numbers from the previous log, issue an svn info
	// and get the relative url

	for _, n := range g.Node("log").Out {

		rev := n.Node("@revision").String()

		b, err = exec.Command("svn", "info", "--xml", "-r", rev, "file:///"+fn.Root+"/"+fn.Path).Output()
		m := fromXML(b)

		rel := m.Lookup("info.entry.relative_url'").String()
		if len(rel) > 0 && rel[0] == '^' {
			rel = rel[1:]
		}
		n.Set("urlRel", rel)
		url := m.Lookup("info.entry.url").String()
		n.Set("url", url)
		n.Set("urlBase", url[7:len(url)-len(rel)])
	}

	fn.Data = g
	return err
}

// Info returns metadata on the path. When no revision is given, the latest one
// is taken. If a revision is specified, the path given can be either the current
// one if it exists (the function looks up the historical one) or the path that
// existed at the moment the revision was made.
//
// The command line tools svn and svnlook from the subversion distribution don't
// give all the required information that we need.
// 'svn info' needs an existing path in order to return info on old versions of
// that path. If a path doesn't exist anymore, specifying a revision will not help
// and no info is returned.
// 'svnlook info' on the other hand doesn't return info on paths, only on releases
// 'svnlook meta' is a modification that gives info on paths as they are at the time
// of the release. See https://github.com/rveen/subversion
func (fn *FNode) svnInfo() (*ogdl.Node, error) {

	path := fn.Path
	if path == "" {
		path = "."
	}

	rev := fn.svnRev()

	var b []byte
	var err error

	if rev == "HEAD" {
		b, err = exec.Command("svnlook", "meta", fn.Root, path).Output()
	} else {
		b, err = exec.Command("svnlook", "meta", "-r", rev, fn.Root, path).Output()
	}

	if err != nil {
		return nil, err
	}

	return ogdl.FromBytes(b), nil
}

// Return 'dir', 'file', 'document', 'data' or ""
func (fn *FNode) svnType() string {

	path := fn.Path
	if path == "" {
		path = "."
	}

	rev := fn.svnRev()

	var b []byte
	var err error

	if rev == "HEAD" {
		b, err = exec.Command("svnlook", "meta", fn.Root, path).Output()
	} else {
		b, err = exec.Command("svnlook", "meta", "-r", rev, fn.Root, path).Output()
	}

	if err != nil {
		log.Println("svnType: svnlook failed:", err)
		return ""
	}
	if strings.HasPrefix(string(b), "kind dir") {
		return "dir"
	}
	return fn.fileType()
}
