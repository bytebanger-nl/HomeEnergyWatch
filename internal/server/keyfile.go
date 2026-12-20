package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// keyLists is what a keyFile holds: an order of keys and the keys the user
// hid. Empty lists mean the PWA's default.
type keyLists struct {
	Order  []string `json:"order"`
	Hidden []string `json:"hidden,omitempty"`
}

// keyFile is a small JSON file in the data directory with keyLists, shared
// by every client: the order of the tab row (TabOrder) and the layout of the
// dashboard (DashboardLayout). clean (optional) drops keys that are no
// longer used from read or set lists; check then validates them before they
// are used.
type keyFile struct {
	path  string
	check func(keyLists) error
	clean func(keyLists) keyLists

	mu    sync.RWMutex
	lists keyLists
}

// loadKeyFile reads path; a missing file means the default (empty lists). On
// a damaged file the lists stay empty and the error is returned, so the
// caller can warn and carry on.
func loadKeyFile(path string, check func(keyLists) error, clean func(keyLists) keyLists) (*keyFile, error) {
	f := &keyFile{path: path, check: check, clean: clean}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return f, err
	}
	var l keyLists
	if err := json.Unmarshal(b, &l); err != nil {
		return f, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	l = f.cleaned(l)
	if err := check(l); err != nil {
		return f, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	f.lists = l
	return f, nil
}

// get returns a copy of the stored lists, never nil slices.
func (f *keyFile) get() keyLists {
	if f == nil {
		return keyLists{Order: []string{}, Hidden: []string{}}
	}
	f.mu.RLock()
	defer f.mu.RUnlock()
	return keyLists{Order: append([]string{}, f.lists.Order...), Hidden: append([]string{}, f.lists.Hidden...)}
}

// cleaned is l without the keys clean drops.
func (f *keyFile) cleaned(l keyLists) keyLists {
	if f.clean == nil {
		return l
	}
	return f.clean(l)
}

// set cleans, checks and stores l.
func (f *keyFile) set(l keyLists) error {
	l = f.cleaned(l)
	if err := f.check(l); err != nil {
		return err
	}
	b, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	tmp := f.path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return fmt.Errorf("opslaan: %w", err)
	}
	if err := os.Rename(tmp, f.path); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("opslaan: %w", err)
	}
	f.lists = l
	return nil
}

// checkKeys accepts at most max keys, each once: one of fixed, or prefix
// followed by a positive id (an object of the user's own, such as a tab or
// a tile). what names the thing in errors ("tabblad", "tegel"), whats in
// the plural ("tabbladen", "tegels").
func checkKeys(keys, fixed []string, prefix string, max int, what, whats string) error {
	if len(keys) > max {
		return fmt.Errorf("te veel %s (hooguit %d)", whats, max)
	}
	seen := make(map[string]bool, len(keys))
	for _, k := range keys {
		if seen[k] {
			return fmt.Errorf("%s %q staat er twee keer in", what, k)
		}
		seen[k] = true
		if id, ok := strings.CutPrefix(k, prefix); ok {
			if n, err := strconv.ParseInt(id, 10, 64); err != nil || n <= 0 || strconv.FormatInt(n, 10) != id {
				return fmt.Errorf("onbekend %s %q", what, k)
			}
			continue
		}
		known := false
		for _, f := range fixed {
			known = known || f == k
		}
		if !known {
			return fmt.Errorf("onbekend %s %q", what, k)
		}
	}
	return nil
}
