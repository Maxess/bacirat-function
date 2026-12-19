package main

import (
	"net/http"
	"strings"
	"testing"
)

// The school connection is configured from the settings page itself: the
// admin pastes the plugin handoff, it validates, lands in bridge_cfg and
// takes effect immediately — no SSH, no service restart.
func TestBridgeSettingsForm(t *testing.T) {
	f := newFixture(t, true)
	id := f.identities()
	key := strings.Repeat("ab12", 16) //64 hex characters

	// Trial state: the handoff form is on the page, the sync button is not.
	page := f.do(id["local2"], http.MethodGet, "/admin/settings", "", 200)
	for _, want := range []string{`name="url"`, `name="key"`, "اتصال به مدرسه تنظیم نشده"} {
		if !strings.Contains(page, want) {
			t.Fatalf("trial settings page missing %q", want)
		}
	}
	if strings.Contains(page, "همگام‌سازی با مدرسه") {
		t.Fatal("sync button offered without a bridge")
	}

	// Only full admins may touch the handoff.
	f.do(id["teacher"], http.MethodPost, "/admin/settings", "action=bridge&url=https://school.test/bridge&key="+key, 403)
	f.do(id["student"], http.MethodPost, "/admin/settings", "action=bridge&url=https://school.test/bridge&key="+key, 403)

	// Validation: non-HTTPS URL, short key, non-hex key.
	f.do(id["local2"], http.MethodPost, "/admin/settings", "action=bridge&url=http://school.test/bridge&key="+key, 400)
	f.do(id["local2"], http.MethodPost, "/admin/settings", "action=bridge&url=https://school.test/bridge&key=short", 400)
	f.do(id["local2"], http.MethodPost, "/admin/settings", "action=bridge&url=https://school.test/bridge&key="+strings.Repeat("z", 64), 400)

	// Save: the value is live on the very next call, without a restart.
	f.do(id["local2"], http.MethodPost, "/admin/settings", "action=bridge&url=https://127.0.0.1:1/bridge&key="+key, 303)
	if b := f.p.bridge(); b.URL != "https://127.0.0.1:1/bridge" || b.Key != key {
		t.Fatalf("bridge() = %+v", b)
	}
	page = f.do(id["local2"], http.MethodGet, "/admin/settings", "", 200)
	if !strings.Contains(page, "اتصال به مدرسه برقرار است") || !strings.Contains(page, "https://127.0.0.1:1/bridge") {
		t.Fatalf("connected state missing: %s", page)
	}
	if !strings.Contains(page, "همگام‌سازی با مدرسه") || !strings.Contains(page, `name="action" value="bridge-clear"`) {
		t.Fatalf("sync/clear controls missing: %s", page)
	}
	if strings.Contains(page, key) {
		t.Fatal("shared key leaked into the page")
	}

	// The sync gate now passes the connection check; the unreachable bridge
	// fails at the fetch with the usual retryable error, not a400.
	body := f.do(id["local2"], http.MethodPost, "/admin/settings", "action=sync", 502)
	if strings.Contains(body, "تنظیم نشده") {
		t.Fatal(body)
	}

	// Clearing falls back to the boot-time handoff (the fixture carries a
	// key-only value for serial proofs, so trial mode is URL == "").
	f.do(id["local2"], http.MethodPost, "/admin/settings", "action=bridge-clear", 303)
	if b := f.p.bridge(); b.URL != "" {
		t.Fatalf("clear left %+v", b)
	}
	page = f.do(id["local2"], http.MethodGet, "/admin/settings", "", 200)
	if !strings.Contains(page, "اتصال به مدرسه تنظیم نشده") {
		t.Fatal("trial state not restored")
	}
}
