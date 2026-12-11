package fn

// Browsing of bare Git repositories on the local disk, in the same way as
// Subversion repositories (see vcs.go), with the stock git command.
//
// Revision syntax. The revision starts after the first '@' in the path and
// is a branch, a tag, a full ref name (refs/heads/..., refs/tags/...), a
// commit ID (4 to 64 hex digits) or HEAD. Branch names may contain '/': the
// revision then extends over the following path parts, as far as the longest
// existing branch or tag; what follows is the path. So these are the same:
//
//	repo.git/@feature/x/docs/a.md
//	repo.git/docs@feature/x/a.md
//	repo.git/docs/a.md@feature/x
//	repo.git@feature/x/docs/a.md
//
// When a tag and a branch have the same name, the tag wins, as in git. A
// trailing '@' asks for the log, and repo.git/@refs for the list of branches
// and tags.
//
// The revision is resolved once, to a commit ID, which is used for all
// further commands of the request.

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rveen/ogdl/v2"
)

// gitListTimeout bounds the search for the last commit of each entry of a
// directory listing. Entries not found in time have no commit info.
var gitListTimeout = 3 * time.Second

// gitLogMax is the maximum number of commits returned by a log.
const gitLogMax = 1000

var hexRev = regexp.MustCompile(`^[0-9a-fA-F]{4,64}$`)

// gitGet resolves path inside the bare Git repository at fn.Root.
func (fn *FNode) gitGet(path string) error {
	fn.Root, _ = filepath.Abs(filepath.Clean(fn.Root))

	if strings.Trim(path, "/") == "@refs" {
		return fn.gitRefs()
	}
	return fn.vcsGet(path, &gitVCS{})
}

// gitVCS is a bare Git repository.
type gitVCS struct {
	commit string // fn.Revision resolved to a commit ID
}

// gitCommand returns a git command on the repository at root.
//
// safe.directory: repositories on a server usually belong to another user
// than the one running this code. git (2.46) does not check ownership when
// the repository is given with --git-dir, as here, but it would with -C or
// if that changes; the exception is limited to this repository.
// Pathspecs are literal: a path is never a glob or a :(magic) pathspec.
// Missing objects are never fetched from a promisor remote.
func gitCommand(ctx context.Context, root string, args ...string) *exec.Cmd {
	a := append([]string{"-c", "safe.directory=" + root, "--git-dir=" + root}, args...)
	cmd := exec.CommandContext(ctx, "git", a...)
	cmd.Env = append(os.Environ(),
		"GIT_LITERAL_PATHSPECS=1", "GIT_NO_LAZY_FETCH=1", "GIT_TERMINAL_PROMPT=0")
	return cmd
}

// gitTimeout bounds every git command but the listing walk, which has its
// own, shorter limit (gitListTimeout).
var gitTimeout = 30 * time.Second

func gitOutput(root string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	return gitCommand(ctx, root, args...).Output()
}

// gitRefNames returns the branches and tags of the repository: each by its
// full name, and by its short name. A short name that is both a tag and a
// branch is the tag, as in git.
func gitRefNames(root string) (map[string]string, error) {
	b, err := gitOutput(root, "for-each-ref", "--format=%(refname)", "refs/heads", "refs/tags")
	if err != nil {
		return nil, err
	}
	refs := map[string]string{}
	for _, full := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if full == "" {
			continue
		}
		refs[full] = full
		if short, ok := strings.CutPrefix(full, "refs/tags/"); ok {
			refs[short] = full
		} else if short, ok := strings.CutPrefix(full, "refs/heads/"); ok {
			if _, taken := refs[short]; !taken || !strings.HasPrefix(refs[short], "refs/tags/") {
				refs[short] = full
			}
		}
	}
	return refs, nil
}

// revision finds the revision in fn.parts (see the syntax at the top of this
// file), removes it from them and resolves it to a commit ID. Without a
// revision, HEAD is taken.
func (g *gitVCS) revision(fn *FNode) error {

	name := "HEAD"

	for i, part := range fn.parts {
		n := strings.IndexByte(part, '@')
		if n == -1 {
			continue
		}
		rev := part[n+1:]
		rest := fn.parts[i+1:]
		used := 0

		if rev != "" {
			refs, err := gitRefNames(fn.Root)
			if err != nil {
				return err
			}
			found := false
			for k := len(rest); k >= 0; k-- {
				cand := rev
				if k > 0 {
					cand += "/" + strings.Join(rest[:k], "/")
				}
				if full, ok := refs[cand]; ok {
					name, used, found = full, k, true
					break
				}
			}
			if !found {
				if rev != "HEAD" && !hexRev.MatchString(rev) {
					return notFound("404 (no such revision: " + rev + ")")
				}
				name = rev
			}
			fn.Revision = strings.Join(append([]string{rev}, rest[:used]...), "/")
		}

		parts := append([]string{}, fn.parts[:i]...)
		if part[:n] != "" {
			parts = append(parts, part[:n])
		}
		fn.parts = append(parts, rest[used:]...)
		break
	}

	b, err := gitOutput(fn.Root, "rev-parse", "--verify", "-q", "--end-of-options", name+"^{commit}")
	if err != nil {
		if fn.Revision == "" {
			return notFound("404 (empty repository)")
		}
		return notFound("404 (no such revision: " + fn.Revision + ")")
	}
	g.commit = strings.TrimSpace(string(b))
	return nil
}

// object returns the object name of fn.Path at the commit: commit:path.
func (g *gitVCS) object(fn *FNode) string {
	return g.commit + ":" + strings.Trim(fn.Path, "/")
}

func (g *gitVCS) kind(fn *FNode) string {
	b, err := gitOutput(fn.Root, "cat-file", "-t", g.object(fn))
	if err != nil {
		return ""
	}
	switch strings.TrimSpace(string(b)) {
	case "tree":
		return "dir"
	case "blob":
		return fn.fileType()
	}
	return ""
}

func (g *gitVCS) file(fn *FNode) error {

	const maxGitFileSize = 100 * 1024 * 1024 // 100 MB

	obj := g.object(fn)

	b, err := gitOutput(fn.Root, "cat-file", "-s", obj)
	if err != nil {
		return err
	}
	if n, _ := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); n > maxGitFileSize {
		return fmt.Errorf("git file too large to serve: %d bytes (limit %d)", n, maxGitFileSize)
	}

	fn.Content, err = gitOutput(fn.Root, "cat-file", "blob", obj)
	return err
}

// gitEntry is an entry of a tree, from 'git ls-tree -l'.
type gitEntry struct {
	mode, typ, size, name string
}

func (g *gitVCS) dir(fn *FNode) error {

	b, err := gitOutput(fn.Root, "ls-tree", "-l", "-z", g.object(fn))
	if err != nil {
		return err
	}

	var entries []gitEntry
	var files []string
	for _, rec := range strings.Split(string(b), "\x00") {
		// <mode> SP <type> SP <object> SP+ <size> TAB <name>
		meta, name, ok := strings.Cut(rec, "\t")
		if !ok {
			continue
		}
		f := strings.Fields(meta)
		if len(f) != 4 {
			continue
		}
		e := gitEntry{mode: f[0], typ: f[1], size: f[3], name: name}
		entries = append(entries, e)
		if e.typ == "blob" {
			files = append(files, name)
		}
	}
	index := chooseIndex(files)

	dirPath := strings.Trim(fn.Path, "/")
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.name != index {
			names = append(names, e.name)
		}
	}
	commits := g.lastCommits(fn.Root, dirPath, names)

	dd := ogdl.New(nil)
	now := time.Now()

	for _, e := range entries {
		if e.name == index {
			continue // shown as the page content, not in the list
		}
		d := dd.Add(e.name)
		d.Add("name").Add(e.name)
		switch e.typ {
		case "tree":
			d.Add("type").Add("dir")
		case "commit":
			d.Add("type").Add("submodule")
		default:
			d.Add("type").Add("file")
			d.Add("size").Add(e.size)
		}

		c, ok := commits[e.name]
		if !ok {
			continue
		}
		d.Add("revision").Add(c.rev)
		d.Add("author").Add(c.author)
		d.Add("date").Add(c.date.Local().Format("2006-01-02"))
		d.Add("age").Add(ago(c.date, now))
		d.Add("msg").Add(html.EscapeString(c.subject))
	}

	if index != "" {
		// The node becomes the index, as on the plain file system: Path
		// names the index file, Type is its type, and the listing stays in
		// Data. The caller tells a readme (a listing with a text) from an
		// index (the page itself) by the file name.
		dir := fn.Path
		fn.Path = strings.TrimSuffix(dir, "/") + "/" + index
		fn.Type = fileType(index)
		if err := g.file(fn); err != nil {
			fn.Path, fn.Type = dir, "dir"
			return err
		}
	}

	fn.Data = dd
	return nil
}

// gitCommit is the last commit that changed an entry of a directory.
type gitCommit struct {
	rev, author, subject string
	date                 time.Time
}

// The last commits of the entries of a directory never change for a given
// commit ID, so they are kept, without expiry, for gitListCacheMax listings.
const gitListCacheMax = 512

var gitListCache = struct {
	sync.Mutex
	m map[string]map[string]gitCommit
}{m: map[string]map[string]gitCommit{}}

// lastCommits returns the last commit that changed each of the entries
// (names) of the directory dir, at g.commit.
//
// Git does not store this: it is found with a single walk through the
// history of the directory, which stops as soon as all the entries have been
// seen, or after gitListTimeout. Only complete results are cached.
func (g *gitVCS) lastCommits(root, dir string, names []string) map[string]gitCommit {

	key := root + "\x00" + g.commit + "\x00" + dir

	gitListCache.Lock()
	cached, ok := gitListCache.m[key]
	gitListCache.Unlock()
	if ok {
		return cached
	}

	result := map[string]gitCommit{}
	if len(names) == 0 {
		return result
	}
	wanted := make(map[string]bool, len(names))
	for _, n := range names {
		wanted[n] = true
	}

	ctx, cancel := context.WithTimeout(context.Background(), gitListTimeout)
	defer cancel()

	args := []string{"log", "-z", "--no-renames", "--name-only",
		"--format=%x01%H%x1f%an%x1f%cI%x1f%B", g.commit}
	if dir != "" {
		args = append(args, "--", dir)
	}
	cmd := gitCommand(ctx, root, args...)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return result
	}
	if err := cmd.Start(); err != nil {
		return result
	}

	prefix := ""
	if dir != "" {
		prefix = dir + "/"
	}

	r := bufio.NewReader(out)
	for len(result) < len(wanted) {
		rec, err := r.ReadBytes(0x01)
		rec = bytes.TrimSuffix(rec, []byte{0x01})
		if len(rec) > 0 {
			// <hash> US <author> US <date> US <message> NUL <name> NUL ...
			header, names, _ := bytes.Cut(rec, []byte{0})
			f := strings.SplitN(string(header), "\x1f", 4)
			if len(f) == 4 {
				t, _ := time.Parse(time.RFC3339, f[2])
				// The first line of the message, as in SVN listings.
				subject, _, _ := strings.Cut(strings.TrimSpace(f[3]), "\n")
				c := gitCommit{rev: f[0], author: f[1], date: t, subject: strings.TrimSpace(subject)}
				for _, name := range bytes.Split(names, []byte{0}) {
					p := strings.TrimPrefix(strings.TrimLeft(string(name), "\n"), prefix)
					entry, _, _ := strings.Cut(p, "/")
					if _, seen := result[entry]; wanted[entry] && !seen {
						result[entry] = c
					}
				}
			}
		}
		if err != nil {
			break
		}
	}

	// Stop git if it is still walking the history.
	cancel()
	io.Copy(io.Discard, out)
	cmd.Wait()

	if len(result) == len(wanted) {
		gitListCache.Lock()
		if len(gitListCache.m) >= gitListCacheMax {
			gitListCache.m = map[string]map[string]gitCommit{}
		}
		gitListCache.m[key] = result
		gitListCache.Unlock()
	} else if ctx.Err() != nil {
		log.Printf("git listing of %s:%s: last commits incomplete after %v", root, dir, gitListTimeout)
	}
	return result
}

// log puts the history of fn.Path, up to the commit, into fn.Data, with the
// structure of 'svn log -v --xml' (see svnLog). The history of a file
// follows its renames, and each entry has the file's path at that commit
// in urlRel.
func (g *gitVCS) log(fn *FNode) error {

	path := strings.Trim(fn.Path, "/")

	isFile := false
	if path != "" {
		fn.Type = g.kind(fn)
		isFile = fn.Type != "dir" && fn.Type != ""
		fn.Type = "log"
	}

	args := []string{"log", "-z", "--name-status", "-n", strconv.Itoa(gitLogMax),
		"--format=%x01%H%x1f%an%x1f%cI%x1f%B%x1e"}
	if isFile {
		args = append(args, "--follow")
	}
	args = append(args, g.commit)
	if path != "" {
		args = append(args, "--", path)
	}

	b, err := gitOutput(fn.Root, args...)
	if err != nil {
		return err
	}

	g0 := ogdl.New(nil)
	lg := g0.Add("log")

	for _, rec := range bytes.Split(b, []byte{0x01}) {
		header, changes, ok := bytes.Cut(rec, []byte{0x1e})
		if !ok {
			continue
		}
		f := strings.SplitN(string(header), "\x1f", 4)
		if len(f) != 4 {
			continue
		}

		e := lg.Add("logentry")
		e.Add("@revision").Add(f[0])
		e.Add("author").Add(f[1])
		e.Add("date").Add(f[2])

		// <status> NUL <path> NUL, or for renames and copies
		// <status> NUL <old path> NUL <new path> NUL
		rel := path
		paths := e.Add("paths")
		tok := strings.Split(strings.Trim(string(changes), "\x00\n"), "\x00")
		for i := 0; i < len(tok); i++ {
			status := strings.TrimLeft(tok[i], "\n")
			if status == "" || i+1 >= len(tok) {
				continue
			}
			p := paths.Add("path")
			p.Add("@action").Add(status[:1])
			p.Add("@kind").Add("file")
			from := ""
			if status[0] == 'R' || status[0] == 'C' {
				from = tok[i+1]
				i++
				if i+1 >= len(tok) {
					break
				}
				p.Add("@copyfrom_path").Add("/" + from)
			}
			to := tok[i+1]
			i++
			p.Add("/" + to)
			if isFile {
				rel = to
			}
		}

		e.Add("msg").Add(strings.TrimSpace(f[3]))
		e.Set("urlRel", "/"+rel)
		e.Set("url", "file://"+fn.Root+"/"+rel)
		e.Set("urlBase", fn.Root)
	}

	if lg.Len() == 0 {
		return errors.New("no git log")
	}

	fn.Data = g0
	return nil
}

// gitInfo returns metadata on fn.Path at its revision, like svnInfo: kind,
// size (files only), and the revision (commit ID), author, date and message
// of the last commit that changed the path.
func (fn *FNode) gitInfo() (*ogdl.Node, error) {

	fn.Root, _ = filepath.Abs(filepath.Clean(fn.Root))

	g := &gitVCS{}
	path := fn.Path
	fn.parts = nil
	if rev := fn.Revision; rev != "" {
		fn.parts = []string{"@" + rev}
	}
	if err := g.revision(fn); err != nil {
		return nil, err
	}
	fn.Path = path

	kind := g.kind(fn)
	if kind == "" {
		return nil, notFound("404 (no such path: " + path + ")")
	}

	r := ogdl.New(nil)
	if kind == "dir" {
		r.Add("kind").Add("dir")
	} else {
		r.Add("kind").Add("file")
		b, err := gitOutput(fn.Root, "cat-file", "-s", g.object(fn))
		if err != nil {
			return nil, err
		}
		r.Add("size").Add(strings.TrimSpace(string(b)))
	}

	args := []string{"log", "-1", "--format=%H%x1f%an%x1f%cI%x1f%B", g.commit}
	if p := strings.Trim(path, "/"); p != "" {
		args = append(args, "--", p)
	}
	b, err := gitOutput(fn.Root, args...)
	if err != nil {
		return nil, err
	}
	f := strings.SplitN(string(b), "\x1f", 4)
	if len(f) != 4 {
		return r, nil
	}
	r.Add("revision").Add(f[0])
	r.Add("author").Add(f[1])
	date := f[2]
	if t, err := time.Parse(time.RFC3339, date); err == nil {
		date = t.Local().Format("2006-01-02 15:04:05 -0700")
	}
	r.Add("date").Add(date)
	r.Add("message").Add(strings.TrimSpace(f[3]))
	return r, nil
}

// gitRefs lists the branches and tags (path @refs) in fn.Data, with
// fn.Type "refs". Each has name, type (branch or tag), revision (the commit
// ID), date, age and msg (the subject, HTML-escaped), and default for the
// branch that HEAD points to.
func (fn *FNode) gitRefs() error {

	b, err := gitOutput(fn.Root, "for-each-ref",
		"--format=%(refname)%1f%(if)%(*objectname)%(then)%(*objectname)%(else)%(objectname)%(end)%1f%(creatordate:iso-strict)%1f%(subject)",
		"refs/heads", "refs/tags")
	if err != nil {
		return err
	}
	head, _ := gitOutput(fn.Root, "symbolic-ref", "-q", "HEAD")
	defaultRef := strings.TrimSpace(string(head))

	dd := ogdl.New(nil)
	now := time.Now()

	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Split(line, "\x1f")
		if len(f) != 4 {
			continue
		}
		typ, name := "branch", strings.TrimPrefix(f[0], "refs/heads/")
		if short, ok := strings.CutPrefix(f[0], "refs/tags/"); ok {
			typ, name = "tag", short
		}
		d := dd.Add(name)
		d.Add("name").Add(name)
		d.Add("type").Add(typ)
		d.Add("revision").Add(f[1])
		if t, err := time.Parse(time.RFC3339, f[2]); err == nil {
			d.Add("date").Add(t.Local().Format("2006-01-02"))
			d.Add("age").Add(ago(t, now))
		}
		d.Add("msg").Add(html.EscapeString(f[3]))
		if f[0] == defaultRef {
			d.Add("default").Add("true")
		}
	}

	fn.Path = ""
	fn.Revision = ""
	fn.Type = "refs"
	fn.Data = dd
	return nil
}
