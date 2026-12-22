package main

import (
	"baci/livecore"
	"os"
	"path/filepath"
	"testing"
)

func TestReadNetworkConfigIsPrivateAndRetainsDefaults(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "network.json")
	raw := []byte(`{"TURN":"turn:turn.example.test:3478","Secret":"01234567890123456789012345678901"}`)
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	base := livecore.Network{SharedUDP: 18970}
	cfg, err := readNetworkConfig(path, base)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SharedUDP != base.SharedUDP || cfg.TURN == "" || cfg.Secret == "" {
		t.Fatalf("network defaults or TURN fields were lost: %#v", cfg)
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := readNetworkConfig(path, base); err == nil {
		t.Fatal("group/other-readable network config was accepted")
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"TURNN":"turn:example.test"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readNetworkConfig(path, base); err == nil {
		t.Fatal("unknown network field was accepted")
	}
	for _, invalid := range []string{
		`{"SharedUDP":18969,"SharedUDP":18970}`,
		`{"SharedUDP":18969,"sharedudp":18970}`,
		`{"TURN":"turn:one","TURN":"turn:two"}`,
		`{"SharedUDP":18969} {"SharedUDP":18970}`,
		`{"SharedUDP":18969,"SharedUDP":18970} trailing`,
	} {
		if err := os.WriteFile(path, []byte(invalid), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := readNetworkConfig(path, base); err == nil {
			t.Fatalf("accepted ambiguous network JSON: %s", invalid)
		}
	}
	if err := os.WriteFile(path, []byte(`{"SharedUDP":18969}`), 0600); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(dir, "network-alias.json")
	if err := os.Symlink(path, alias); err != nil {
		t.Fatal(err)
	}
	if _, err := readNetworkConfig(alias, base); err == nil {
		t.Fatal("accepted a symlinked network config")
	}
}
