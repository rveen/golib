# Changelog of package fn

Notable changes to package `fn` (and the parts of `document` it needs). The
format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).
golib has no releases: entries are grouped by the commit on master that
brought them. The analysis behind them is in [REVIEW.md](REVIEW.md).

## 2026-12-11 — golib `903454a`

### Changed

- A document section or a data key that does not exist is a 404
  (`doc/no-such-section`, `data.ogdl/no-such-key`, `doc/_/no-such-key`). It
  used to be an empty document or nil data with no error, served as an empty
  page with 200, so a mistyped or outdated section link looked like it worked.
- Faster path resolution. Repositories are detected by looking up their
  marker files instead of reading every directory on the path; an unmatched
  segment scans names and types only, and builds the full listing only for
  the index fallback; `~` checks for `_tilde` directly. In a directory of
  2,000 files (`BenchmarkGet`): a missing asset 4.9 ms → 0.39 ms and
  2.4 MB → 0.26 MB allocated, a wildcard match 5.5 ms → 0.45 ms, a file
  0.53 ms → 4.3 µs.
- A directory that cannot be read answers with its error instead of a 404.

### Added

- `document.HasPart(path)`: whether `Part(path)` finds a section.

## 2026-12-11 — golib `a817d46`

### Changed

- A Git or SVN directory with an `index.*` or `readme.*` resolves to that
  file, as on disk: `Path` names the file, `Type` is its type, the listing
  stays in `Data` (without the index file, unlike on disk). The
  `"<type>_dir"` types are gone. Callers tell a readme from an index by the
  file name; gserver gives a readme the `document_dir` template and serves an
  index as the page. A repository directory with an `index.md` therefore
  renders with the `document` template, no longer `document_dir`.
- Every `Get` starts afresh: no field from an earlier `Get` on the same node
  carries over (`Data`, `Document`, `Content`, `Params`, `Revision`), and a
  `Get` after one into a repository starts from the original root. After a
  `Get` into a repository, `Root` still names the repository. A root shared
  between requests must still be copied before `Get`, which writes to it.
- `GetRaw` on a directory without an index reports `"dir"`, with the
  listing; it used to report an empty `"file"`. On error `Type` is no longer
  overwritten.

### Fixed

- `index.ogdl` and `index.html` in a repository came back as `"data_dir"` and
  `"file_dir"` (with the listing replaced by the index data), which gserver
  served as raw bytes with no MIME type.

## 2026-12-11 — golib `76a1537`

### Security

- Path segments starting with `.` are refused everywhere. The check covered
  only the segments walked on disk: inside a Git or SVN repository
  (`repo.git/.conf/config.ogdl` was served while the same path on disk was
  refused), and in what a `_name_end` wildcard or a `~` captures into
  `Params`, nothing was checked.
- Only directories are wildcards. A file whose name starts with `_` (a
  partial such as `_header.htm`) captured every unmatched segment beside it,
  and the request failed with an OS error naming the absolute path on the
  server instead of a 404.

### Changed

- Not-found errors match `errors.Is(err, fs.ErrNotExist)`. Their messages
  keep the `404 (...)` form.
- `GetMeta` and `GetRaw` work inside repositories as on disk: `GetMeta`
  reads no file (it read the whole file, which callers then read again), and
  `GetRaw` parses nothing.
- Every `svn`, `svnlook` and `git` command has a 30 s timeout. A command
  that hung held its request forever.
- An SVN log is limited to 1,000 revisions, as for Git, and traces renames
  from the copy information `svn log -v` already gives. It ran one
  `svn info` per revision: one process per log entry, unbounded. In log
  entries, `urlRel` and `url` are now unescaped, as in Git logs, and
  `urlBase` is the repository's path on disk.
- Directories in an `fs.FS` (`NewFS`) are never taken for repositories: the
  repository tools read paths on disk only, and were handed a path relative
  to the working directory.
- `.md` and `.ogdl` are recognised in any case: `README.MD` was chosen as a
  readme, then served raw.
- No more debug logging: three lines per SVN file request went to the host's
  logger.

### Fixed

- An error reading the index of an SVN directory was ignored.
- The SVN repository URL for commit messages in listings was built by hand,
  unescaped; it now uses the same escaped URL as the other commands.

### Tests

- New regression tests for each change above (`review_regress_test.go`,
  `index_fallback_test.go`), a benchmark (`bench_test.go`), and the old
  `get_test.go` rewritten: its tests were all skipped and asserted nothing.
  Tests no longer depend on an absolute path or on untracked fixtures.
