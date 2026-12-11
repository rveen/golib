package gosql

import (
	"testing"
)

// The deprecated Db does not panic before Open or on incomplete data.
func TestDbNoPanic(t *testing.T) {
	var db Db
	db.Close()
	if db.Query("x") != nil || db.Query2("x") != nil || db.Query1("x") != nil ||
		db.QueryToMaps("x") != nil || db.Query1ToMap("x") != nil {
		t.Error("query before Open gave a result")
	}
	if r, c := db.QueryToList("x"); r != nil || c != nil {
		t.Error("QueryToList before Open gave a result")
	}
	if db.Exec(parse(t, "f insert\ntb T\nobj\n  a b\n")) == nil {
		t.Error("Exec before Open accepted")
	}

	if err := db.Open("gosqlfake", "dsn-db"); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	n := execCount()
	for what, form := range map[string]string{
		"nil data":          "",
		"no obj":            "f insert\ntb T\n",
		"empty obj":         "f update\ntb T\nobj\nwhere a=1\n",
		"unknown operation": "f drop\ntb T\nobj\n  a b\n",
	} {
		g := parse(t, form)
		if form == "" {
			g = nil
		}
		if db.Exec(g) == nil {
			t.Errorf("%s: accepted", what)
		}
	}
	if execCount() != n {
		t.Errorf("%d rejected statements reached the database", execCount()-n)
	}

	// What still works as before.
	if err := db.Exec(parse(t, "f delete\ntb T\nwhere a=1\n")); err != nil {
		t.Fatal(err)
	}
	if e := lastExec(t); e.q != "delete from T where a=1" {
		t.Errorf("delete: %q", e.q)
	}
	if err := db.Exec(parse(t, "f insert\ntb T\nobj\n  a b\n")); err != nil {
		t.Fatal(err)
	}
	if e := lastExec(t); e.q != "insert into T (`a`) values ('b')" {
		t.Errorf("insert: %q", e.q)
	}
	if g := db.Query1("select"); g.Node("db").String() != "dsn-db" {
		t.Errorf("Query1 = %v", g)
	}
}
