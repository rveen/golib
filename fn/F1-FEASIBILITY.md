# Feasibility: browsing F1 repositories with fn

December 2026. Question: can `fn` (and through it gserver) browse F1
namespaces as it browses Subversion and Git repositories: files, directories
with their index, document sections, revisions after `@`, logs and the list
of refs? F1 is github.com/trukeio/F1, and it may be changed for this.

## Verdict

**Feasible, through a thin read-only Go API in F1 over the repository
directory: no HTTP, isolated from F1's internals, enforcing F1's access
rules, and needing only read access to files that hold no secrets.** It keeps
the style of the SVN and Git backends (local, on disk, no server URL, no
token), and F1's model (refs, commits, trees, path history) is close to
Git's, which `fn`'s repository layer already serves.

Decided (see "Decisions"): gserver and F1 share users and groups, so F1's
rules apply per gserver user; gserver may run as a different OS user than
`f1d`; streaming of large files is part of the first version.

Estimate: about 1.5 to 2 weeks in F1 (a reader that needs no SQLite, an
access-rule snapshot, readable file modes, the package, tests while the
server writes and collects garbage) and about 1.5 weeks in golib and
gserver (the backend, groups at login, streaming).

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

## Why a namespace is not read like an SVN or Git directory today

An F1 namespace is a directory (`<data_dir>/repos/<ns>/`: `f1repo.toml`,
`refs`, `refs.log`, `locks`, `packs/`, `cache.db`), as an SVN or a bare Git
repository is. What F1 lacks is a reader for it that works next to the
running server:

- SVN has `svnlook`, Git has `git cat-file`, `ls-tree` and `log`; both read
  the repository directly while the server runs. `fn` uses them.
- F1's content is CBOR objects in zstd packs, chunked, with a SQLite index.
  Only `f1d` reads it: the code is in F1's `internal/` packages, which other
  modules cannot import; the server holds an exclusive `flock` on the
  repository; offline commands refuse to run while it does; and GC can
  delete packs under a reader.
- Everything is private to `f1d`'s user: directories `0700`, files `0600`.

The design below closes that gap in F1.

## Design: `pkg/f1local`

A public package in F1, the only part of F1 that golib imports. A sketch:

```go
repo, err := f1local.Open(dataDir, "design")   // read-only; checks the format version
defer repo.Close()

view := repo.As("user:rolf", []string{"group:eng"}) // every call is checked against F1's ACLs

commit, err := view.Resolve(ctx, "main")        // ref (short or full), tag, commit hash
info, err := view.Stat(ctx, commit, "docs/a.md") // files and directories: kind, size, content type
rc, info, err := view.Open(ctx, commit, path)   // a stream (io.ReadSeekCloser)
items, err := view.List(ctx, commit, "docs", f1local.WithLastCommit)
log, err := view.Log(ctx, commit, path, skip, limit) // with changed paths per commit
refs, err := view.Refs(ctx)                     // with the tip commit of each
locks, err := view.Locks(ctx)
```

- **Isolation.** The types are `pkg/f1client`'s (`FileInfo`, `ListItem`,
  `Commit`, `Ref`, `Lock`), plus what this use needs (last commit per entry,
  changed paths). The local package and the HTTP client then share one
  contract: `fn` can take either behind one interface, so F1 on another host
  is a small step later, not a second design.
- **What it reads, and only that:** `f1repo.toml`, `refs`, `locks`, the
  packs, and an access-rule snapshot (below). Plain files, opened read-only.
  **Never `server.db`**, which holds S3 secret keys in plain text (SigV4
  needs the secret itself) and token hashes, **and never `cache.db`**, so no
  SQLite, no write access to WAL files, and no SQLite in gserver's binary.
- **Objects without `cache.db`.** Every pack ends with its own index, sorted
  by hash (`doc/format.md` §5). The reader maps each pack's index and finds
  an object by binary search, newest pack first; packs never change once
  written, so their indexes are read once and kept. New packs are picked up
  when `refs` changes. Commit-graph data and path filters (ADR-0015) are
  computed in memory, per open repository.
- **Access rules.** `As` evaluates every call with the same policy code as
  `f1d` (`internal/policy`): the longest applying path prefix decides, the
  principal's and its groups' entries combined. A path the principal may not
  read answers as not found. Without a readable snapshot, every read is
  refused (fail closed).
- **Errors.** Not found matches `fs.ErrNotExist`, as `fn`'s own errors do.
- **Streaming.** `Open` returns a seekable stream assembled from the file's
  chunks, so the size of a file does not matter and HTTP `Range` requests
  work.

## Changes in F1

1. **A reader that needs no SQLite and no lock.** An object source built
   from pack indexes, beside the `cache.db` one the server uses, and history
   walks that keep their path filters in memory. Most of the safety exists:
   an object is in a sealed pack before any ref points to it, and `refs.log`
   is written before `refs`; that is what makes F1's online copies safe
   (`doc/plan.md`, "Write ordering"). Still needed: a retry, with `refs` read
   again, when GC has removed a pack between listing and reading it (an open
   pack stays readable on Unix).
2. **An access-rule snapshot.** ACLs live in `server.db` because principals
   span repositories. `f1d` writes, on every ACL or group change, a snapshot
   with no secrets: per namespace (`repos/<ns>/acl`) its ACL entries, and
   once (`<data_dir>/groups`) the stored groups of F1's local users. Text,
   replaced atomically like `refs`, in the format of `f1d repo export-acl`.
   Derived state, like `cache.db`: rebuilt at start if missing, left out of
   archives.
3. **Readable file modes for a reader group.** A configured group (say
   `read_group = "f1read"` in `f1d`'s configuration) gets read access to
   `repos/`, each namespace directory, `f1repo.toml`, `refs`, `locks`,
   `acl`, `packs/` and the packs (directories `0750`, files `0640`,
   setgid directories). `server.db`, `cache.db`, `tmp/` and `lock` stay
   `0600`/`0700`. Without `read_group`, nothing changes.
4. **`pkg/f1local` itself:** a thin layer over the reader and
   `internal/policy`, with the types above, refusing a repository whose
   `format` is newer than it knows.
5. **Additions both routes want:** last commit per entry in a listing,
   changed paths per log entry, and abbreviated commit hashes (a unique
   prefix of 8 or more hex digits). The HTTP API can expose the same later
   (`?last=1`, `?paths=1`), which also saves `f1web` one request per entry.

## Changes in golib and gserver

- **An `f1` backend in `fn`** implementing the internal `vcs` interface
  (`revision`, `kind`, `file`, `dir`, `log`) on `f1local`, about the size of
  the Git backend (400–500 lines plus tests). The shared navigation
  (`vcsNavigate`, index choice, documents, sections, data, `@` handling,
  `@refs`, a directory resolving to its index) is reused unchanged. The Git
  revision syntax carries over, including branch names with `/`.
- **Detection by marker files,** as for SVN and Git: a directory holding
  `f1repo.toml`, `refs` and `packs/` is an F1 namespace. The site reaches it
  through a symbolic link into F1's data directory, or by placing the site
  there. The data directory (for `groups`) is the namespace's grandparent.
- **The requesting user.** `Get` does not know who asks. `fn` needs one
  public addition to carry it, for example `Principal string` and
  `Groups []string` on `FNode`, which gserver sets from the session. Without
  them, reads in an F1 namespace are anonymous.
- **Open repositories are kept,** one per namespace directory, as the Git
  backend keeps its listing cache: opening maps the pack indexes.
- **Streaming in `fn`** (first version): a public way to read the resolved
  file as a stream, the `Open` deferred in REVIEW.md, for example
  `(*FNode).Open(path) (io.ReadCloser, error)` after the same resolution as
  `GetMeta`, returning a seekable stream where the source allows it (disk,
  `fs.FS`, F1) and a plain one otherwise (`svnlook cat`, `git cat-file`).
- **Streaming in gserver:** the static handler serves every file through
  that stream: with `http.ServeContent` when it is seekable (`Range`,
  conditional requests), with `io.Copy` and the known length otherwise. The
  100 MB limit then applies only where content is read into memory to be
  parsed (documents, data, templates). Large files in SVN and Git
  repositories benefit too.
- **Groups at login:** see "Decisions".
- **Flat (S3-style) namespaces** are refused: their keys are opaque, may
  contain `.` components, and `a` and `a/b` may both exist, none of which
  fits path navigation. Tree namespaces (the `svn` and `git` presets) are
  served.

## Operational requirements

- **Same host.** `fn` reads the files; gserver and `f1d` run on one
  machine (the same constraint as SVN and Git today).
- **A read group.** gserver's OS user is a member of F1's `read_group`.
  It needs no write access anywhere in F1's data directory, and no access
  to `server.db` or `cache.db`.
- **Versions.** A gserver build carries an F1 reader version. A repository
  whose `format` is newer is refused with a clear message. The reader does
  not depend on `cache.db`'s schema, so cache changes in F1 never require
  rebuilding gserver.

## Other routes considered

| Route | Assessment |
|---|---|
| **Native HTTP API** with `pkg/f1client` | The answer when gserver and F1 are on different hosts: public, already used by `f1web`, enforces ACLs, streams. Needs a server URL, a credential per F1 server (and a way to act for each gserver user, for setting 1), timeouts and caching, and adds a network dependency to page rendering. With shared types it is a second implementation of the same interface, not a second design. |
| The local reader using `cache.db` and `server.db` | Rejected: gserver would need write access to SQLite's WAL files and read access to `server.db`, which holds S3 secret keys. |
| Read the namespace directory from golib | Not viable: F1's format would have to be reimplemented outside F1, and would break with every internal change. |
| A command-line reader, as `svnlook` | Possible on the same reader, with JSON output. Avoids F1's code in gserver's binary, at the cost of one process per call and a JSON contract to keep. The Go package is simpler and faster. |
| SVN or Git protocol | SVN access was evaluated and dropped (F1 ADR-0017). F1 serves Git over smart HTTP, but `fn`'s Git backend needs a local bare repository. |

Cost of the Go package for gserver's binary: zstd, CBOR and BLAKE3, all pure
Go; no SQLite and no cgo.

## Risks

- **A new guarantee in F1.** Lock-free readers must stay safe as F1
  evolves (GC, pack rewriting). Tests that read while the server writes and
  collects garbage are part of the work, not an extra.
- **The snapshot must follow the rules.** An access-rule snapshot that lags
  `server.db` grants or denies what F1 no longer does. Written in the same
  operation as the ACL change, before it is acknowledged, and checked by
  `f1d fsck`.
- **Memory for very large repositories.** Pack indexes are 50 bytes per
  object; they are mapped, not copied, but a repository of millions of
  objects keeps that much in the page cache while gserver uses it.
- **Identity drift.** If gserver's and F1's user or group names diverge,
  access rules silently mean something else (see "Decisions").
- **Coupled upgrades on format changes.** Rare, and refused cleanly, but
  a format change in F1 requires rebuilding gserver.

## Suggested phases

1. **F1:** the reader without SQLite, the access-rule snapshot, `read_group`
   file modes, `pkg/f1local` with ACLs and streaming, the last-commit and
   changed-path additions, concurrency tests (1.5 to 2 weeks).
2. **fn:** the `f1` backend, detection, the principal on `FNode`, kept
   repositories, the streaming `Open`; tests against a namespace created by
   `f1d` in a temporary data directory, run as a second user where the test
   machine allows (about a week).
3. **gserver:** groups read at LDAP login and kept in the session; the
   principal and groups set on each `FNode`; the static handler streaming
   every file; the identity test below (2 to 3 days).

## Decisions

### Identity: setting 1, shared users and groups (decided 2026-12-11)

gserver and F1 share users and groups, and F1's access rules apply per
gserver user. The alternatives were: user names only (group rules would not
apply), or one fixed principal for all of gserver (gserver's own path rules
deciding, as for SVN and Git). What setting 1 requires:

- **gserver must know each user's groups.** Today no login method keeps
  them: the LDAP method only checks one `require_group`. The LDAP login
  reads the user's groups once, at login, nested groups included (the
  `tokenGroups` attribute, or `memberOf` with the in-chain matching rule
  gserver already uses), and keeps them in the session.
- **One spelling of group names on both sides.** F1 takes groups from the
  OIDC token's group claim; gserver would take them from LDAP. They must
  produce the same strings, or group rules silently stop matching:
  - Agree on the group's short name (`cn`, or `sAMAccountName` in Active
    Directory), written `group:<name>`.
  - On the identity provider, configure the group claim to emit that name:
    Keycloak's group mapper without the full path (it emits `/eng` by
    default); Microsoft Entra ID set to emit `sAMAccountName` for groups
    synchronised from Active Directory (it emits object IDs by default,
    and cloud-only groups have no such name).
  - User names likewise: F1's `principal_claim` must give the name gserver
    logs users in with (for example `preferred_username` or
    `samaccountname`, not the default `sub`), with the same treatment of
    case and of a `@domain` suffix (gserver's `strip_domain`).
- **Users of gserver's other login methods** (htaccess, SQL) have no
  groups from the directory. They map to `user:<name>` and get only rules
  written for users, unless they are F1 local users with stored groups (in
  the `groups` snapshot).
- **A test that pins the convention**: one user, one group, the same
  `allow` written in F1 for the group, checked through gserver.

`As(principal, groups)` is authorization, not authentication: gserver vouches
for who the user is. That is sound because gserver is trusted and runs on
the same host with read access to the repository files; anyone with that
access could read the packs anyway.

### gserver may run as a different OS user than f1d (decided 2026-12-11)

Hence the reader without SQLite, the access-rule snapshot and the
`read_group` file modes above: gserver needs read access only, to files that
hold no secrets. This also removed a flaw in the earlier design, which had
gserver read `server.db`.

### Streaming is part of the first version (decided 2026-12-11)

Hence the seekable `Open` in `f1local`, the streaming `Open` in `fn`, and
gserver's static handler serving every file through it.
