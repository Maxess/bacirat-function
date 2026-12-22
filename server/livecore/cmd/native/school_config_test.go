package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSchoolBridgeConfigHandoff(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "school.json")
	key := strings.Repeat("a", 64)
	raw := `{"url":"https://school.example.org/plugins/class-bridge.php","key":"` + key + `"}`
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := readSchoolBridge(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.URL != "https://school.example.org/plugins/class-bridge.php" || cfg.Key != key {
		t.Fatalf("bridge handoff changed: %#v", cfg)
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := readSchoolBridge(path); err == nil {
		t.Fatal("accepted a school key readable by other users")
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"url":"https://school.example.org/plugins/class-bridge.php","key":"`+key+`","password":"do-not-copy"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readSchoolBridge(path); err == nil {
		t.Fatal("accepted unrelated legacy credentials")
	}
	for _, invalid := range []string{
		`{"url":"http://school.example.org/plugins/class-bridge.php","key":"` + key + `"}`,
		`{"url":"https://school.example.org/plugins/class-bridge.php","key":"short"}`,
		`{"url":"https://user@school.example.org/plugins/class-bridge.php","key":"` + key + `"}`,
		`{"url":"https://school.example.org:bad/plugins/class-bridge.php","key":"` + key + `"}`,
		`{"url":"https://school.example.org/plugins/class-bridge.php","url":"https://other.example.org/plugins/class-bridge.php","key":"` + key + `"}`,
		`{"url":"https://school.example.org/plugins/class-bridge.php","URL":"https://other.example.org/plugins/class-bridge.php","key":"` + key + `"}`,
		`{"url":"https://school.example.org/plugins/class-bridge.php","key":"` + key + `","key":"` + key + `"}`,
	} {
		if err := os.WriteFile(path, []byte(invalid), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := readSchoolBridge(path); err == nil {
			t.Fatalf("accepted invalid bridge configuration: %s", invalid)
		}
	}
}

func TestLoadSchoolBridgePreservesCredentialHandoff(t *testing.T) {
	t.Setenv("CREDENTIALS_DIRECTORY", "")
	if cfg, err := loadSchoolBridge(""); err != nil || cfg.URL != "" || cfg.Key != "" {
		t.Fatalf("empty optional configuration: %#v, %v", cfg, err)
	}
	if _, err := loadSchoolBridge(filepath.Join(t.TempDir(), "missing.json")); err == nil {
		t.Fatal("accepted an explicitly requested missing configuration")
	}
	dir := t.TempDir()
	key := strings.Repeat("b", 64)
	raw := `{"url":"https://school.example.org/plugins/class-bridge.php","key":"` + key + `"}`
	if err := os.WriteFile(filepath.Join(dir, "school.json"), []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CREDENTIALS_DIRECTORY", dir)
	cfg, err := loadSchoolBridge("")
	if err != nil || cfg.Key != key {
		t.Fatalf("systemd credential handoff failed: %#v, %v", cfg, err)
	}
}
