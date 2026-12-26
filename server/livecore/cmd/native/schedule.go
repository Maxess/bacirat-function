package main

import (
	"strconv"
	"strings"
	"unicode"
)

// schoolClassKey is the school-side cl_class_key contract. Class names are
// labels, but the school timetable, students and classes may use different
// separators or Persian digits for the same class. Keep the original labels
// for display and compare only this normalized key for access and rosters.
func schoolClassKey(value string) string {
	value = strings.NewReplacer("ي", "ی", "ك", "ک").Replace(digits(value))
	return strings.Map(func(r rune) rune {
		if r == '\u200c' || r == '_' || r == '/' || r == '-' ||
			unicode.IsSpace(r) || unicode.Is(unicode.Zs, r) ||
			unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) {
			return -1
		}
		return r
	}, strings.TrimSpace(value))
}

// schoolPeriodKey mirrors cl_period_key in the portal classroom. In
// particular, separators are removed before the prefix and ordinal words are
// interpreted, and only bells 1 through 12 are valid.
func schoolPeriodKey(value string) string {
	key := schoolClassKey(value)
	if strings.HasPrefix(key, "زنگ") {
		key = strings.TrimPrefix(key, "زنگ")
	} else if strings.HasPrefix(key, "ساعت") {
		key = strings.TrimPrefix(key, "ساعت")
	}
	for i, word := range [...]string{"اول", "دوم", "سوم", "چهارم", "پنجم", "ششم", "هفتم", "هشتم", "نهم", "دهم", "یازدهم", "دوازدهم"} {
		if key == word {
			return strconv.Itoa(i + 1)
		}
	}
	key = strings.TrimLeft(key, "0")
	if key == "" || len(key) > 2 {
		return ""
	}
	n, err := strconv.Atoi(key)
	if err != nil || n < 1 || n > 12 || strconv.Itoa(n) != key {
		return ""
	}
	return key
}
