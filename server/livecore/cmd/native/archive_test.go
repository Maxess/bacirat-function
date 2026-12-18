package main

import (
	"database/sql"
	"strings"
	"testing"
)

func TestHistoricalImportAtomic(t *testing.T) {
	db, e := sql.Open("sqlite3", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	if _, e = db.Exec(schema); e != nil {
		t.Fatal(e)
	}
	one := `{"id":"lesson","started":10,"roster":{"student-1":"name"},"seconds":{}}` + "\n"
	if importHistory(db, strings.NewReader(one)) == nil {
		t.Fatal("truncated import")
	}
	var n int
	if db.QueryRow(`SELECT count(*) FROM history`).Scan(&n) != nil || n != 0 {
		t.Fatal(n)
	}
	for range 2 {
		if e = importHistory(db, strings.NewReader(one+`{"id":"#end","started":1}`)); e != nil {
			t.Fatal(e)
		}
	}
	if db.QueryRow(`SELECT count(*) FROM history`).Scan(&n) != nil || n != 1 {
		t.Fatal(n)
	}
}
