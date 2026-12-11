package gosql

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rveen/ogdl/v2"
)

// fakeDriver is a minimal database/sql driver. A query returns one row with
// the columns db (the DSN of the connection) and arg (the first argument, or
// ""); a query containing EMPTY returns no rows, one containing DUP names
// both columns db. Exec records the statement and its arguments.
type fakeDriver struct{}

type fakeConn struct{ dsn string }

type fakeStmt struct {
	c *fakeConn
	q string
}

type fakeRows struct {
	cols []string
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

// QueryContext waits for ctx to end on a query containing SLOW.
func (s *fakeStmt) QueryContext(ctx context.Context, a []driver.NamedValue) (driver.Rows, error) {
	if strings.Contains(s.q, "SLOW") {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	v := make([]driver.Value, len(a))
	for i := range a {
		v[i] = a[i].Value
	}
	return s.Query(v)
}

func (s *fakeStmt) Query(a []driver.Value) (driver.Rows, error) {
	if strings.Contains(s.q, "FAIL") {
		return nil, errors.New("fake failure")
	}
	var arg driver.Value = ""
	if len(a) > 0 {
		arg = a[0]
	}
	r := &fakeRows{cols: []string{"db", "arg"}, vals: []driver.Value{s.c.dsn, arg}}
	if strings.Contains(s.q, "EMPTY") {
		r.done = true
	}
	if strings.Contains(s.q, "DUP") {
		r.cols = []string{"db", "db"}
	}
	return r, nil
}

func (r *fakeRows) Columns() []string { return r.cols }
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
  two
    driver gosqlfake
    dsn "dsn-two"
  broken
    driver gosqlfake
`

func TestConfigure(t *testing.T) {
	defer func(f func(time.Duration) time.Duration) { closeAfter = f }(closeAfter)
	closeAfter = func(time.Duration) time.Duration { return 50 * time.Millisecond }

	c := NewConns(parse(t, testConfig).Node("sql"))
	if c.timeout.String() != "2s" {
		t.Errorf("timeout = %v, want 2s", c.timeout)
	}
	if len(c.conns) != 2 {
		t.Fatalf("got %d connections, want 2 (broken has no dsn)", len(c.conns))
	}
	if !c.conns["one"].write {
		t.Errorf("one should be writable")
	}
	if c.conns["two"].write {
		t.Errorf("two should not be writable")
	}

	// Reconfiguring with the same DSN keeps the pool; a changed DSN replaces it.
	c.Conn("one").Row("select")
	c.Conn("two").Row("select")
	p1, p2 := c.conns["one"].db, c.conns["two"].db
	c.Configure(parse(t, strings.Replace(testConfig, "dsn-two", "dsn-2", 1)).Node("sql"))
	if c.conns["one"].db != p1 {
		t.Error("pool of unchanged connection one was replaced")
	}
	if c.conns["two"].db == p2 || c.conns["two"].db != nil {
		t.Error("pool of changed connection two was kept")
	}
	// The old pool stays open for queries that got it just before, then
	// closes (closeAfter is shortened here; normally the timeout and 1s).
	if err := p2.Ping(); err != nil {
		t.Errorf("old pool of two closed at once: %v", err)
	}
	closed := false
	for i := 0; i < 100 && !closed; i++ {
		time.Sleep(10 * time.Millisecond)
		closed = p2.Ping() != nil
	}
	if !closed {
		t.Error("old pool of two was not closed")
	}
	if v := c.Conn("two").Row("select").Node("db").String(); v != "dsn-2" {
		t.Errorf("two now queries %q, want dsn-2", v)
	}

	// No sql section at all.
	if c := NewConns(nil); len(c.conns) != 0 || c.timeout != defaultTimeout {
		t.Error("NewConns(nil) is not empty with the default timeout")
	}
}

func TestQueries(t *testing.T) {
	c := NewConns(nil)
	c.Add("one", "gosqlfake", "dsn-one", false)

	r := c.Conn("one").Rows("select ?", "x'y")
	if got := r.Node("rows").Out[0].Node("arg").String(); got != "x'y" {
		t.Errorf("Rows arg = %q, want x'y", got)
	}
	if got := r.Node("columns").Out[1].ThisString(); got != "arg" {
		t.Errorf("Rows column = %q", got)
	}

	r = c.Conn("one").Rows("select ?", ogdl.FromString("C-00001"))
	if got := r.Node("rows").Out[0].Node("arg").String(); got != "C-00001" {
		t.Errorf("Rows with node arg = %q, want C-00001", got)
	}

	if g := c.Conn("one").Row("select"); g.Node("db").String() != "dsn-one" {
		t.Errorf("Row = %v", g)
	}

	if c.Conn("one").Rows("FAIL") != nil || c.Conn("nope").Rows("select") != nil || c.Conn("nope").Row("x") != nil {
		t.Error("a failed query or an unknown connection should give nil")
	}
}

// TestConcurrent queries two connections from many goroutines at once: every
// result must come from the connection the call named. Run with -race.
func TestConcurrent(t *testing.T) {
	c := NewConns(nil)
	c.Add("one", "gosqlfake", "dsn-one", false)
	c.Add("two", "gosqlfake", "dsn-two", false)

	var wg sync.WaitGroup
	errs := make(chan error, 400)
	for i := 0; i < 200; i++ {
		for _, name := range []string{"one", "two"} {
			wg.Add(1)
			go func(name string, i int) {
				defer wg.Done()
				arg := fmt.Sprint(i)
				r := c.Conn(name).Rows("select ?", arg)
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

// captureLog returns what f writes to the standard logger.
func captureLog(f func()) string {
	var b strings.Builder
	log.SetOutput(&b)
	defer log.SetOutput(os.Stderr)
	f()
	return b.String()
}

// Columns are given also when there are no rows.
func TestColumnsWithoutRows(t *testing.T) {
	c := NewConns(nil)
	c.Add("one", "gosqlfake", "dsn-one", false)
	for name, r := range map[string]*ogdl.Node{
		"Rows": c.Conn("one").Rows("select EMPTY"),
	} {
		if r == nil {
			t.Fatalf("%s: nil", name)
		}
		if n := len(r.Node("columns").Out); n != 2 {
			t.Errorf("%s: %d columns, want 2", name, n)
		}
		if n := len(r.Node("rows").Out); n != 0 {
			t.Errorf("%s: %d rows, want 0", name, n)
		}
	}
	if c.Conn("one").Row("select EMPTY") != nil {
		t.Error("Row without rows should give nil")
	}
}

// A column name that occurs twice is logged by Rows and Row.
func TestDuplicateColumns(t *testing.T) {
	c := NewConns(nil)
	c.Add("one", "gosqlfake", "dsn-one", false)
	for _, f := range []func(){
		func() { c.Conn("one").Rows("select DUP") },
		func() { c.Conn("one").Row("select DUP") },
	} {
		if out := captureLog(f); !strings.Contains(out, `column "db" occurs more than once`) {
			t.Errorf("not logged: %q", out)
		}
	}
	if out := captureLog(func() { c.Conn("one").Rows("select") }); out != "" {
		t.Errorf("logged without duplicates: %q", out)
	}
}

// maxopen, maxidle and lifetime size the pool; a change is applied to an open
// pool that is kept.
func TestPoolConfig(t *testing.T) {
	cfg := "sql\n  one\n    driver gosqlfake\n    dsn d\n    maxopen 3\n    maxidle 1\n    lifetime 1m\n  two\n    driver gosqlfake\n    dsn d2\n    maxopen x\n"
	c := NewConns(parse(t, cfg).Node("sql"))
	if p := c.conns["one"].pool; p != (poolSize{3, 1, time.Minute}) {
		t.Errorf("one: %+v", p)
	}
	if p := c.conns["two"].pool; p != defaultPool {
		t.Errorf("two (bad maxopen): %+v, want the default", p)
	}
	c.Conn("one").Row("select")
	db := c.conns["one"].db
	if n := db.Stats().MaxOpenConnections; n != 3 {
		t.Errorf("open pool: max %d, want 3", n)
	}
	c.Configure(parse(t, strings.Replace(cfg, "maxopen 3", "maxopen 5", 1)).Node("sql"))
	if c.conns["one"].db != db || db.Stats().MaxOpenConnections != 5 {
		t.Errorf("reconfigured pool: kept %v, max %d, want 5", c.conns["one"].db == db, db.Stats().MaxOpenConnections)
	}
}

func TestExec(t *testing.T) {
	c := NewConns(parse(t, testConfig).Node("sql"))

	// The statement as the template wrote it, the values as arguments; a node
	// argument is its string value, a quote is kept as it is.
	q := "update PartNotes set note = ? where code = ?"
	out := captureLog(func() {
		if err := c.Conn("one").Exec(q, "O'Brien's secret", ogdl.FromString("C-1")); err != nil {
			t.Fatal(err)
		}
	})
	e := lastExec(t)
	if e.q != q || fmt.Sprint(e.args) != "[O'Brien's secret C-1]" || e.dsn != "dsn-one" {
		t.Errorf("Exec: %q %v on %s", e.q, e.args, e.dsn)
	}
	// The log has the statement, not the values.
	if !strings.Contains(out, q) || strings.Contains(out, "secret") {
		t.Errorf("log: %q", out)
	}

	// Refused: nothing reaches the database.
	n := execCount()
	if err := c.Conn("two").Exec("delete from T"); !errors.Is(err, ErrNotWritable) {
		t.Errorf("read-only connection: %v", err)
	}
	if c.Conn("nope").Exec("delete from T") == nil {
		t.Error("unknown connection: accepted")
	}
	if c.Conn("one").Exec("  ") == nil {
		t.Error("empty statement: accepted")
	}
	if execCount() != n {
		t.Errorf("%d refused statements reached the database", execCount()-n)
	}
}

// The table list under write of earlier versions makes the connection
// writable, with a log line saying the tables are not checked.
func TestWriteTableList(t *testing.T) {
	var c *Conns
	out := captureLog(func() {
		c = NewConns(parse(t, "sql\n  one\n    driver gosqlfake\n    dsn d\n    write\n      T1\n").Node("sql"))
	})
	if !c.conns["one"].write || !strings.Contains(out, "write takes no tables") {
		t.Errorf("write %v, log %q", c.conns["one"].write, out)
	}
}

// Rows, Row and Value on a connection reached as a member, as $sql.one is.
func TestConn(t *testing.T) {
	c := NewConns(parse(t, testConfig).Node("sql"))
	m, ok := c.Member("one")
	if !ok {
		t.Fatal("one is not a member")
	}
	d := m.(*Conn)

	r := d.Rows("select ?", "x'y")
	if r.Node("n").Int64() != 1 || r.Node("rows").Out[0].Node("arg").String() != "x'y" ||
		len(r.Node("columns").Out) != 2 {
		t.Errorf("Rows = %s", r.Text())
	}
	r = d.Rows("select EMPTY")
	if r == nil || r.Node("n").Int64() != 0 || len(r.Node("columns").Out) != 2 || len(r.Node("rows").Out) != 0 {
		t.Errorf("Rows without rows = %v", r)
	}
	if d.Rows("FAIL") != nil {
		t.Error("failed Rows is not nil")
	}

	if g := d.Row("select ?", "a"); g.Node("db").String() != "dsn-one" || g.Node("arg").String() != "a" {
		t.Errorf("Row = %v", g)
	}
	if d.Row("select EMPTY") != nil || d.Row("FAIL") != nil {
		t.Error("Row without rows or failed is not nil")
	}

	if v := d.Value("select"); v != "dsn-one" {
		t.Errorf("Value = %v", v)
	}
	if d.Value("select EMPTY") != nil || d.Value("FAIL") != nil {
		t.Error("Value without rows or failed is not nil")
	}

	if err := d.Exec("delete from T where a = ?", 1); err != nil {
		t.Error(err)
	}
	if e := lastExec(t); e.q != "delete from T where a = ?" || e.dsn != "dsn-one" {
		t.Errorf("Exec: %q on %s", e.q, e.dsn)
	}
	if !errors.Is(c.Conn("two").Exec("delete from T"), ErrNotWritable) {
		t.Error("Exec on two: not refused")
	}

	// An unknown connection is logged by Member; a method name is not a
	// connection and is left to the method, without a log line.
	out := captureLog(func() {
		if _, ok := c.Member("nope"); ok {
			t.Error("nope is a member")
		}
	})
	if !strings.Contains(out, `unknown connection "nope"`) {
		t.Errorf("unknown connection not logged: %q", out)
	}
	out = captureLog(func() {
		if _, ok := c.Member("Close"); ok {
			t.Error("Close is a member")
		}
	})
	if out != "" {
		t.Errorf("method name logged: %q", out)
	}
}

// From a template: $sql.one.Rows(...) with a request value, $q.n and a loop.
func TestConnTemplate(t *testing.T) {
	c := NewConns(parse(t, testConfig).Node("sql"))
	ctx := ogdl.New(nil)
	ctx.Set("sql", c)
	ctx.Set("R", parse(t, "q \"O'Brien\"\n"))
	for tpl, want := range map[string]string{
		`$(q=sql.one.Rows("select ?", R.q))$q.n:$for(p,q.rows)$p.db/$p.arg$end`: "1:dsn-one/O'Brien",
		`$(q=sql.one.Rows("select EMPTY"))$if(q.n)rows$else none$end`:           "none",
		`$(p=sql.two.Row("select ?", R.q))$p.arg`:                               "O'Brien",
		`$sql.one.Value("select")`:                                              "dsn-one",
	} {
		tp, err := ogdl.ParseTemplateV1(tpl)
		if err != nil {
			t.Fatal(err)
		}
		out, err := tp.Process(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if strings.TrimSpace(out) != want {
			t.Errorf("%s\n  = %q, want %q", tpl, out, want)
		}
	}
}

// Bound to a context, the queries end when it ends; Exec does not.
func TestWithContext(t *testing.T) {
	c := NewConns(parse(t, testConfig).Node("sql"))
	ctx, cancel := context.WithCancel(context.Background())
	b, ok := c.WithContext(ctx).(*BoundConns)
	if !ok {
		t.Fatal("WithContext does not give a *BoundConns")
	}
	m, ok := b.Member("one")
	if !ok {
		t.Fatal("one is not a member of the bound connections")
	}
	d := m.(*Conn)
	if r := d.Rows("select ?", "x"); r == nil || r.Node("n").Int64() != 1 {
		t.Fatalf("Rows before the end = %v", r)
	}

	// Ended while running: the query stops at once, not at the timeout (2s).
	done := make(chan *ogdl.Node)
	go func() { done <- d.Rows("select SLOW") }()
	time.Sleep(20 * time.Millisecond)
	start := time.Now()
	cancel()
	select {
	case r := <-done:
		if r != nil {
			t.Errorf("cancelled Rows = %v, want nil", r)
		}
		if time.Since(start) > time.Second {
			t.Errorf("cancelled after %v", time.Since(start))
		}
	case <-time.After(3 * time.Second):
		t.Fatal("query not cancelled")
	}

	// Ended before: not run, and said so in the log.
	out := captureLog(func() {
		if d.Row("select") != nil || d.Value("select") != nil {
			t.Error("query after the end gave a result")
		}
	})
	if !strings.Contains(out, "not run: context canceled") {
		t.Errorf("log: %q", out)
	}

	// Exec still runs: a change the user sent is not cut off.
	if err := d.Exec("update T set a = ?", 1); err != nil {
		t.Errorf("Exec after the end: %v", err)
	}

	// Unknown names are logged, also on the bound connections.
	out = captureLog(func() {
		if _, ok := b.Member("nope"); ok {
			t.Error("nope is a member")
		}
	})
	if !strings.Contains(out, `unknown connection "nope"`) {
		t.Errorf("log: %q", out)
	}

	// The connections themselves are not bound.
	if r := c.Conn("one").Rows("select"); r == nil {
		t.Error("unbound Rows failed")
	}
}
