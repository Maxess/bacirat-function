package main

import (
	"encoding/json"
	"strings"
	"testing"
)

// Class42 lets every staff member open ?view=reports — teachers their own
// bells, admins every report — while students are refused outright.
func TestDashboardReportsAccess(t *testing.T) {
	f := newFixture(t, true)
	rows := []historical{
		{ID: "rep-7", Subject: "ریاضی", Class: "۴/۱", Started: 1700000000, Minimum: 5, Roster: map[string]string{"student-1": "علی"}, Seconds: map[string]int64{"student-1": 600}, Teacher: "7"},
		{ID: "rep-99", Subject: "ادبیات", Class: "۴/۲", Started: 1700000100, Minimum: 5, Roster: map[string]string{"student-1": "علی"}, Seconds: map[string]int64{"student-1": 600}, Teacher: "99"},
		{ID: "rep-old", Subject: "قدیمی", Class: "سال قبل", Started: 1700000200, Minimum: 5, Roster: map[string]string{"student-1": "علی"}, Seconds: map[string]int64{"student-1": 600}},
	}
	for _, h := range rows {
		b, e := json.Marshal(h)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = f.db.Exec(`INSERT INTO history(id,started,payload) VALUES(?,?,?)`, h.ID, h.Started, string(b)); e != nil {
			t.Fatal(e)
		}
	}
	// The archived report for teacher 7 still has an unsent roll receipt, so
	// super admins get the send confirmation form for it.
	if _, e := f.db.Exec(`INSERT INTO roll(epoch,meta,sent) VALUES('rep-7','{}',0)`); e != nil {
		t.Fatal(e)
	}
	// A finished bell whose journal has no engine room stays not-ready.
	if _, e := f.db.Exec(`INSERT INTO lessons(epoch,slot,title,teacher,started,deadline,closed) VALUES('pend-1','28','۴/۱ · علوم','7',?,?,1)`, 1700000300, 1700003000); e != nil {
		t.Fatal(e)
	}
	if _, e := f.db.Exec(`INSERT INTO roll(epoch,meta) VALUES('pend-1',?)`, `{"Class":"۴/۱","Subject":"علوم","Date":"2026/12/19","Period":"1","Roster":{"student-1":"علی"},"Minimum":5}`); e != nil {
		t.Fatal(e)
	}

	ids := f.identities()
	body := f.do(ids["teacher"], "GET", "/portal?view=reports", "", 200)
	for _, want := range []string{"۴/۱ · ریاضی", "۴/۱ · علوم", "گزارش آماده نیست"} {
		if !strings.Contains(body, want) {
			t.Fatalf("teacher view missing %q in %s", want, body)
		}
	}
	for _, hide := range []string{"ادبیات", "سال قبل", "/admin/send"} {
		if strings.Contains(body, hide) {
			t.Fatalf("teacher view leaked %q", hide)
		}
	}

	body = f.do(ids["super"], "GET", "/portal?view=reports", "", 200)
	for _, want := range []string{"۴/۱ · ریاضی", "۴/۲ · ادبیات", "سال قبل · قدیمی", "۴/۱ · علوم", "/admin/send"} {
		if !strings.Contains(body, want) {
			t.Fatalf("admin view missing %q", want)
		}
	}

	// A class manager reads every report but cannot trigger school sends.
	body = f.do(ids["manager"], "GET", "/portal?view=reports", "", 200)
	if !strings.Contains(body, "۴/۲ · ادبیات") {
		t.Fatal("manager cannot read all reports")
	}
	if strings.Contains(body, "/admin/send") {
		t.Fatal("manager must not send school reports")
	}

	f.do(ids["student"], "GET", "/portal?view=reports", "", 403)

	// Local sessions: staff see the (unattributed) archive, students are out.
	body = f.do(ids["local1"], "GET", "/portal?view=reports", "", 200)
	if !strings.Contains(body, "گزارشی وجود ندارد") {
		t.Fatalf("local staff must not see school reports: %s", body)
	}
	body = f.do(ids["local2"], "GET", "/portal?view=reports", "", 200)
	if !strings.Contains(body, "۴/۲ · ادبیات") {
		t.Fatal("local admin cannot read the archive")
	}
	f.do(ids["local0"], "GET", "/portal?view=reports", "", 403)
	f.do(nil, "GET", "/portal?view=reports", "", 303)
}
