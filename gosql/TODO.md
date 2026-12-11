# gosql: to do

Findings of a review on 2026-12-11. Line numbers are those of that date.

Trust model: templates are written by programmers who know what they are
doing, not by users. What a template author can control (LIMIT in a SELECT,
testing R.method before a change, aliasing columns) is the author's
responsibility, not gosql's. gosql's concern is what reaches it from the
request (R) or from content that is not a template (Markdown, see the last
section).

## Conns (conns.go)

### Security

- [x] **Exec took the request (R) whole**: the client chose the key column
  (`wk=stock&wv=0` changed every row with stock 0), the columns (`obj.*`) and
  the operation (`replace` overwrites any row by its key). Done: Exec now
  runs a statement the template writes, with the request's values as
  arguments, like Query: `Exec(conn, "update T set a = ? where k = ?", R.a,
  R.k)`. `write` is a yes/no per connection; the tables a connection may
  change are up to its account's grants. A table list under `write` (the
  old form) makes the connection writable, with a log line.
- [x] **Exec and the HTTP method**: testing `R.method` is the template
  author's job; the intranet README now says so next to Exec.
- [x] **Exec logs every value**: now the statement and the number of values.

### Bugs

- [x] **`columns` is empty when there are no rows** (Query, Query2): it is
  filled from the first row only, so a page cannot draw the header of an
  empty result. Fill it from `rows.Columns()` before the first row.
- [ ] **Query1 returns nil both for no row and for an error**: a template
  cannot tell them apart (an empty node is false in `$if` too). Left for the
  API change (Row).
- [x] **Duplicate column names and names with spaces** in Query2/Query1 (a
  join with `a.id` and `b.id`; `Footprint Ref`): the author aliases them with
  `as`, but a duplicate hides the other silently (`p.id` gives the first). A
  log line would catch the mistake. Done: checkNames logs them.
- [x] **SQL Server**:
  - [x] `REPLACE` does not exist there: gone with the new Exec (the
    template writes its own statement).
  - [x] `?` placeholders work only with go-mssqldb's legacy `mssql` driver
    name; the `sqlserver` name wants `@p1`. Documented in the Conns comment.
- [ ] **No cancellation on client disconnect**: queries use
  `context.Background()` with the timeout. Take the request context when the
  caller has one (a template call has none today: needs a way for gserver to
  pass it).
- [ ] **Configure/Close during a query** closes the pool under it ("database is
  closed"). Documented; could be avoided by closing old pools after a grace
  period or reference count.
- [x] **Pool sizes are hard-coded** (10 open, 4 idle, 5 min lifetime): now
  `maxopen`, `maxidle` and `lifetime` per connection, with those defaults; a
  change applies to a pool that is kept.

## API

Query/Query2/Query1 say nothing about what they return, and all template uses
are Query2. The README's "test `q.rows[0].part`, `q.rows[0]` alone is true
without rows" is a workaround for a missing count. Conns is new (one commit,
used by the gserver plugin and the intranet demo), so a change is cheap now.

- [ ] Connection as a path, through ogdl's `Memberer`: `sql.parts.Rows(q, ...)`
  instead of `sql.Query2("parts", q, ...)`.
- [ ] Rename: `Query2` -> `Rows`, `Query1` -> `Row`; `Query` (positional) ->
  `Table` or remove. Add `Value` (one scalar, e.g. a count). Keep `Query2` as
  a deprecated alias for a release.
- [ ] Result: `columns` always filled, `n` (number of rows), `rows`. A failed
  query stays nil plus a log line (database errors on a page reveal the
  schema).
- [x] Replace the `f`/`tb`/`wk`/`wv` form protocol of Exec: done, statement
  plus arguments (see Security).
- [ ] Update the gserver plugin doc (gosqlctx.go), the intranet README and
  demo/site/parts.htm together (done for Exec and `.var`; the intranet needs
  golib and gserver bumped and re-vendored to match its README).

## Db (sql.go), the old API

Deprecated (`// Deprecated:` on Db and Open). Remove once no user is left
(trukeio/trukenet server/context, trukeio/golib/erp, rveen/old/gserver2).

- [ ] **SQL injection everywhere**: Exec pastes values in quotes, `where` and
  the table name come from the request; Query* take a whole statement. Not
  fixed: inherent to the API, goes with its removal.
- [x] **Exec panics** on a request without `obj` (`obj.Out` on nil) and on an
  empty `obj` (`fields[2:]`).
- [x] **Close panics** when the database was never opened (`db.Db.Close()` on
  nil); QueryToMaps, QueryToList, Query1ToMap and Query1 panic the same way
  (they do not test `db.Db`).
- [ ] **Shared mutable state**: trukenet puts one `&gosql.Db{}` into the shared
  server context, so a template's `sql.Open`/`sql.Close` swaps the connection
  under every request running at the time. To fix in trukenet (move to Conns).
- [x] Query and Query2 defer `rows.Close()` and test `err` twice; `rows.Err()`
  is never checked (now logged); unknown operations in Exec do nothing and
  return nil (now an error). Scan errors still skip the row with a log line,
  as before.

## Outside gosql, found in the same review

- [ ] **gserver: shared context leaks between requests.**
  `SessionContext.Graph()` copies only the top level of the server context;
  nested nodes are shared. `$(brand.name=user)` in one request changes
  `brand.name` for every later request until reload (reproduced), and two
  requests doing it at once race. The same holds for assignments through a
  loop variable over a shared list. Top-level assignments such as
  `$(q=sql.Query2(...))` are per request and safe. Fix in ogdl (frozen nodes
  that `target()` refuses to write into, or copy on first write) rather than
  a deep copy per request.
- [x] **`.var` in Markdown** (golib/document) evaluated expressions with the
  whole request context: any Markdown file in a repository could call
  `sql.*`, including Exec on writable tables. Disabled (commented out in
  markdown.go and html.go; a `.var` line is now text). Only KF used it; KF
  needs refactoring anyway. The intranet README is updated.
- [ ] **trukenet login** (server/loginhandler.go:124, gosql2): the email is
  pasted into the SQL (injection at login), passwords are stored and compared
  in plain text, and the next line logs them in clear.
