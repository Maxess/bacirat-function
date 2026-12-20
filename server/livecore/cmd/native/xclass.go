package main

import (
	"regexp"
	"strconv"
	"strings"
)

// Virtual classes (کلاس کلی / کلاس پایه‌ای) mirror Class42's cl_create_xclass:
// runtime-only records with fixed ids above2000000000, one per (kind, grade)
// and academic year, that never enter the school snapshot. They surface as
// slot-shaped rows so the existing lookup, allows() and lesson machinery
// admit them without a timetable.

const xclassBase = 2000000000

type xclass struct {
	ID        int64
	Kind      string // "general" | "grade"
	Grade     int
	Name      string
	Key       string
	Year      string
	CreatedBy string
	CreatedAt int64
}

func xclassID(kind string, grade int) int64 {
	if kind == "grade" {
		return xclassBase + int64(grade)
	}
	return xclassBase + 20
}

func xclassName(kind string, grade int) string {
	if kind == "grade" {
		return "کلاس پایه‌ای " + gradeWord(grade)
	}
	return "کلاس کلی"
}

func xclassKey(kind string, grade int) string {
	if kind == "grade" {
		return "grade-" + strconv.Itoa(grade)
	}
	return "general"
}

// gradeWord mirrors cl_grade_word.
func gradeWord(grade int) string {
	words := [...]string{"", "اول", "دوم", "سوم", "چهارم", "پنجم", "ششم", "هفتم", "هشتم", "نهم", "دهم", "یازدهم", "دوازدهم"}
	if grade >= 1 && grade <= 12 {
		return words[grade]
	}
	return ""
}

// xclassGradePattern mirrors cl_grade_number's numeric branch: an isolated
// ASCII digit group of1..12 where separators stay in place, so «7/1» is grade
// 7 while «11» and «12» keep their meaning.
var xclassGradePattern = regexp.MustCompile(`(?:^|[^0-9])(1[0-2]|[1-9])(?:[^0-9]|$)`)

// gradeNumber mirrors cl_grade_number: the grade (1..12) inferred from a
// school class name, longest word first because «یازدهم» contains «دهم» and
// «دوازدهم» contains it too.
func gradeNumber(name string) (int, bool) {
	words := [...]struct {
		word  string
		grade int
	}{
		{"دوازدهم", 12}, {"یازدهم", 11}, {"دهم", 10}, {"نهم", 9}, {"هشتم", 8}, {"هفتم", 7},
		{"ششم", 6}, {"پنجم", 5}, {"چهارم", 4}, {"سوم", 3}, {"دوم", 2}, {"اول", 1},
	}
	flat := schoolClassKey(name)
	for _, w := range words {
		if strings.Contains(flat, w.word) {
			return w.grade, true
		}
	}
	if m := xclassGradePattern.FindStringSubmatch(digits(name)); m != nil {
		if n, e := strconv.Atoi(m[1]); e == nil {
			return n, true
		}
	}
	return 0, false
}

// xclasses returns the virtual classes of the current year, gated by the same
// feature switches as creation (cl_virtual_classes).
func (p *portal) xclasses(year string) []xclass {
	opt := p.options()
	rows, err := p.db.Query(`SELECT id,kind,grade,name,xkey,year,created_by,created_at FROM xclasses`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []xclass
	for rows.Next() {
		var x xclass
		if rows.Scan(&x.ID, &x.Kind, &x.Grade, &x.Name, &x.Key, &x.Year, &x.CreatedBy, &x.CreatedAt) != nil {
			continue
		}
		if x.Year != year {
			continue
		}
		if x.Kind == "grade" && !opt.GradeClasses {
			continue
		}
		if x.Kind == "general" && !opt.GeneralClass {
			continue
		}
		out = append(out, x)
	}
	return out
}

// virtualSlots shapes the runtime classes as schedule rows: id "x-<id>", the
// label as class name, no day or period, and the xclass_kind/xclass_grade
// markers allows() and the lesson handlers branch on. A teacher-created class
// names its creator as the timetable owner; an admin-created one has none, so
// any staff member may hold it (Class42's teacher0 rule).
func (p *portal) virtualSlots(s *school) []row {
	if s == nil {
		return nil
	}
	out := []row{}
	for _, x := range p.xclasses(s.Year) {
		teacher := ""
		if t, ok := strings.CutPrefix(x.CreatedBy, "teacher-"); ok {
			teacher = t
		}
		out = append(out, row{
			"id":            "x-" + strconv.FormatInt(x.ID, 10),
			"class_name":    x.Name,
			"subject_name":  "کلاس تجمیعی",
			"teacher_id":    teacher,
			"day_of_week":   "",
			"period_num":    "",
			"academic_year": x.Year,
			"xclass_kind":   x.Kind,
			"xclass_grade":  strconv.Itoa(x.Grade),
		})
	}
	return out
}
