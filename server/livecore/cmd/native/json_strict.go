package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
	"unicode/utf8"
)

// rejectDuplicateJSONKeys makes private configuration parsing fail closed.
// encoding/json otherwise keeps the last value for a duplicate object key,
// which can make a provisioned credential differ between Go and shell tools.
func rejectDuplicateJSONKeys(raw []byte) error {
	if !utf8.Valid(raw) {
		return errors.New("invalid UTF-8 in JSON")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	var value func() error
	value = func() error {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		delim, ok := tok.(json.Delim)
		if !ok {
			return nil
		}
		switch delim {
		case '{':
			seen := make(map[string]struct{})
			for dec.More() {
				keyToken, err := dec.Token()
				if err != nil {
					return err
				}
				key, ok := keyToken.(string)
				if !ok {
					return errors.New("invalid JSON object key")
				}
				// encoding/json matches struct fields case-insensitively. Treat
				// case variants as duplicates too, rather than letting the last
				// spelling silently choose a credential or network value.
				folded := strings.ToLower(key)
				if _, exists := seen[folded]; exists {
					return fmt.Errorf("duplicate JSON field %q", key)
				}
				seen[folded] = struct{}{}
				if err := value(); err != nil {
					return err
				}
			}
			end, err := dec.Token()
			if err != nil || end != json.Delim('}') {
				return errors.New("unterminated JSON object")
			}
		case '[':
			for dec.More() {
				if err := value(); err != nil {
					return err
				}
			}
			end, err := dec.Token()
			if err != nil || end != json.Delim(']') {
				return errors.New("unterminated JSON array")
			}
		default:
			return errors.New("invalid JSON delimiter")
		}
		return nil
	}
	if err := value(); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		if err == nil {
			return errors.New("multiple JSON values")
		}
		return err
	}
	return nil
}

// decodeStrictJSON decodes exactly one JSON value, rejects duplicate keys at
// every nesting level, and optionally rejects unknown struct fields.
func decodeStrictJSON(raw []byte, dst any, disallowUnknown bool) error {
	if err := rejectDuplicateJSONKeys(raw); err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if disallowUnknown {
		dec.DisallowUnknownFields()
	}
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return errors.New("multiple JSON values")
	}
	return nil
}

// privateRegularFile also checks ownership. A root-provisioned 0400 credential
// remains valid for the service account through systemd's credential handoff;
// an unrelated user's file is never accepted merely because its mode is 0600.
func privateRegularFile(info os.FileInfo) bool {
	if info == nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return false
	}
	return stat.Uid == 0 || stat.Uid == uint32(os.Getuid())
}
