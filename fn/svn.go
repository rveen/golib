package fn

import (
	"errors"
	"fmt"
	"html"
	"log"
	"net/url"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/rveen/ogdl/v2"
)

// svnGet resolves path inside the Subversion repository at fn.Root.
func (fn *FNode) svnGet(path string) error {
	return fn.vcsGet(path, svnVCS{})
}

// svnVCS is a bare Subversion repository, read with svnlook and svn.
type svnVCS struct{}

// revision: part@rev at any place in the path defines the revision, a
// number or HEAD. The part keeps what is before the '@'.
func (svnVCS) revision(fn *FNode) error {
	for i, part := range fn.parts {
		if n := strings.IndexByte(part, '@'); n != -1 {
			fn.parts[i] = part[:n]
			fn.Revision = part[n+1:]
			break
		}
	}
	return nil
}

func (svnVCS) kind(fn *FNode) string { return fn.svnType() }
func (svnVCS) file(fn *FNode) error  { return fn.svnFile() }
func (svnVCS) dir(fn *FNode) error   { return fn.svnDir() }
func (svnVCS) log(fn *FNode) error   { return fn.svnLog() }

// svnRev returns the effective SVN revision string for use in svnlook/svn commands.
// An empty revision is normalized to "HEAD".
func (fn *FNode) svnRev() string {
	if fn.Revision == "" {
		return "HEAD"
	}
	return fn.Revision
}

// svnURL returns the file:// URL of path in the repository, with the
// effective revision as peg revision: path is looked up as it was in that
// revision, so paths that were later moved or deleted are still found.
func (fn *FNode) svnURL(path string) string {
	p := strings.TrimSuffix(filepath.ToSlash(fn.Root), "/")
	if path = strings.Trim(path, "/"); path != "" && path != "." {
		p += "/" + path
	}
	u := url.URL{Scheme: "file", Path: p}
	return u.String() + "@" + fn.svnRev()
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

	b, err := exec.Command("svn", "list", "--xml", fn.svnURL(path)).Output()

	if err != nil {
		return err
	}

	g := fromXML(b)
	g = g.Lookup("lists.list")
	dd := ogdl.New(nil)

	// Pick this directory's index.* or readme.*. It must be chosen before
	// walking the list: 'svn list' sorts by byte order, so README.md comes
	// before index.md.
	var files []string
	for _, e := range g.Out {
		if e.ThisString() == "entry" && e.Node("@kind").String() != "dir" {
			files = append(files, e.Node("name").String())
		}
	}
	index := chooseIndex(files)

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

	rev := fn.svnRev()

	// The path is taken as it was in rev (peg revision), so the log of a path
	// that was later moved or deleted is still available.
	args := []string{"log", "-v", "--xml"}
	if rev != "HEAD" {
		args = append(args, "-r", rev)
	}
	args = append(args, fn.svnURL(fn.Path))

	b, err := exec.Command("svn", args...).Output()
	if err != nil {
		log.Println("svnLog error", err.Error())
		return err
	}

	g := fromXML(b)

	if g == nil || g.Node("log") == nil || g.Node("log").Len() == 0 {
		log.Println("svnLog error, g empty")
		return errors.New("no svn log")
	}

	// Trace the path (it may have been moved): for each revision in the log,
	// ask where the path was at that revision.

	for _, n := range g.Node("log").Out {

		r := n.Node("@revision").String()
		if r == "" {
			continue
		}

		b, err := exec.Command("svn", "info", "--xml", "-r", r, fn.svnURL(fn.Path)).Output()
		if err != nil {
			log.Printf("svnLog: no info for r%s: %v", r, err)
			continue
		}
		e := fromXML(b).Lookup("info.entry")
		if e == nil {
			continue
		}

		rel := e.Node("relative_url").String()
		rel = strings.TrimPrefix(rel, "^")
		n.Set("urlRel", rel)
		n.Set("url", e.Node("url").String())
		n.Set("urlBase", strings.TrimPrefix(e.Lookup("repository.root").String(), "file://"))
	}

	fn.Data = g
	return nil
}

// svnInfo returns metadata on the path as it was in fn.Revision (HEAD if not
// set), including paths that were later moved or deleted:
//
//	kind      file or dir
//	size      size in bytes (files only)
//	revision  the last revision that changed the path (at or before fn.Revision)
//	author    author of that revision
//	date      date of that revision, local time, "2006-01-02 15:04:05 -0700"
//	message   log message of that revision
//
// It uses only the stock svn and svnlook tools: 'svn info' with a peg revision
// for the path, and 'svnlook log' for the message of its last change.
func (fn *FNode) svnInfo() (*ogdl.Node, error) {

	b, err := exec.Command("svn", "info", "--xml", fn.svnURL(fn.Path)).Output()
	if err != nil {
		return nil, err
	}

	e := fromXML(b).Lookup("info.entry")
	if e == nil {
		return nil, errors.New("svnInfo: unexpected svn info output")
	}

	g := ogdl.New(nil)
	kind := e.Node("@kind").String()
	g.Add("kind").Add(kind)
	if kind == "file" {
		g.Add("size").Add(e.Node("@size").String())
	}

	c := e.Node("commit")
	if c == nil {
		return g, nil
	}
	rev := c.Node("@revision").String()
	g.Add("revision").Add(rev)
	g.Add("author").Add(c.Node("author").String())
	date := c.Node("date").String()
	if t, err := time.Parse(time.RFC3339Nano, date); err == nil {
		date = t.Local().Format("2006-01-02 15:04:05 -0700")
	}
	g.Add("date").Add(date)

	msg, err := exec.Command("svnlook", "log", "-r", rev, fn.Root).Output()
	if err != nil {
		return nil, err
	}
	g.Add("message").Add(strings.TrimRight(string(msg), "\n"))

	return g, nil
}

// Return 'dir', 'file', 'document', 'data' or ""
//
// 'svnlook filesize' succeeds on files, fails with E160017 ("not a file") on
// directories and with E160013 on paths that don't exist.
func (fn *FNode) svnType() string {

	path := fn.Path
	if path == "" {
		path = "."
	}

	args := []string{"filesize"}
	if rev := fn.svnRev(); rev != "HEAD" {
		args = append(args, "-r", rev)
	}
	args = append(args, fn.Root, path)

	out, err := exec.Command("svnlook", args...).CombinedOutput()
	if err != nil {
		if strings.Contains(string(out), "E160017") {
			return "dir"
		}
		log.Println("svnType:", strings.TrimSpace(string(out)))
		return ""
	}
	return fn.fileType()
}
