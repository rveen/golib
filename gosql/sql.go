package gosql

import (
	"database/sql"
	"errors"
	"log"
	"strings"

	_ "github.com/denisenkom/go-mssqldb"
	_ "github.com/go-sql-driver/mysql"

	"github.com/rveen/ogdl/v2"
)

// Db is a single connection pool, with methods that take whole SQL
// statements.
//
// Deprecated: Db pastes values into its statements (Exec builds them from
// the request, quotes included), so it is open to SQL injection, and one Db
// in a shared template context is shared by all requests. Use Conns.
type Db struct {
	Db *sql.DB
}

// Open opens a Db.
//
// Deprecated: use Conns.
func Open(typ, uri string) (*Db, error) {

	var db Db
	var err error

	db.Db, err = sql.Open(typ, uri)
	return &db, err
}

func (db *Db) Open(typ, uri string) error {
	var err error

	if db.Db != nil {
		db.Close()
	}

	db.Db, err = sql.Open(typ, uri)
	return err
}

func (db *Db) Close() {
	if db.Db == nil {
		return
	}
	db.Db.Close()
	db.Db = nil
}

// errNotOpen is returned by Db.Exec before Open.
var errNotOpen = errors.New("gosql: database not open")

func (db *Db) Exec(g *ogdl.Node) error {

	var err error

	if db.Db == nil {
		return errNotOpen
	}
	if g == nil {
		return errors.New("gosql: Exec without data")
	}

	f := g.Node("f").String()
	tb := g.Node("tb").String()

	// fields that are int: ints="a,b,c"
	ints := g.Node("ints").String()
	ii := strings.Split(ints, ",")

	obj := g.Node("obj")
	if (f != "delete") && (obj == nil || len(obj.Out) == 0) {
		return errors.New("gosql: Exec " + f + " without obj")
	}

	fields := ""
	values := ""
	upd := ""
	for _, f := range objOut(obj) {

		fname := f.ThisString()

		fields += ", `" + fname + "`"
		upd += ", `" + fname + "` = "

		// is the field an 'int' ?
		isInt := false
		for _, i := range ii {
			if i == fname {
				isInt = true
			}
		}

		if isInt {
			values += ", " + f.String()
			upd += f.String()
		} else {
			values += ", '" + f.String() + "'"
			upd += "'" + f.String() + "'"
		}
	}
	if fields != "" {
		fields = fields[2:]
		values = values[2:]
		upd = upd[2:]
	}

	switch f {
	case "add":
		fallthrough
	case "replace":
		q := "replace into " + tb + " (" + fields + ") values (" + values + ")"
		log.Printf("gosql.Exec: %s\n", q)

		_, err = db.Db.Exec(q)
	case "insert":
		q := "insert into " + tb + " (" + fields + ") values (" + values + ")"
		log.Printf("gosql.Exec: %s\n", q)
		_, err = db.Db.Exec(q)

	case "delete":
		where := g.Node("where").String()
		q := "delete from " + tb + " where " + where
		log.Printf("gosql.Exec: %s\n", q)
		_, err = db.Db.Exec(q)

	case "update":
		where := g.Node("where").String()
		q := "UPDATE " + tb + " SET " + upd + " WHERE " + where
		log.Printf("gosql.Exec: %s\n", q)
		_, err = db.Db.Exec(q)

	default:
		err = errors.New("gosql: Exec: unknown operation " + f)
	}

	return err
}

// objOut returns the children of obj, which may be nil.
func objOut(obj *ogdl.Node) []*ogdl.Node {
	if obj == nil {
		return nil
	}
	return obj.Out
}

// rowsErr logs an error that ended the iteration of rows early.
func rowsErr(rows *sql.Rows) {
	if err := rows.Err(); err != nil {
		log.Println("Error reading rows: " + err.Error())
	}
}

func (db *Db) Query(q string) *ogdl.Node {

	if db.Db == nil {
		return nil
	}

	rows, err := db.Db.Query(q)
	if err != nil {
		log.Println("Error reading rows: " + err.Error())
		return nil
	}
	defer rows.Close()

	cols, _ := rows.Columns()

	r := ogdl.New(nil)
	c := r.Add("columns")
	for _, col := range cols {
		c.Add(col)
	}

	values := make([]interface{}, len(cols))

	rr := r.Add("rows")
	for rows.Next() {

		for i := 0; i < len(cols); i++ {
			values[i] = new(sql.NullString)
		}

		err := rows.Scan(values...)

		if err != nil {
			log.Println(err)
			continue
		}

		n := rr.Add("-")
		for i := 0; i < len(cols); i++ {

			ns, ok := values[i].(*sql.NullString)
			v := ""
			if !ok {
				s, ok := values[i].(*string)
				if !ok {
					log.Printf("error: failed to convert type %T [%d]\n", values[i], i)
					continue
				}

				v = *s
			} else {
				v = ns.String
			}

			n.Add(v)
		}
	}
	rowsErr(rows)

	return r
}

// Add column names to all results
func (db *Db) Query2(q string) *ogdl.Node {

	if db.Db == nil {
		return nil
	}

	rows, err := db.Db.Query(q)
	if err != nil {
		log.Println("Error reading rows: " + err.Error())
		return nil
	}
	defer rows.Close()

	cols, _ := rows.Columns()

	r := ogdl.New(nil)
	c := r.Add("columns")
	for _, col := range cols {
		c.Add(col)
	}

	values := make([]interface{}, len(cols))

	rr := r.Add("rows")
	for rows.Next() {

		for i := 0; i < len(cols); i++ {
			values[i] = new(sql.NullString)
		}

		err := rows.Scan(values...)

		if err != nil {
			log.Println(err)
			continue
		}

		n := rr.Add("-")
		for i := 0; i < len(cols); i++ {
			ns, ok := values[i].(*sql.NullString)
			v := ""
			if !ok {
				s, ok := values[i].(*string)
				if !ok {
					log.Printf("error: failed to convert type %T [%d]\n", values[i], i)
					continue
				}

				v = *s
			} else {
				v = ns.String
			}

			n.Add(cols[i]).Add(v)
		}
	}
	rowsErr(rows)

	return r
}

// Return all results in a list of lists and a separated list of columns
func (db *Db) QueryToMaps(q string) []map[string]string {

	if db.Db == nil {
		return nil
	}
	rows, err := db.Db.Query(q)
	if err != nil {
		return nil
	}
	defer rows.Close()

	cols, _ := rows.Columns()

	var r []map[string]string

	for rows.Next() {

		values := make([]interface{}, len(cols))

		for i := 0; i < len(cols); i++ {
			values[i] = new(sql.NullString)
		}

		err := rows.Scan(values...)

		if err != nil {
			log.Println(err)
			continue
		}

		a := make([]*sql.NullString, len(cols))
		var ok bool

		for i := 0; i < len(cols); i++ {
			a[i], ok = values[i].(*sql.NullString)
			if !ok {
				log.Printf("error: failed to convert type %T [%d]\n", values[i], i)
			}
		}

		m := make(map[string]string)
		for i, v := range a {
			m[cols[i]] = v.String
		}

		r = append(r, m)

	}
	rowsErr(rows)

	return r
}

// Return all results in a list of lists and a separated list of columns
func (db *Db) QueryToList(q string) ([][]string, []string) {

	if db.Db == nil {
		return nil, nil
	}
	rows, err := db.Db.Query(q)
	if err != nil {
		return nil, nil
	}
	defer rows.Close()

	cols, _ := rows.Columns()

	var r [][]string

	for rows.Next() {

		values := make([]interface{}, len(cols))

		for i := 0; i < len(cols); i++ {
			values[i] = new(sql.NullString)
		}

		err := rows.Scan(values...)

		if err != nil {
			log.Println(err)
			continue
		}

		a := make([]*sql.NullString, len(cols))
		var ok bool

		for i := 0; i < len(cols); i++ {
			a[i], ok = values[i].(*sql.NullString)
			if !ok {
				log.Printf("error: failed to convert type %T [%d]\n", values[i], i)
			}
		}

		var vv []string
		for _, v := range a {
			vv = append(vv, v.String)
		}

		r = append(r, vv)

	}
	rowsErr(rows)

	return r, cols
}

// Return 1 result (the query should return 1 in the first place)
func (db *Db) Query1ToMap(q string) map[string]string {

	if db.Db == nil {
		return nil
	}
	rows, err := db.Db.Query(q)
	if err != nil {
		log.Println(err.Error())
		return nil
	}
	defer rows.Close()

	cols, _ := rows.Columns()

	for rows.Next() {

		values := make([]interface{}, len(cols))

		for i := 0; i < len(cols); i++ {
			values[i] = new(sql.NullString)
		}

		err := rows.Scan(values...)

		if err != nil {
			log.Println(err)
			continue
		}

		a := make([]*sql.NullString, len(cols))
		var ok bool

		for i := 0; i < len(cols); i++ {
			a[i], ok = values[i].(*sql.NullString)
			if !ok {
				log.Printf("error: failed to convert type %T [%d]\n", values[i], i)
			}
		}

		var vv []string
		for _, v := range a {
			vv = append(vv, v.String)
		}

		m := make(map[string]string)
		for i, col := range cols {
			m[col] = vv[i]
		}
		return m

	}

	return nil
}

// Return 1 result (the query should return 1 in the first place)
func (db *Db) Query1(q string) *ogdl.Node {

	if db.Db == nil {
		return nil
	}
	rows, err := db.Db.Query(q)
	if err != nil {
		log.Println(err.Error())
		return nil
	}
	defer rows.Close()

	cols, _ := rows.Columns()

	for rows.Next() {

		values := make([]interface{}, len(cols))

		for i := 0; i < len(cols); i++ {
			values[i] = new(sql.NullString)
		}

		err := rows.Scan(values...)

		if err != nil {
			log.Println(err)
			continue
		}

		a := make([]*sql.NullString, len(cols))
		var ok bool

		for i := 0; i < len(cols); i++ {
			a[i], ok = values[i].(*sql.NullString)
			if !ok {
				log.Printf("error: failed to convert type %T [%d]\n", values[i], i)
			}
		}

		var vv []string
		for _, v := range a {
			vv = append(vv, v.String)
		}

		g := ogdl.New(nil)
		for i, col := range cols {
			g.Add(col).Add(vv[i])
		}
		return g

	}

	return nil
}
