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
- [x] **Query1 returns nil both for no row and for an error**: by design
  for Row (both are false in `$if`); a template that must tell them apart
  uses Rows, which gives `n 0` for no rows and nil for an error.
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
- [x] **Configure/Close during a query** closed the pool under it ("database
  is closed"). Configure and Add now close a replaced pool after the timeout
  and a second, when the queries that got it are over. Close (shutdown)
  still closes at once.
- [x] **Pool sizes are hard-coded** (10 open, 4 idle, 5 min lifetime): now
  `maxopen`, `maxidle` and `lifetime` per connection, with those defaults; a
  change applies to a pool that is kept.

## API

- [x] Connection as a member, through ogdl's `Memberer`:
  `$sql.parts.Rows(q, ...)`, `.Row`, `.Value`, `.Exec` on a `*Conn`.
  `Conns.Conn(name)` gives one to Go callers. Needs ogdl v2.3.0 (golib's
  go.mod raised to it; gserver and intranet already had it).
- [x] Rows (was Query2) gives `columns`, `n` and `rows`; Row (was Query1);
  Value (one value, e.g. a count). Query, Query2, Query1 and Conns.Exec stay
  as deprecated forms that name the connection as their first argument.
- [x] gserver plugin doc and test, intranet README, demo config and
  parts.htm use the new form.
- [ ] Remove the deprecated forms once no template uses them.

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

- [x] **gserver: shared context leaked between requests.**
  `SessionContext.Graph()` copied only the top level of the server context;
  `$(brand.name=user)` in one request changed `brand.name` for every later
  request until reload, and concurrent requests raced. Fixed in gserver:
  Graph clones the parent entries (ogdl's Node.Clone; data values shared),
  about 1 µs a request for the intranet's context.
- [x] **`.var` in Markdown** (golib/document) evaluated expressions with the
  whole request context: any Markdown file in a repository could call
  `sql.*`, including Exec on writable tables. Disabled (commented out in
  markdown.go and html.go; a `.var` line is now text). Only KF used it; KF
  needs refactoring anyway. The intranet README is updated.
- [ ] **trukenet login** (server/loginhandler.go:124, gosql2): the email is
  pasted into the SQL (injection at login), passwords are stored and compared
  in plain text, and the next line logs them in clear.
