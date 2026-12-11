# Feasibility: browsing F1 repositories with fn

December 2026. Question: can `fn` (and through it gserver) browse F1
namespaces as it browses Subversion and Git repositories: files, directories
with their index, document sections, revisions after `@`, logs and the list
of refs? F1 is github.com/trukeio/F1, and it may be changed for this.

## Verdict

**Feasible, through a thin read-only Go API in F1 over the repository
directory: no HTTP, isolated from F1's internals, and enforcing F1's access
rules.** It keeps the style of the SVN and Git backends (local, on disk, no
server URL, no token), and F1's model (refs, commits, trees, path history) is
close to Git's, which `fn`'s repository layer already serves.

One precondition decides how much of F1's access control carries over:
**gserver's users and groups must be F1's principals** (`user:<name>`,
`group:<name>`). **Decided: they are** (setting 1, see "Decisions"), so F1's
rules apply per gserver user. That needs gserver to read users' groups at
login and one agreed spelling of group names.

Estimate: about 1 to 1.5 weeks in F1 (read-only mode, the package, tests
while the server writes and collects garbage) and about a week in golib and
gserver.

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
  repository; offline commands refuse to run while it does; and GC can delete
  packs under a reader.

The design below closes that gap in F1.

## Design: `pkg/f1local`

A public package in F1, the only part of F1 that golib imports. A sketch:

```go
repo, err := f1local.Open(dataDir, "design")   // read-only; checks format and cache versions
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
- **Access rules.** `As` evaluates every call with the same policy code as
  `f1d` (`internal/policy`), against `server.db` opened read-only: the
  longest applying path prefix decides, the principal's and its groups'
  entries combined. A path the principal may not read answers as not found.
- **Errors.** Not found matches `fs.ErrNotExist`, as `fn`'s own errors do.
- **Streaming.** `Open` streams, so the size of a file does not matter. This
  removes the 100 MB in-memory limit for F1 content, where it would bite
  first (F1 is made for large binaries).

## Changes in F1

1. **A read-only open that coexists with `f1d`.** Most of the needed safety
   exists: an object is in a sealed pack before any ref points to it, and
   `refs.log` is written before `refs`; that is what makes F1's online
   copies safe (`doc/plan.md`, "Write ordering"). Still needed:
   - no exclusive repository lock for a read-only open;
   - a retry, with refs read again, when GC has removed a pack between
     listing and reading it (an open pack file stays readable on Unix);
   - history walks (path log, last commit per entry) that do not write the
     path filters they compute back into `cache.db` (ADR-0015 persists
     them); kept in memory instead, per open repository.
2. **`cache.db` only when it matches.** Use the cache read-only when its
   schema version is the one the package knows; otherwise build the object
   index from the pack footers (slower on first open, kept in memory). A
   gserver binary built against an older F1 then still works with a newer
   cache, and refuses cleanly only a newer *format* (`format` in
   `f1repo.toml`), which changes rarely.
3. **`pkg/f1local` itself:** a thin layer over `internal/repo` and
   `internal/policy`, with the types above.
4. **Additions both routes want:** last commit per entry in a listing,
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
  there. The data directory (for `server.db`) is the namespace's
  grandparent.
- **The requesting user.** `Get` does not know who asks. `fn` needs one
  public addition to carry it, for example `Principal string` and
  `Groups []string` on `FNode`, which gserver sets from the session. Without
  them, a configured default principal is used.
- **Open repositories are kept,** one per namespace directory, as the Git
  backend keeps its listing cache: opening reads refs and the index.
- **Streaming in `fn` and gserver.** A streaming read in `fn` (the `Open`
  deferred in REVIEW.md), used by gserver's static handler with
  `http.ServeContent`, gives F1 files `Range` requests and caching. It helps
  large files in SVN and Git repositories as well.
- **Flat (S3-style) namespaces** are refused: their keys are opaque, may
  contain `.` components, and `a` and `a/b` may both exist, none of which
  fits path navigation. Tree namespaces (the `svn` and `git` presets) are
  served.

## Access rules and identities

`As(principal, groups)` is authorization, not authentication: gserver vouches
for who the user is. That is sound because gserver is trusted and runs on
the same host, with read access to F1's files; anyone with that access could
read the packs anyway.

The rules mean something only if the names match:

- F1 names principals `user:<name>` and `group:<name>`, the same as G1
  (ADR-0005).
- For OIDC users F1 keeps **no group directory**: groups come from each
  request's token. The package cannot look them up; the caller supplies
  them. F1's local users have stored groups, which the package can read.
- gserver authenticates with htaccess, SQL or LDAP, not OIDC. It can map its
  user name to `user:<name>` directly. Groups need a source: the LDAP or
  Active Directory groups gserver already checks, read at login, or F1's
  stored groups for its local users.

So there are three possible settings, from strongest to simplest:

1. gserver and F1 share the directory (same user names, groups read at
   gserver login): F1's rules apply per user, exactly.
2. Users map by name, groups do not: rules written for users apply, rules
   written for groups do not.
3. One fixed principal for gserver (for example `user:gserver`, scoped by
   F1 ACLs to the mounted namespaces): gserver's own path rules decide what
   each user sees, as for SVN and Git today.

## Operational requirements

- **Same host.** `fn` reads the files; gserver and `f1d` run on one
  machine (the same constraint as SVN and Git today).
- **File access.** `cache.db` and `server.db` are SQLite databases in WAL
  mode. A reader in another process needs write access to their
  shared-memory file (`-shm`), so gserver runs as the same OS user as `f1d`
  or in a shared group with group-writable files. Without that, the package
  can still read packs and refs (change 2 above), but not `server.db`, so
  access rules would fall back to setting 3.
- **Versions.** A gserver build carries an F1 reader version. A newer
  repository format is refused with a clear message; a newer cache schema
  falls back to the packs.

## Other routes considered

| Route | Assessment |
|---|---|
| **Native HTTP API** with `pkg/f1client` | The answer when gserver and F1 are on different hosts: public, already used by `f1web`, enforces ACLs, streams. Needs a server URL, a token per F1 server, timeouts and caching, and adds a network dependency to page rendering. With shared types it is a second implementation of the same interface, not a second design. |
| Read the namespace directory from golib | Not viable: F1's format would have to be reimplemented outside F1, and would break with every internal change. |
| A command-line reader, as `svnlook` | Possible on top of the same read-only mode, with JSON output. Avoids F1's dependencies in gserver's binary, at the cost of one process per call and a JSON contract to keep. The Go package is simpler and faster. |
| SVN or Git protocol | SVN access was evaluated and dropped (F1 ADR-0017). F1 serves Git over smart HTTP, but `fn`'s Git backend needs a local bare repository. |

Cost of the Go package for gserver's binary: F1's storage dependencies are
pure Go (modernc SQLite, klauspost zstd, CBOR, BLAKE3), so no cgo; the
binary grows by the size of SQLite mainly.

## Risks

- **A new guarantee in F1.** Lock-free readers must stay safe as F1
  evolves (GC, pack rewriting, cache rebuilds). Tests that read while the
  server writes and collects garbage are part of the work, not an extra.
- **Identity drift.** If gserver's and F1's user or group names diverge,
  access rules silently mean something else. Setting 1 needs the shared
  directory to stay the source of both.
- **Coupled upgrades on format changes.** Rare, and refused cleanly, but
  a format change in F1 requires rebuilding gserver.

## Suggested phases

1. **F1:** read-only open, `cache.db` fallback, `pkg/f1local` with ACLs, the
   last-commit and changed-path additions, concurrency tests (1 to 1.5
   weeks).
2. **fn:** the `f1` backend, detection, the principal on `FNode`, kept
   repositories, tests against a namespace created by `f1d` in a temporary
   data directory (about a week, with step 3).
3. **gserver:** groups read at LDAP login and kept in the session; the
   principal and groups set on each `FNode` from the session; streaming in
   the static handler.
4. Later, only if needed: the HTTP implementation of the same interface, for
   F1 on another host.

## Decisions

### Decided (2026-12-11): identity setting 1, shared users and groups

gserver and F1 share users and groups, and F1's access rules apply per
gserver user. What this requires:

- **gserver must know each user's groups.** Today no login method keeps
  them: the LDAP method only checks one `require_group`. The LDAP login
  reads the user's groups once, at login, nested groups included (the
  `tokenGroups` attribute, or `memberOf` with the in-chain matching rule
  gserver already uses), and keeps them in the session. That is the one
  gserver change setting 1 adds.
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
  written for users, unless they are F1 local users with stored groups.
- **A test that pins the convention**: one user, one group, the same
  `allow` written in F1 for the group, checked through gserver.

### Still open

1. Whether gserver runs as the same OS user (or group) as `f1d`, which
   reading `server.db` for the access rules requires.
2. Whether streaming is part of the first version (recommended: F1 is made
   for large files).
