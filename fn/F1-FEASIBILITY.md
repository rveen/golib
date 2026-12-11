# Feasibility: browsing F1 repositories with fn

December 2026. Question: can `fn` (and through it gserver) browse F1
namespaces as it browses Subversion and Git repositories: files, directories
with their index, document sections, revisions after `@`, logs and the list
of refs? F1 is github.com/trukeio/F1, and it may be changed for this.

## Verdict

**Feasible, at moderate cost, through F1's native HTTP API.** F1's model is
close to Git's (refs, commits, trees, path history), which is the model `fn`'s
repository layer already serves; the work is mostly a third implementation
of the internal `vcs` interface (`revision`, `kind`, `file`, `dir`, `log`),
plus configuration and a few small additions to F1's API.

Two things differ from SVN and Git in kind, not in degree, and need decisions
first:

1. **F1 is a server, not a directory.** `fn` reads SVN and Git repositories
   on the local disk with command-line tools. An F1 namespace is read through
   `f1d`, over HTTP, with a token. `fn` needs a server URL and a credential,
   and it gains a network dependency.
2. **F1 is made for large files.** `fn` reads every file into memory, with a
   100 MB limit. For F1 namespaces of CAD data and media that limit will be
   hit; serving them well needs the streaming path `fn` does not have today.

Estimate: about 1.5 to 2.5 weeks of work for a complete first version (fn
backend, small F1 API additions, gserver configuration and streaming, tests).
A read-only first step without streaming and without per-entry commit
information is about a week.

## Why it is worth doing

- **Moving SVN content to F1.** F1 imports Subversion repositories with
  their full history (`f1d repo import-svn`) and has SVN-style namespaces.
  Sites such as the intranet serve SVN repositories through gserver today:
  documents rendered with the site's templates, sections, data files. If
  gserver can browse F1, those pages can move with the content.
- **F1's own viewer is a different thing.** `f1web` is a repository browser
  (files, history, diffs, administration). gserver renders repository
  content *as site pages*: Markdown through templates, `.ogdl` data, document
  sections addressed by URL. Both have a place.

## How fn would read an F1 namespace

| Route | Assessment |
|---|---|
| **Native HTTP API** with `pkg/f1client` | **Recommended.** Public, documented, what `f1web` uses. Standard library only (no new dependency tree for golib). Covers refs, files (streamed, with `Range` and `ETag`), listings (paged, with a `/` delimiter), path history and locks. Enforces F1's ACLs. |
| Read the namespace directory on disk | Not viable. The code is in F1's `internal/` packages, not importable. The format (CBOR objects, FastCDC chunks, zstd packs, a SQLite index) would have to be reimplemented. The server holds an exclusive `flock` on the repository, and GC can delete packs under a reader. |
| A public read-only package in F1 (since F1 may change) | Possible (F1 is pure Go: modernc SQLite, klauspost zstd), but it means opening a repository while `f1d` has it open: F1 would need a shared-read mode for its lock, `cache.db` and GC holds. It ties golib to F1's storage internals and bypasses F1's ACLs. Not worth it while the API serves. |
| A command-line tool, as `svnlook` | `f1d` has no read commands, and its offline commands refuse to run while the server holds the repository. Adding `f1 cat/ls/log` would only wrap the API in a process per call. |
| SVN or Git protocol | SVN access was evaluated and dropped (F1 ADR-0017). F1 serves Git over smart HTTP, but `fn`'s Git backend needs a local bare repository (`git cat-file`, `ls-tree`). |

## Mapping fn's repository layer onto F1

`fn` resolves a path inside a repository through five operations (`vcs.go`).
Each against the F1 API:

| fn operation | F1 API | Fit |
|---|---|---|
| `revision`: the part after `@` | Refs follow Git rules (`heads/main`, `tags/v1`); the API takes short names and full commit hashes (64 hex digits, BLAKE3). `Refs()` lists them. | Good. The Git backend's syntax carries over as is, including branch names with `/` (longest existing ref). Resolve once to a commit hash and use it for every later call, as for Git. **Gap:** abbreviated hashes are not accepted. |
| `kind`: file, directory or nothing | `Stat` (HEAD on the file) answers for files, with `F1-Kind`; on a directory it fails, so a directory takes a second call (a listing of `path/` with limit 1). | Workable; two requests per directory segment. **Small F1 addition:** a `kind` answer for directories in the same call. |
| `file`: the content | `Get`: a stream, with size, content type and `ETag`. | Good. Size is known before reading, so the 100 MB limit check is free. |
| `dir`: listing, and the index | `List` with delimiter `/`, paged (`Next`), entries with kind and size. | Good; pages must be followed. **Gap:** no last commit per entry; `f1web` makes one `Log(path, 1)` call per entry, in parallel, under a time limit. `fn` can do the same (as its Git backend bounds its own walk), but one server call is better. |
| `log`: history of a path | `Log`/`LogPage` with a path: hash, author, committer, time, message; served from the commit graph with path filters (F1 ADR-0015). | Partial. **Gaps:** commits carry no changed paths (gserver's log pages take the shape of `svn log -v`), and a path's history does not follow renames, so `urlRel` per entry cannot be computed. |
| `@refs` (Git only today) | `Refs()`; date and subject of each tip need one `Log(ref, 1)` each. | Good. |

Things F1 has that SVN and Git listings could show, at no cost: locks (who
holds a file and since when), content types stored at upload.

## F1 changes worth making

Ranked by value. All are additive to the native API.

1. **Last commit per entry in a listing** (`GET /tree/{ref}/{prefix}?last=1`).
   The server has the commit graph and the path filters; one request instead
   of one per entry, for `fn` and for `f1web` alike.
2. **Changed paths in log entries** (`?paths=1`): path and action (added,
   modified, deleted, renamed from). Gives gserver's log pages their full
   shape, and lets a client follow a file through renames.
3. **Kind of any path in one call**: HEAD on a directory answering
   `F1-Kind: dir` instead of an error.
4. **Abbreviated commit hashes** in ref resolution (unique prefix of 8 or
   more hex digits), as in Git, so URLs with a revision stay readable.
5. Optional: **acting for a user.** gserver authenticates its own users. With
   one service token, F1's ACLs apply to the token, and gserver's path ACLs
   decide what each user sees. If F1's per-path ACLs should apply per gserver
   user, F1 needs a trusted way for a service to act for a named principal
   (a token permission plus a header). Only needed if the two sets of users
   and ACLs should stay separate.

Not needed: SVN-style global revision numbers. `fn` handles revisions as
names, and Git's commit hashes already work in it.

## Changes on the golib and gserver side

- **An `f1` backend in `fn`** implementing `vcs`, about 400–500 lines plus
  tests. The shared navigation (`vcsNavigate`, index choice, documents,
  sections, data, `@` handling, the "directory resolves to its index" shape)
  is reused unchanged.
- **Addressing and credentials.** `fn` finds SVN and Git repositories by
  their marker files. For F1, a directory in the site containing a small
  mount file (say `f1.ogdl`: server URL and namespace) would mark a mount
  point the same way, and would work whether F1 runs on the same host or
  not. The token must not live in the site tree: gserver's configuration
  holds it per server URL, and hands `fn` a lookup function. That is one
  exported addition to `fn` (for example a package-level
  `F1Credentials func(url string) string`).
- **Remote access.** Per-request timeouts, as for the repository commands
  (`gitTimeout`, `svnTimeout`), a shared `http.Client`, and the caching
  already used for Git listings (results for a commit hash never change).
  Errors from F1 mapped onto `fn`'s not-found error, so gserver answers 404.
- **Large files.** The 100 MB in-memory limit is the first thing F1
  namespaces will hit. A streaming read (the `Open` API deferred in
  REVIEW.md) and its use in gserver's static handler turn F1's `Range` and
  `ETag` support into resumable, cacheable downloads. Without it, large
  files in F1 namespaces cannot be served by gserver.
- **Flat (S3-style) namespaces.** Keys are opaque, may contain `.`
  components, and `a` and `a/b` may both exist; none of that fits path
  navigation. Serve `layout = tree` namespaces only (the `svn` and `git`
  presets), and refuse flat ones with a clear error.

## Risks

- **A network dependency in page rendering.** A slow or unreachable F1
  server slows or fails gserver pages under the mount. Timeouts bound it;
  caching by commit hash softens it for repeated reads.
- **Two access-control systems.** With a service token, anyone gserver lets
  in sees what the token may read. Acceptable when the token is scoped to
  the namespaces mounted (F1 ACLs on a dedicated principal), but it must be
  a deliberate choice (see F1 change 5).
- **Latency per path segment.** Each segment inside a namespace costs one
  or two HTTP requests to resolve. Fine on one host or a LAN; noticeable
  over a WAN for deep paths. One API call that resolves a full path (kind of
  every component) would remove it, if it matters.
- **API stability.** golib would depend on `pkg/f1client`'s types and the
  `/api/v1` routes; both are F1's own public contract, versioned in the path.

## Suggested phases

1. **Read-only browsing, no F1 changes** (about a week): the `fn` backend on
   the current API, mount file and credentials, files below 100 MB,
   listings without commit information, logs without changed paths, `@refs`.
   Tests against an `httptest` server that answers like `f1d`, plus one
   integration test that starts `bin/f1d` when it is installed.
2. **F1 API additions 1–4** (2–4 days in F1), then commit information in
   listings and complete logs in `fn`.
3. **Streaming** in `fn` and in gserver's static handler (2–3 days), which
   also benefits large files in SVN and Git repositories.
4. Only if needed: acting for a user (F1 change 5), and one-call path
   resolution.

## Decisions needed

1. How a mount is declared: a mount file in the site tree (recommended), or
   mounts listed in gserver's configuration.
2. One service token per F1 server, or F1 acting for each gserver user.
3. Whether streaming of large files is part of the first version.
