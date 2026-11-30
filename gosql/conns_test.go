package gosql

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/rveen/ogdl/v2"
)

// fakeDriver is a minimal database/sql driver. A query returns one row with
// the columns db (the DSN of the connection) and arg (the first argument, or
// ""). Exec records the statement and its arguments.
type fakeDriver struct{}

type fakeConn struct{ dsn string }

type fakeStmt struct {
	c *fakeConn
	q string
}

type fakeRows struct {
	vals []driver.Value
	done bool
}

type execRecord struct {
	dsn, q string
	args   []driver.Value
}

var (
	execMu  sync.Mutex
	execLog []execRecord
)

func init() { sql.Register("gosqlfake", fakeDriver{}) }

func (fakeDriver) Open(dsn string) (driver.Conn, error) { return &fakeConn{dsn: dsn}, nil }

func (c *fakeConn) Prepare(q string) (driver.Stmt, error) { return &fakeStmt{c: c, q: q}, nil }
func (c *fakeConn) Close() error                          { return nil }
func (c *fakeConn) Begin() (driver.Tx, error)             { return nil, errors.New("no tx") }

func (s *fakeStmt) Close() error  { return nil }
func (s *fakeStmt) NumInput() int { return -1 }
func (s *fakeStmt) Exec(a []driver.Value) (driver.Result, error) {
	execMu.Lock()
	execLog = append(execLog, execRecord{s.c.dsn, s.q, a})
	execMu.Unlock()
	return driver.RowsAffected(1), nil
}
func (s *fakeStmt) Query(a []driver.Value) (driver.Rows, error) {
	if strings.Contains(s.q, "FAIL") {
		return nil, errors.New("fake failure")
	}
	var arg driver.Value = ""
	if len(a) > 0 {
		arg = a[0]
	}
	return &fakeRows{vals: []driver.Value{s.c.dsn, arg}}, nil
}

func (r *fakeRows) Columns() []string { return []string{"db", "arg"} }
func (r *fakeRows) Close() error      { return nil }
func (r *fakeRows) Next(dest []driver.Value) error {
	if r.done {
		return io.EOF
	}
	r.done = true
	copy(dest, r.vals)
	return nil
}

func lastExec(t *testing.T) execRecord {
	t.Helper()
	execMu.Lock()
	defer execMu.Unlock()
	if len(execLog) == 0 {
		t.Fatal("no statement executed")
	}
	return execLog[len(execLog)-1]
}

func execCount() int {
	execMu.Lock()
	defer execMu.Unlock()
	return len(execLog)
}

func parse(t *testing.T, s string) *ogdl.Node {
	t.Helper()
	g, err := ogdl.ParseV1(strings.NewReader(s))
	if err != nil {
		t.Fatal(err)
	}
	return g
}

const testConfig = `
sql
  timeout 2s
  one
    driver gosqlfake
    dsn "dsn-one"
    write
      T1
      'Table 2'
  two
    driver gosqlfake
    dsn "dsn-two"
  broken
    driver gosqlfake
`

func TestConfigure(t *testing.T) {
	c := NewConns(parse(t, testConfig).Node("sql"))
	if c.timeout.String() != "2s" {
		t.Errorf("timeout = %v, want 2s", c.timeout)
	}
	if len(c.conns) != 2 {
		t.Fatalf("got %d connections, want 2 (broken has no dsn)", len(c.conns))
	}
	if w := c.conns["one"].write; !w["T1"] || !w["Table 2"] || len(w) != 2 {
		t.Errorf("write list of one = %v", w)
	}
	if len(c.conns["two"].write) != 0 {
		t.Errorf("two should not be writable")
	}

	// Reconfiguring with the same DSN keeps the pool; a changed DSN replaces it.
	c.Query1("one", "select")
	c.Query1("two", "select")
	p1, p2 := c.conns["one"].db, c.conns["two"].db
	c.Configure(parse(t, strings.Replace(testConfig, "dsn-two", "dsn-2", 1)).Node("sql"))
	if c.conns["one"].db != p1 {
		t.Error("pool of unchanged connection one was replaced")
	}
	if c.conns["two"].db == p2 || c.conns["two"].db != nil {
		t.Error("pool of changed connection two was kept")
	}
	if err := p2.Ping(); err == nil {
		t.Error("old pool of two was not closed")
	}
	if v := c.Query1("two", "select").Node("db").String(); v != "dsn-2" {
		t.Errorf("two now queries %q, want dsn-2", v)
	}

	// No sql section at all.
	if c := NewConns(nil); len(c.conns) != 0 || c.timeout != defaultTimeout {
		t.Error("NewConns(nil) is not empty with the default timeout")
	}
}

func TestQueries(t *testing.T) {
	c := NewConns(nil)
	c.Add("one", "gosqlfake", "dsn-one")

	r := c.Query2("one", "select ?", "x'y")
	if got := r.Node("rows").Out[0].Node("arg").String(); got != "x'y" {
		t.Errorf("Query2 arg = %q, want x'y", got)
	}
	if got := r.Node("columns").Out[1].ThisString(); got != "arg" {
		t.Errorf("Query2 column = %q", got)
	}

	r = c.Query("one", "select ?", ogdl.FromString("C-00001"))
	if got := r.Node("rows").Out[0].Out[1].ThisString(); got != "C-00001" {
		t.Errorf("Query with node arg = %q, want C-00001", got)
	}

	if g := c.Query1("one", "select"); g.Node("db").String() != "dsn-one" {
		t.Errorf("Query1 = %v", g)
	}

	if c.Query2("one", "FAIL") != nil || c.Query2("nope", "select") != nil || c.Query1("nope", "x") != nil {
		t.Error("a failed query or an unknown connection should give nil")
	}
}

// TestConcurrent queries two connections from many goroutines at once: every
// result must come from the connection the call named. Run with -race.
func TestConcurrent(t *testing.T) {
	c := NewConns(nil)
	c.Add("one", "gosqlfake", "dsn-one")
	c.Add("two", "gosqlfake", "dsn-two")

	var wg sync.WaitGroup
	errs := make(chan error, 400)
	for i := 0; i < 200; i++ {
		for _, name := range []string{"one", "two"} {
			wg.Add(1)
			go func(name string, i int) {
				defer wg.Done()
				arg := fmt.Sprint(i)
				r := c.Query2(name, "select ?", arg)
				row := r.Node("rows").Out[0]
				if db := row.Node("db").String(); db != "dsn-"+name {
					errs <- fmt.Errorf("%s got rows of %s", name, db)
				}
				if a := row.Node("arg").String(); a != arg {
					errs <- fmt.Errorf("%s got arg %s, want %s", name, a, arg)
				}
			}(name, i)
		}
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

func TestExec(t *testing.T) {
	c := NewConns(parse(t, testConfig).Node("sql"))
	exec := func(form string) error { return c.Exec("one", parse(t, form)) }

	// insert: values are placeholders, a quote is kept as it is
	if err := exec("f insert\ntb T1\nobj\n  Code C-1\n  'Footprint Ref' \"O'Brien\"\n"); err != nil {
		t.Fatal(err)
	}
	e := lastExec(t)
	if e.q != `INSERT INTO "T1" ("Code", "Footprint Ref") VALUES (?, ?)` ||
		fmt.Sprint(e.args) != "[C-1 O'Brien]" || e.dsn != "dsn-one" {
		t.Errorf("insert: %q %v on %s", e.q, e.args, e.dsn)
	}

	// update and delete use the key column
	if err := exec("f update\ntb T1\nobj\n  Reference R\n  Comment C\nwk Code\nwv C-1\n"); err != nil {
		t.Fatal(err)
	}
	if e := lastExec(t); e.q != `UPDATE "T1" SET "Reference" = ?, "Comment" = ? WHERE "Code" = ?` ||
		fmt.Sprint(e.args) != "[R C C-1]" {
		t.Errorf("update: %q %v", e.q, e.args)
	}
	if err := exec("f delete\ntb T1\nwk n\nwv 5\n"); err != nil {
		t.Fatal(err)
	}
	if e := lastExec(t); e.q != `DELETE FROM "T1" WHERE "n" = ?` || fmt.Sprint(e.args) != "[5]" {
		t.Errorf("delete: %q %v", e.q, e.args)
	}

	// rejected: nothing reaches the database
	n := execCount()
	bad := map[string]string{
		"table not in write list": "f delete\ntb Other\nwk n\nwv 5\n",
		"read-only connection":    "",
		"bad column":              "f insert\ntb T1\nobj\n  'a`b' x\n",
		"free where clause":       "f delete\ntb T1\nwhere 1=1\n",
		"bad key column":          "f update\ntb T1\nobj\n  a x\nwk 'n=1 or 1'\nwv 1\n",
		"no columns":              "f insert\ntb T1\n",
		"unknown operation":       "f drop\ntb T1\n",
	}
	for what, form := range bad {
		var err error
		if what == "read-only connection" {
			err = c.Exec("two", parse(t, "f delete\ntb T1\nwk n\nwv 5\n"))
		} else {
			err = exec(form)
		}
		if err == nil {
			t.Errorf("%s: accepted", what)
		}
	}
	if err := c.Exec("one", nil); err == nil {
		t.Error("nil data: accepted")
	}
	if execCount() != n {
		t.Errorf("%d rejected statements reached the database", execCount()-n)
	}
}

func TestQuoter(t *testing.T) {
	if q := quoter("mysql")("Footprint Ref"); q != "`Footprint Ref`" {
		t.Errorf("mysql: %s", q)
	}
	if q := quoter("firebirdsql")("ITEM"); q != `"ITEM"` {
		t.Errorf("firebirdsql: %s", q)
	}
}
