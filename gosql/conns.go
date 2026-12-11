package gosql

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"

	// The drivers that configurations name: mysql (MySQL, MariaDB), and
	// mssql and sqlserver (SQL Server).
	_ "github.com/denisenkom/go-mssqldb"
	_ "github.com/go-sql-driver/mysql"

	"github.com/rveen/ogdl/v2"
)

// Conns is a set of named database connections for use from templates.
//
// One Conns value is shared by all requests, so it holds no per-request state:
// every call names the connection it uses, and each connection is a pool
// (*sql.DB) that is opened on first use and kept open. A template reaches a
// connection as a member, and passes the values for the placeholders of the
// statement as arguments:
//
//	$(q=sql.parts.Rows("select part, stock from parts where part like ?", R.q))
//	$(p=sql.parts.Row("select * from parts where part = ?", R.part))
//	$(n=sql.parts.Value("select count(*) from parts"))
//	$sql.parts.Exec("update parts set stock = ? where part = ?", R.stock, R.part)
//
// A connection named like a method of Conns (Close, Configure, ...) cannot be
// reached this way: name it otherwise. Bound to a request with WithContext
// (gserver does it), the queries also end when the client goes away. Templates never open or
// close connections, and the DSNs (with their passwords) live in the server
// configuration instead of in the pages.
//
// The connections come from the `sql` section of the configuration:
//
//	sql
//	  timeout 5s
//	  mahle
//	    driver mysql
//	    dsn "user:password@tcp(localhost:3306)/mahle"
//	    maxopen 10
//	    maxidle 4
//	    lifetime 5m
//	    write
//
// timeout bounds every query and statement (default 10s). maxopen, maxidle and
// lifetime size the pool of a connection (defaults 10, 4 and 5m; lifetime
// stays below the usual MySQL wait_timeout, so that idle connections are
// recycled here before the server drops them). write lets Exec run
// statements on the connection; without it Exec refuses them. It does not
// stop a query from changing data: what a connection may change is up to the
// grants of its database account, which should be no more than its pages
// need.
//
// Placeholders are those of the driver: ? for MySQL and MariaDB and for SQL
// Server through the driver name mssql; the driver name sqlserver wants @p1,
// @p2, ...
type Conns struct {
	mu      sync.Mutex
	timeout time.Duration
	conns   map[string]*conn
}

type conn struct {
	driver string
	dsn    string
	write  bool
	pool   poolSize
	db     *sql.DB // nil until first use
}

// poolSize is the sizing of a connection's pool.
type poolSize struct {
	maxOpen, maxIdle int
	lifetime         time.Duration
}

const defaultTimeout = 10 * time.Second

var defaultPool = poolSize{maxOpen: 10, maxIdle: 4, lifetime: 5 * time.Minute}

func (p poolSize) apply(db *sql.DB) {
	db.SetMaxOpenConns(p.maxOpen)
	db.SetMaxIdleConns(p.maxIdle)
	db.SetConnMaxLifetime(p.lifetime)
}

// readPool reads maxopen, maxidle and lifetime from the definition n of
// connection name; a missing or bad value keeps the default.
func readPool(name string, n *ogdl.Node) poolSize {
	p := defaultPool
	readInt := func(key string, v *int) {
		if k := n.Node(key); k != nil {
			if i, err := strconv.Atoi(k.String()); err == nil && i >= 0 {
				*v = i
			} else {
				log.Printf("gosql: connection %q: bad %s %q, using %d", name, key, k.String(), *v)
			}
		}
	}
	readInt("maxopen", &p.maxOpen)
	readInt("maxidle", &p.maxIdle)
	if k := n.Node("lifetime"); k != nil {
		if d, err := time.ParseDuration(k.String()); err == nil && d >= 0 {
			p.lifetime = d
		} else {
			log.Printf("gosql: connection %q: bad lifetime %q, using %v", name, k.String(), p.lifetime)
		}
	}
	return p
}

// NewConns returns a Conns configured from cfg, the `sql` section of the
// configuration (its children are timeout and the connections). cfg may be
// nil.
func NewConns(cfg *ogdl.Node) *Conns {
	c := &Conns{conns: map[string]*conn{}, timeout: defaultTimeout}
	c.Configure(cfg)
	return c
}

// Configure replaces the connection definitions with those in cfg, the `sql`
// section. Pools of connections whose driver and DSN are unchanged are kept;
// the others are closed once the queries that may still use them are over
// (after the timeout).
func (c *Conns) Configure(cfg *ogdl.Node) {
	timeout := defaultTimeout
	defs := map[string]*conn{}
	if cfg != nil {
		for _, n := range cfg.Out {
			name := n.ThisString()
			if name == "timeout" {
				if d, err := time.ParseDuration(n.String()); err == nil && d > 0 {
					timeout = d
				} else {
					log.Printf("gosql: bad sql.timeout %q, using %v", n.String(), timeout)
				}
				continue
			}
			def := &conn{
				driver: n.Node("driver").String(),
				dsn:    n.Node("dsn").String(),
				pool:   readPool(name, n),
			}
			if def.driver == "" || def.dsn == "" {
				log.Printf("gosql: connection %q needs driver and dsn; ignored", name)
				continue
			}
			if w := n.Node("write"); w != nil {
				def.write = true
				if len(w.Out) > 0 {
					// The table list of earlier versions. Exec now runs the
					// template's statement, so the tables are not checked.
					log.Printf("gosql: connection %q: write takes no tables any more; "+
						"the connection is writable, limited by its account's grants", name)
				}
			}
			defs[name] = def
		}
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	grace := max(c.timeout, timeout)
	c.timeout = timeout
	for name, old := range c.conns {
		if def, ok := defs[name]; ok && def.driver == old.driver && def.dsn == old.dsn {
			def.db = old.db
			if def.db != nil && def.pool != old.pool {
				def.pool.apply(def.db)
			}
		} else if old.db != nil {
			closeLater(old.db, grace)
		}
	}
	c.conns = defs
}

// closeAfter is how long a replaced pool stays open: the longest a query
// that got it just before may still run (every query is bounded by the
// timeout), and a second. A variable for the tests.
var closeAfter = func(timeout time.Duration) time.Duration { return timeout + time.Second }

// closeLater closes a pool that Configure or Add replaced, once the queries
// that may still use it are over.
func closeLater(db *sql.DB, timeout time.Duration) {
	time.AfterFunc(closeAfter(timeout), func() { db.Close() })
}

// Add defines (or redefines) a connection. It is the programmatic form of a
// configuration entry; write is its write entry.
func (c *Conns) Add(name, driver, dsn string, write bool) {
	def := &conn{driver: driver, dsn: dsn, write: write, pool: defaultPool}
	c.mu.Lock()
	defer c.mu.Unlock()
	if old := c.conns[name]; old != nil && old.db != nil {
		if old.driver == driver && old.dsn == dsn {
			def.db = old.db
			def.pool.apply(def.db)
		} else {
			closeLater(old.db, c.timeout)
		}
	}
	c.conns[name] = def
}

// Close closes all pools at once, for a shutdown: a query running on one fails
// with "database is closed". The connections stay defined and reopen on next
// use.
func (c *Conns) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, def := range c.conns {
		if def.db != nil {
			def.db.Close()
			def.db = nil
		}
	}
}

// get returns the pool of the named connection, opening it on first use, and
// a snapshot of its definition.
func (c *Conns) get(name string) (*sql.DB, *conn, time.Duration, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	def := c.conns[name]
	if def == nil {
		return nil, nil, 0, fmt.Errorf("gosql: unknown connection %q", name)
	}
	if def.db == nil {
		db, err := sql.Open(def.driver, def.dsn)
		if err != nil {
			return nil, nil, 0, fmt.Errorf("gosql: open %q: %w", name, err)
		}
		def.pool.apply(db)
		def.db = db
	}
	return def.db, def, c.timeout, nil
}

// args turns template values into query arguments: a node becomes its string
// value, everything else is passed as it is (nil is SQL NULL).
func args(in []any) []any {
	out := make([]any, len(in))
	for i, a := range in {
		if n, ok := a.(*ogdl.Node); ok {
			if n == nil {
				out[i] = nil
			} else {
				out[i] = n.String()
			}
		} else {
			out[i] = a
		}
	}
	return out
}

// query runs q on the named connection, calls head once with the column
// names (also when there are no rows) and then row for each row, with the
// values as strings (NULL as ""). It logs and returns false on any error.
// The query ends at the timeout, or before when parent (if not nil) ends.
func (c *Conns) query(parent context.Context, name, q string, a []any, head func(cols []string), row func(vals []string) bool) bool {
	db, _, timeout, err := c.get(name)
	if err != nil {
		log.Println(err)
		return false
	}
	if parent == nil {
		parent = context.Background()
	}
	if parent.Err() != nil {
		// The client went away before the query: nothing to run.
		log.Printf("gosql: query on %q not run: %v", name, context.Cause(parent))
		return false
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()

	rows, err := db.QueryContext(ctx, q, args(a)...)
	if err != nil {
		log.Printf("gosql: query on %q: %v: %s", name, err, q)
		return false
	}
	defer rows.Close()

	cols, err := rows.Columns()
	if err != nil {
		log.Printf("gosql: query on %q: %v", name, err)
		return false
	}
	head(cols)
	ns := make([]sql.NullString, len(cols))
	ptrs := make([]any, len(cols))
	for i := range ns {
		ptrs[i] = &ns[i]
	}
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			log.Printf("gosql: scan on %q: %v", name, err)
			return false
		}
		vals := make([]string, len(cols))
		for i := range ns {
			vals[i] = ns[i].String
		}
		if !row(vals) {
			break
		}
	}
	if err := rows.Err(); err != nil {
		log.Printf("gosql: query on %q: %v", name, err)
		return false
	}
	return true
}

// Conn is one named connection of a Conns, as a template reaches it:
// $sql.parts is the connection parts. Its methods run statements on it.
type Conn struct {
	c    *Conns
	name string
	ctx  context.Context // ends the queries when it ends; nil: only the timeout
}

// Conn returns the connection name. It need not be defined: a call on an
// undefined connection logs it and fails as a failed query does.
func (c *Conns) Conn(name string) *Conn { return &Conn{c: c, name: name} }

// connsMethods are the method names of *Conns, which Member leaves to them.
var connsMethods = func() map[string]bool {
	m := map[string]bool{}
	t := reflect.TypeOf((*Conns)(nil))
	for i := 0; i < t.NumMethod(); i++ {
		m[t.Method(i).Name] = true
	}
	return m
}()

// Member makes each connection a member of Conns for templates, so that
// $sql.parts.Rows(...) runs on the connection parts (ogdl asks a Memberer
// before the methods). A name that is neither a connection nor a method of
// Conns is logged, to catch a misspelt connection.
func (c *Conns) Member(name string) (any, bool) {
	return c.member(name, nil, connsMethods)
}

func (c *Conns) member(name string, ctx context.Context, methods map[string]bool) (any, bool) {
	c.mu.Lock()
	_, ok := c.conns[name]
	c.mu.Unlock()
	if ok {
		return &Conn{c: c, name: name, ctx: ctx}, true
	}
	if !methods[name] {
		log.Printf("gosql: unknown connection %q", name)
	}
	return nil, false
}

// WithContext returns the connections of c bound to ctx, a request's
// context: their queries (Rows, Row, Value) end when ctx ends, when the
// client goes away, and not only at the timeout. Exec is not bound: a change
// the user sent runs to its end (or the timeout) also if the client leaves,
// so that it is not cut between two statements.
//
// gserver calls it for each request on every context value that has it, so
// that $sql in a template is bound to the request. It returns any so that a
// server can find it through an interface of its own.
func (c *Conns) WithContext(ctx context.Context) any {
	return &BoundConns{c: c, ctx: ctx}
}

// BoundConns is Conns bound to a context (see WithContext). Templates use it
// as they use Conns: $sql.parts.Rows(...).
type BoundConns struct {
	c   *Conns
	ctx context.Context
}

// Member is Conns.Member, with the connection bound to the context.
func (b *BoundConns) Member(name string) (any, bool) {
	return b.c.member(name, b.ctx, nil)
}

// Rows runs q with the arguments a (for the placeholders in q) and returns
//
//	columns
//	  col1
//	  ...
//	n 2
//	rows
//	  -
//	    col1 value1
//	    ...
//	  -
//	    ...
//
// so that a template writes $q.n for the number of rows (0 is false in $if)
// and $row.col1 in a loop over $q.rows. columns is given also without rows.
// Values are strings, NULL is "". On error Rows returns nil and logs why.
func (d *Conn) Rows(q string, a ...any) *ogdl.Node {
	r := ogdl.New(nil)
	cn := r.Add("columns")
	nn := r.Add("n")
	rr := r.Add("rows")
	var cols []string
	n := int64(0)
	ok := d.c.query(d.ctx, d.name, q, a, func(cs []string) {
		cols = cs
		checkNames(d.name, q, cols)
		for _, col := range cols {
			cn.Add(col)
		}
	}, func(vals []string) bool {
		row := rr.Add("-")
		for i, v := range vals {
			row.Add(cols[i]).Add(v)
		}
		n++
		return true
	})
	if !ok {
		return nil
	}
	nn.Add(n)
	return r
}

// Row returns the first row of q as column/value pairs ($p.col1), or nil if
// there is none or on error (logged). A template that must tell the two apart
// uses Rows, which gives n 0 for no rows and nil for an error.
func (d *Conn) Row(q string, a ...any) *ogdl.Node {
	var g *ogdl.Node
	var cols []string
	d.c.query(d.ctx, d.name, q, a, func(cs []string) {
		cols = cs
		checkNames(d.name, q, cols)
	}, func(vals []string) bool {
		g = ogdl.New(nil)
		for i, v := range vals {
			g.Add(cols[i]).Add(v)
		}
		return false
	})
	return g
}

// Value returns the first column of the first row of q as a string (NULL is
// ""), such as a count, or nil if there is no row or on error (logged).
func (d *Conn) Value(q string, a ...any) any {
	var v any
	d.c.query(d.ctx, d.name, q, a, func([]string) {}, func(vals []string) bool {
		if len(vals) > 0 {
			v = vals[0]
		}
		return false
	})
	return v
}

// ErrNotWritable is returned by Exec on a connection without write.
var ErrNotWritable = errors.New("connection not writable")

// Exec runs the statement q (insert, update, delete, ...) with the arguments a
// for its placeholders, as Rows does, on a connection that has write in its
// configuration:
//
//	$sql.mahle.Exec("update PartNotes set note = ? where code = ?", R.note, R.code)
//
// The template writes the statement and passes the request's values as
// arguments, never pasted into it. Which tables a connection may change is
// up to the grants of its database account. Exec logs the statement but not
// the values, which may be personal data.
func (d *Conn) Exec(q string, a ...any) error {
	err := d.c.exec(d.name, q, a)
	if err != nil {
		log.Println(err)
	}
	return err
}

func (c *Conns) exec(name, q string, a []any) error {
	if strings.TrimSpace(q) == "" {
		return fmt.Errorf("gosql: Exec on %q: no statement", name)
	}
	db, def, timeout, err := c.get(name)
	if err != nil {
		return err
	}
	if !def.write {
		return fmt.Errorf("gosql: Exec on %q: %w", name, ErrNotWritable)
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	log.Printf("gosql.Exec on %q: %s (%d values)", name, q, len(a))
	if _, err := db.ExecContext(ctx, q, args(a)...); err != nil {
		return fmt.Errorf("gosql: Exec on %q: %w: %s", name, err, q)
	}
	return nil
}

// checkNames logs the column names of q that occur more than once: in a row
// of column/value pairs, $row.name reads the first of them only. A template
// gives them distinct names with `as`.
func checkNames(name, q string, cols []string) {
	seen := make(map[string]bool, len(cols))
	for _, col := range cols {
		if seen[col] {
			log.Printf("gosql: query on %q: column %q occurs more than once (use as): %s", name, col, q)
		}
		seen[col] = true
	}
}
