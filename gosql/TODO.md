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
- [x] **No cancellation on client disconnect**: queries used
  `context.Background()` with the timeout. Now `Conns.WithContext(ctx)` gives
  the connections bound to a request (BoundConns), whose queries (Rows, Row,
  Value) end when the client goes away; gserver binds `$sql` to each request
  (its ContextBinder). Exec is not bound: a change the user sent runs to its
  end or the timeout.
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
  Value (one value, e.g. a count).
- [x] gserver plugin doc and test, intranet README, demo config and
  parts.htm use the new form.
- [x] Removed the forms that named the connection as their first argument
  (Query, Query2, Query1, Conns.Exec). No template used them any more;
  trukeio/golib's erp test and gserver's plugin test moved to Conn.

## Db (sql.go), the old API

- [x] Removed. It pasted values into its statements (SQL injection), panicked
  before Open and on incomplete data, and one Db in a shared template
  context was shared by all requests. Its last users moved off it: trukenet's
  server/ is deleted (trukenet be3c4c7), trukeio/golib's erp opens its
  database with database/sql (b95a063) and fa.AddContact is deleted
  (1273b6e). rveen/old/gserver2 still names it: old code that builds
  against an older golib, if at all.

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
- [x] **trukenet login** (server/loginhandler.go, gosql2): the email was
  pasted into the SQL, passwords stored, compared and logged in plain text.
  Gone with trukenet's server/ (unused, unbuildable).
- [ ] **trukeio/golib fa/web.go** held the SMTP password of
  info@truke.studio in the code from 2026-06-24 (private repo). The file is
  deleted, but the password stays in git history: change it.
