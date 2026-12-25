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
}
