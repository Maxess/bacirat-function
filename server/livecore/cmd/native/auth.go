package main

import (
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/bcrypt"
	"net/http"
	"strings"
)

// Match the school's PHP password_hash formats. Bound the cost of imported hashes.
func verifyPassword(hash, password string) bool {
	if password == "" {
		return false
	}
	if strings.HasPrefix(hash, "$2") {
		cost, err := bcrypt.Cost([]byte(hash))
		return err == nil && cost <= 14 && bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
	}
	fields := strings.Split(hash, "$")
	if len(fields) != 6 || fields[0] != "" || fields[2] != "v=19" || fields[1] != "argon2id" && fields[1] != "argon2i" {
		return false
	}
	var mem, t uint32
	var threads uint8
	if _, err := fmt.Sscanf(fields[3], "m=%d,t=%d,p=%d", &mem, &t, &threads); err != nil || mem < 8*uint32(threads) || mem > 131072 || t == 0 || t > 10 || threads == 0 || threads > 8 {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(fields[4])
	if err != nil || len(salt) < 8 || len(salt) > 64 {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(fields[5])
	if err != nil || len(want) != 32 {
		return false
	}
	derive := argon2.IDKey
	if fields[1] == "argon2i" {
		derive = argon2.Key
	}
	return subtle.ConstantTimeCompare(want, derive([]byte(password), salt, t, mem, threads, 32)) == 1
}
func canManageClasses(r row) bool {
	if r.S("role") == "super_admin" {
		return true
	}
	var permissions any = r["permissions"]
	if text, ok := permissions.(string); ok {
		if json.Unmarshal([]byte(text), &permissions) != nil {
			return false
		}
	}
	allowed := func(v any) bool { return v == "all" || v == "manage_classes" }
	switch items := permissions.(type) {
	case []any:
		for _, v := range items {
			if allowed(v) {
				return true
			}
		}
	case map[string]any:
		for _, v := range items {
			if allowed(v) {
				return true
			}
		}
	}
	return false
}
func (u *person) super() bool {
	return u != nil && u.Role == "admin" && u.User.S("role") == "super_admin"
}
func (p *portal) loginPage(w http.ResponseWriter, r *http.Request, code int, message string) {
	role := r.PostForm.Get("role")
	if role != "admin" && role != "teacher" && role != "student" {
		role = "student"
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	pages.ExecuteTemplate(w, "login.html", response{"Role": role, "User": r.PostForm.Get("user"), "Error": message, "School": p.loadSchool() != nil, "Brand": p.brand()})
}

// School logins may have been stored by PHP htmlspecialchars(ENT_QUOTES).
// Never apply these transformations to passwords or to account permissions.
func adminKey(name string) string {
	return strings.ToLower(strings.NewReplacer("ي", "ی", "ك", "ک", "\u200e", "", "\u200f", "", "\ufeff", "").Replace(digits(strings.TrimSpace(name))))
}
func (s *school) adminLogin(login string) (*person, string) {
	login = strings.TrimSpace(login)
	key := adminKey(login)
	if key == "" {
		return nil, "username-not-found"
	}
	escaped := strings.NewReplacer("&", "&amp;", "\"", "&quot;", "'", "&#039;", "<", "&lt;", ">", "&gt;").Replace(login)
	best := 3
	var found row
	ambiguous := false
	for _, a := range s.Admins {
		name := a.S("login_name")
		priority := 3
		switch {
		case name == login:
			priority = 0
		case name == escaped:
			priority = 1
		case adminKey(name) == key || adminKey(name) == adminKey(escaped):
			priority = 2
		default:
			continue
		}
		if priority < best {
			found = a
			best = priority
			ambiguous = false
		} else if priority == best {
			ambiguous = true
		}
	}
	if found == nil {
		return nil, "username-not-found"
	}
	if ambiguous {
		return nil, "ambiguous-username"
	}
	if found.S("status") != "1" {
		return nil, "inactive"
	}
	if !canManageClasses(found) {
		return nil, "class-permission-missing"
	}
	u := s.account("admin", "id", found.S("id"))
	if u == nil || u.User.S("login_name") != found.S("login_name") {
		return nil, "invalid-account-id"
	}
	hash := found.S("login_hash")
	if strings.HasPrefix(hash, "$2") {
		if cost, e := bcrypt.Cost([]byte(hash)); e != nil || cost > 14 {
			return nil, "unsupported-bcrypt"
		}
	} else if !strings.HasPrefix(hash, "$argon2id$") && !strings.HasPrefix(hash, "$argon2i$") {
		return nil, "unsupported-hash"
	}
	return u, "password-not-verified"
}
