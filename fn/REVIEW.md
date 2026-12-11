# Review of package fn

December 2026. Read against its callers: mainly gserver, also
trukeio/trukenet/server (imports fn directly), trukeio/intranet (vendors gserver
v3 and fn) and golib's nomo and altium plugins (through fn/httphook).

## Verdict

The path-resolution rules are well thought out, and the recent fixes are
documented and have regression tests. The weak point is the API: one mutable
struct is the configuration, the walk state and the result at once; the
result type is a plain string whose shape depends on the backend; and errors
were recognised by their text. Most defects below, and most of gserver's
workarounds, come from that.

Since every caller is in the same owner's code, breaking changes are cheap
(update trukenet, re-vendor intranet). No compatibility layer or v2 module is
needed, but a full redesign also buys little. Recommendation: fix the
defects, and change the API only where it keeps causing bugs (see "API
changes worth making").

## Challenging the API

| Problem | Evidence |
|---|---|
| `FNode` mixes configuration (`Root`, `RootFs`), walk state (`parts`, `n`) and result (`Path`, `Type`, `Data`, `Document`, `Content`, `Params`, `Revision`) | Every caller copies the root before `Get` (gserver `request.go:58`, the "Achtung!!" comment; `statichandler.go:52`; `dynhandler.go:60`; both plugins). `Get` does not reset fields, so a reused node keeps the old `Document` and `Params`. A `Get` inside a repository overwrites `Root` with the repository path (the altium plugin works around this). httphook hands interceptors the shared `srv.Root` (`dynhandler.go:80`): one `root.Get()` in a plugin is a data race on every request. |
| `Type` is a plain string whose shape depends on the backend | On disk, a directory with a readme is `"document"` with `Path` on `readme.md`; in a repository it is `"document_dir"` with `Path` on the directory. The disk listing includes the index file, the repository listing leaves it out. gserver patches this (`request.go:374`, `isDirType`). `"data_dir"` exists but gserver does not handle it. |
| `Path` means three things | An absolute OS path (`New`), a `/`-rooted relative path (`NewFS`), a repository-relative path (Git/SVN). `Revision` is the name typed, not the resolved commit. |
| Errors recognised by their text | Callers matched "404" in the message; gserver's static handler answers 500 for every error, not-found included, and sends the error text to the client (`statichandler.go:61,88`). **Fixed in fn**, see below; gserver still has to use it. |
| No cancellation, no streaming | `Get` takes no context; content is always read fully into memory (up to 100 MB). |
| Unused code | `Put` is exported and only returns "not implemented". `svnInfo` and `gitInfo` (about 110 lines) are used only by tests. |
| HTML escaping in the data layer | Commit messages are escaped in listings (`git.go`, `svn.go` `svnMessages`) but raw in logs. File names are never escaped. Escaping belongs to the renderer; at least the contract should be one rule. |

A better design, if ever wanted: an immutable root with
`Get(ctx, path) (*Node, error)` returning a fresh value, typed constants for
the node types, one result shape for every backend, `Path` always relative
to the root.

## Defects

Each was confirmed by running the package, not only by reading it.

| # | Severity | Defect | Status |
|---|---|---|---|
| 1 | High if a site lives in a repository | The "no segment starting with `.`" rule only covered segments walked on disk. `repo.git/.conf/config.ogdl` was served while the same path on disk was refused (gserver keeps site configuration in `.conf/`). The `_name_end` and `~` wildcards copied unchecked segments into `Params`. | Fixed: every segment is checked before the walk. |
| 2 | Medium | Any entry starting with `_` was a wildcard *directory*, files included. With a `_header.htm` partial beside an index, `missing.js` failed with "open /abs/path/_header.htm: not a directory": no 404, and an absolute path leaked to the client by gserver's static handler. | Fixed: only directories are wildcards. |
| 3 | Medium | `GetRaw` sets `Type` to `"file"` even for directories and on error, so the check `f.Type == "dir"` in `formats/nomo/plugin/plugin.go:63` is never true. | Fixed: a directory without an index stays `"dir"`; on error `Type` is left as found. |
| 4 | Medium | Inside repositories, `GetRaw` and `GetMeta` were ignored: `GetMeta` read the whole file, which gserver's static handler then read again. | Fixed. |
| 5 | Medium (performance, denial of service) | `svnLog` launched one `svn info` per log entry, with no limit; no svn command had a timeout. | Fixed: renames traced from the copy information `svn log -v` already gives, `--limit 1000`, 30 s timeout on every svn and git command. |
| 6 | Low | A repository directory with `index.ogdl` comes back as `"data_dir"` with its listing replaced by the index data; gserver has no `"data_dir"` case and serves the raw bytes with an empty MIME type. Likewise `index.html` in a repository comes back as `"file_dir"`, served as raw bytes with no MIME type. | Fixed with API change 2: the node is the index file, of its own type. |
| 7 | Low | `svnMessages` built `"file:///"+root` by hand (no escaping). | Fixed: uses `svnURL`. Did not reproduce with a space; `%` or `#` untested. |
| 8 | Low | `svnDir` ignored an error reading the index; Git returned it. | Fixed. |
| 9 | Low | A directory in an embedded `fs.FS` that looked like a repository was handed to `svnlook`/`git` with a path relative to the working directory. | Fixed: repositories are recognised on disk only. |
| 10 | Low | The library logged every SVN request (three lines per file). | Fixed: debug logging removed; two real degradations still log (missing commit messages, incomplete Git listing). |
| 11 | Low | `fileType` was case-sensitive while the index choice is not: `README.MD` was chosen as the readme, then served raw. | Fixed. |
| 12 | Low | A section that does not exist (`doc/no-such-section`) answers with an empty document and no error, so gserver serves an empty page with 200. The same for a missing key in a data file. | Fixed: both are 404s. `document.HasPart` added (Part unchanged). |

### Found in gserver

| Severity | Defect | Status |
|---|---|---|
| High if the static handler serves a tree with repositories | `staticHandler` streamed `os.Open(file.Path)` when `Type == "file"` and `RootFs == nil`. Inside a repository `Path` is repository-relative (`/etc/passwd` for a file committed at `etc/passwd`), so it opened that path on the host. Confirmed: the old handler served the host file. | Fixed in gserver `5a3db58` (merged `9c2ca99`): streams only a file on disk under the site root. |
| Medium | Static handler answered 500 for every error, missing files included, with the error text as the body. Repository files also failed: the full read reused the node `GetMeta` had moved into the repository. | Fixed in the same commit: 404 when `errors.Is(err, fs.ErrNotExist)`, 500 otherwise, details logged only; full read from a fresh node. Needs golib `76a1537` or later (gserver bumped in `6c494ca`). |
| Low | `Process` has no `"data_dir"` case (#6). | Gone with #6: fn no longer produces `*_dir` types. `urlBase` recognises a repository directory resolved to its index (gserver branch `repo-dir-shape`). |
| Low | Interceptors got the shared `srv.Root`: a `Get` on it from a plugin changed it for every request at once. | Fixed on gserver branch `interceptor-root-copy`: each interceptor gets its own copy. |

## Structure and performance

- Done: repositories are detected by looking up their marker files, not by
  reading every directory on the path. An unmatched segment scans names and
  types only (`readDir`), and builds the full listing (an lstat per entry)
  only when it falls back to the index. `~` checks for `_tilde` directly.
  `BenchmarkGet`, 2,000-file directory, median of 3:

  | Request | Before | After |
  |---|---|---|
  | Missing asset | 4.9 ms, 2.4 MB | 0.39 ms, 0.26 MB |
  | Wildcard match | 5.5 ms | 0.45 ms |
  | File in the directory | 0.53 ms | 4.3 µs |
  | Deep path (5 levels) | 19.9 µs | 18.5 µs |

- Not done, not needed now: each primitive (`file`, `stat`, `dir`) repeats an `if RootFs != nil` branch;
  a small internal backend interface removes the duplication.
- `get()` is about 200 lines of returns inside a switch inside a loop.
  Split into step functions only alongside other work: the rules it encodes
  (index fallback, tilde, wildcards) carry many hard-won fixes.

## Tests

- Done: `TestGetDataSubPath` failed in one checkout because an empty,
  untracked `test/data/` directory hid `data.ogdl`; the directory is
  removed. The precedence is real: an existing directory wins over a file
  found by adding an extension.
- Done: `get_test.go` was all skipped, asserted nothing and used an absolute
  path. It now asserts, and uses only fixtures tracked in git, found beside
  the source. The SVN tests no longer use an absolute path either.
- `review_regress_test.go` covers the fixes above.

## API changes worth making

1. Done: every `Get` starts afresh. No field from an earlier `Get` on the
   same node carries over, and a `Get` after one into a repository starts
   from the original root again. After a `Get` into a repository, `Root`
   still names the repository: gserver's static handler relies on that to
   tell repository nodes apart. Callers sharing one root between requests
   must still copy it, since `Get` writes to the node.
2. Done: one result shape for "directory with an index" on disk and in
   repositories. The node is the index file (`Path` names it, `Type` is its
   type) with the listing in `Data`. gserver tells a readme from an index by
   the file name: `readme.*` gets the `document_dir` template, `index.*` is
   the page itself. Before, a repository gave `"<type>_dir"` on the
   directory, so `index.md` got `document_dir`, and `index.html` and
   `index.ogdl` were served as raw bytes with no MIME type.

   Visible change: a repository directory with an `index.md` now renders
   with the `document` template, as on disk, instead of `document_dir`.
   Directories with a `README.md` keep `document_dir`. One difference
   remains: a repository listing leaves out the index file, the disk
   listing includes it.

Not worth it now: the root/node split, typed constants, `Open`/streaming,
`GetContext`, rewriting `get()`. Revisit only on a concrete need (large files
served from repositories, hung repository commands).

## Other callers

trukeio/trukenet/server imports fn directly and trukeio/intranet vendors
gserver v3 and fn; both still use golib from before these fixes. Bump or
re-vendor them to get the path checks and the static handler fix.
