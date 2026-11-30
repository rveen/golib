package gosql

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/rveen/ogdl/v2"
)

// Conns is a set of named database connections for use from templates.
//
// One Conns value is shared by all requests, so it holds no per-request state:
// every call names the connection it uses, and each connection is a pool
// (*sql.DB) that is opened on first use and kept open. Templates never open or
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
//	    write
//	      AltiumComponents
//	      PartNotes
//
// timeout bounds every query and statement (default 10s). write lists the
// tables that Exec may change; a connection without it is read-only for Exec.
type Conns struct {
	mu      sync.Mutex
	timeout time.Duration
	conns   map[string]*conn
}

type conn struct {
	driver string
	dsn    string
	write  map[string]bool
	db     *sql.DB // nil until first use
}

const defaultTimeout = 10 * time.Second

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
// the others are closed (database/sql lets running queries finish first; a
// query that got the pool just before may fail with "database is closed").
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
				write:  map[string]bool{},
			}
			if def.driver == "" || def.dsn == "" {
				log.Printf("gosql: connection %q needs driver and dsn; ignored", name)
				continue
			}
			if w := n.Node("write"); w != nil {
				for _, t := range w.Out {
					def.write[t.ThisString()] = true
				}
			}
			defs[name] = def
		}
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.timeout = timeout
	for name, old := range c.conns {
		if def, ok := defs[name]; ok && def.driver == old.driver && def.dsn == old.dsn {
			def.db = old.db
		} else if old.db != nil {
			old.db.Close()
		}
	}
	c.conns = defs
}

// Add defines (or redefines) a connection. It is the programmatic form of a
// configuration entry.
func (c *Conns) Add(name, driver, dsn string, writable ...string) {
	def := &conn{driver: driver, dsn: dsn, write: map[string]bool{}}
	for _, t := range writable {
		def.write[t] = true
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if old := c.conns[name]; old != nil && old.db != nil {
		if old.driver == driver && old.dsn == dsn {
			def.db = old.db
		} else {
			old.db.Close()
		}
	}
	c.conns[name] = def
}

// Close closes all pools. The connections stay defined and reopen on next use.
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
		db.SetMaxOpenConns(10)
		db.SetMaxIdleConns(4)
		// Below the usual MySQL wait_timeout, so that idle connections are
		// recycled here before the server drops them.
		db.SetConnMaxLifetime(5 * time.Minute)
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

// query runs q on the named connection and calls row for each row, with the
// column names and the values as strings (NULL as ""). It logs and returns
// false on any error.
func (c *Conns) query(name, q string, a []any, row func(cols, vals []string) bool) bool {
	db, _, timeout, err := c.get(name)
	if err != nil {
		log.Println(err)
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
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
		if !row(cols, vals) {
			break
		}
	}
	if err := rows.Err(); err != nil {
		log.Printf("gosql: query on %q: %v", name, err)
		return false
	}
	return true
}

// Query runs q with the arguments a (for the ? placeholders in q) and returns
//
//	columns
//	  col1
//	  ...
//	rows
//	  -
//	    value1
//	    ...
//
// or nil on error.
func (c *Conns) Query(name, q string, a ...any) *ogdl.Node {
	r := ogdl.New(nil)
	cn := r.Add("columns")
	rr := r.Add("rows")
	first := true
	ok := c.query(name, q, a, func(cols, vals []string) bool {
		if first {
			for _, col := range cols {
				cn.Add(col)
			}
			first = false
		}
		n := rr.Add("-")
		for _, v := range vals {
			n.Add(v)
		}
		return true
	})
	if !ok {
		return nil
	}
	return r
}

// Query2 is Query, but each row holds column/value pairs, so that templates
// can write $row.Column:
//
//	rows
//	  -
//	    col1 value1
//	    ...
func (c *Conns) Query2(name, q string, a ...any) *ogdl.Node {
	r := ogdl.New(nil)
	cn := r.Add("columns")
	rr := r.Add("rows")
	first := true
	ok := c.query(name, q, a, func(cols, vals []string) bool {
		if first {
			for _, col := range cols {
				cn.Add(col)
			}
			first = false
		}
		n := rr.Add("-")
		for i, v := range vals {
			n.Add(cols[i]).Add(v)
		}
		return true
	})
	if !ok {
		return nil
	}
	return r
}

// Query1 returns the first row of q as column/value pairs, or nil if there is
// none or on error.
func (c *Conns) Query1(name, q string, a ...any) *ogdl.Node {
	var g *ogdl.Node
	c.query(name, q, a, func(cols, vals []string) bool {
		g = ogdl.New(nil)
		for i, v := range vals {
			g.Add(cols[i]).Add(v)
		}
		return false
	})
	return g
}

// identRe is what Exec accepts as a column name: letters, digits, '_' and
// spaces (cdb has columns like `Footprint Ref`).
var identRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_ ]*$`)

// quoter returns the identifier quoting of a driver: backticks for MySQL,
// standard double quotes otherwise.
func quoter(driver string) func(string) string {
	if driver == "mysql" {
		return func(s string) string { return "`" + s + "`" }
	}
	return func(s string) string { return `"` + s + `"` }
}

// ErrNotWritable is returned by Exec for a table that is not in the
// connection's write list.
var ErrNotWritable = errors.New("table not writable")

// Exec changes one table from a form. g is the request data (R):
//
//	f    insert | replace (or add) | update | delete
//	tb   table; must be in the connection's write list
//	obj  column/value pairs to insert or set (not used by delete)
//	wk   key column of the row(s) to update or delete
//	wv   its value
//
// Values are passed as placeholders, never pasted into the statement, and
// update and delete always need wk: there is no free WHERE clause.
func (c *Conns) Exec(name string, g *ogdl.Node) error {
	err := c.exec(name, g)
	if err != nil {
		log.Println(err)
	}
	return err
}

func (c *Conns) exec(name string, g *ogdl.Node) error {
	if g == nil {
		return errors.New("gosql: Exec without data")
	}
	db, def, timeout, err := c.get(name)
	if err != nil {
		return err
	}

	f := g.Node("f").String()
	tb := g.Node("tb").String()
	if !def.write[tb] {
		return fmt.Errorf("gosql: Exec on %q: %w: %q", name, ErrNotWritable, tb)
	}

	quote := quoter(def.driver)

	var cols []string
	var vals []any
	if obj := g.Node("obj"); obj != nil {
		for _, n := range obj.Out {
			col := n.ThisString()
			if !identRe.MatchString(col) {
				return fmt.Errorf("gosql: Exec on %q: bad column name %q", name, col)
			}
			cols = append(cols, quote(col))
			vals = append(vals, n.String())
		}
	}

	var where string
	var wv any
	if f == "update" || f == "delete" {
		wk := g.Node("wk").String()
		if !identRe.MatchString(wk) {
			return fmt.Errorf("gosql: Exec %s on %q: bad or missing key column %q", f, name, wk)
		}
		where = " WHERE " + quote(wk) + " = ?"
		wv = g.Node("wv").String()
	}

	var q string
	var a []any
	switch f {
	case "insert", "replace", "add":
		if len(cols) == 0 {
			return fmt.Errorf("gosql: Exec %s on %q: no columns", f, name)
		}
		verb := "INSERT"
		if f != "insert" {
			verb = "REPLACE"
		}
		marks := strings.TrimSuffix(strings.Repeat("?, ", len(cols)), ", ")
		q = verb + " INTO " + quote(tb) + " (" + strings.Join(cols, ", ") + ") VALUES (" + marks + ")"
		a = vals
	case "update":
		if len(cols) == 0 {
			return fmt.Errorf("gosql: Exec update on %q: no columns", name)
		}
		q = "UPDATE " + quote(tb) + " SET " + strings.Join(cols, " = ?, ") + " = ?" + where
		a = append(vals, wv)
	case "delete":
		q = "DELETE FROM " + quote(tb) + where
		a = []any{wv}
	default:
		return fmt.Errorf("gosql: Exec on %q: unknown operation %q", name, f)
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	log.Printf("gosql.Exec on %q: %s %q", name, q, a)
	if _, err := db.ExecContext(ctx, q, a...); err != nil {
		return fmt.Errorf("gosql: Exec on %q: %w", name, err)
	}
	return nil
}
