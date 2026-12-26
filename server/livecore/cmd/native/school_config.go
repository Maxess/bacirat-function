package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
)

const defaultSchoolBridgeConfig = "/etc/baci-native/school.json"

// decodeSchoolBridge accepts only the small URL/key handoff used by the
// school plugin. In particular, do not pass the legacy portal.php array or
// database credentials to the native process.
func decodeSchoolBridge(raw []byte) (bridge, error) {
	var cfg bridge
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return bridge{}, errors.New("invalid school bridge configuration")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return bridge{}, errors.New("invalid school bridge configuration")
	}
	if err := cfg.validate(); err != nil {
		return bridge{}, err
	}
	return cfg, nil
}

// readSchoolBridge reads a regular, non-symlink file which is not accessible
// to other users. The service account may own a 0400 credential file; root can
// still replace it without making the key readable by other accounts.
func readSchoolBridge(path string) (bridge, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 8192 {
		return bridge{}, fmt.Errorf("private school bridge configuration required")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return bridge{}, err
	}
	return decodeSchoolBridge(raw)
}

// loadSchoolBridge preserves systemd's LoadCredential handoff and also supports
// a file-based handoff for an existing unit that must not be rewritten. An
// absent default file means that school sync is not configured; an explicitly
// supplied path is required to exist.
func loadSchoolBridge(path string) (bridge, error) {
	if dir := os.Getenv("CREDENTIALS_DIRECTORY"); dir != "" {
		// systemd owns the credential and its permissions. Preserve that
		// handoff instead of applying the host file-mode policy to it.
		raw, err := os.ReadFile(dir + "/school.json")
		if err != nil {
			return bridge{}, err
		}
		return decodeSchoolBridge(raw)
	}
	if path == "" {
		return bridge{}, nil
	}
	if _, err := os.Lstat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) && path == defaultSchoolBridgeConfig {
			return bridge{}, nil
		}
		return bridge{}, err
	}
	return readSchoolBridge(path)
}
