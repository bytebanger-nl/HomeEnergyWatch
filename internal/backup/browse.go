package backup

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
)

// Listing is one step of the folder picker: the folders inside Path (full
// paths), and the roots to start from. Path is empty at the top level, where
// Roots are the drives (Windows) or "/" (Linux). Only folders are listed.
type Listing struct {
	Path   string   `json:"path"`
	Parent string   `json:"parent"`
	Roots  []string `json:"roots"`
	Dirs   []string `json:"dirs"`
}

// Browse lists the folders inside path on the gateway. An empty path gives the
// roots. The picker only reads folder names; it creates and changes nothing.
func Browse(path string) (Listing, error) {
	roots := Roots()
	if path == "" {
		return Listing{Roots: roots, Dirs: []string{}}, nil
	}
	if !filepath.IsAbs(path) {
		return Listing{}, fmt.Errorf("het pad moet absoluut zijn")
	}
	path = filepath.Clean(path)
	entries, err := os.ReadDir(path)
	if err != nil {
		return Listing{}, fmt.Errorf("kan de map niet lezen: %w", err)
	}
	dirs := []string{}
	for _, e := range entries {
		if e.IsDir() {
			dirs = append(dirs, filepath.Join(path, e.Name()))
		}
	}
	sort.Strings(dirs)
	parent := filepath.Dir(path)
	if parent == path {
		parent = "" // a root: back to the roots
	}
	return Listing{Path: path, Parent: parent, Roots: roots, Dirs: dirs}, nil
}

// Roots gives the starting points of the picker: every existing drive on
// Windows, "/" elsewhere.
func Roots() []string {
	if runtime.GOOS != "windows" {
		return []string{"/"}
	}
	var roots []string
	for c := 'A'; c <= 'Z'; c++ {
		root := string(c) + `:\`
		if fi, err := os.Stat(root); err == nil && fi.IsDir() {
			roots = append(roots, root)
		}
	}
	return roots
}
