// Package fsutil holds file system helpers shared by the packages that write
// to the data directory.
package fsutil

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
)

// TempName returns the hidden temporary name used while writing name, e.g.
// ".series.json.tmp-3f2a9c1b". Names starting with "." are skipped by the
// library scanner, and leftovers are removed at startup (spec §2.4).
func TempName(name string) string {
	return "." + name + ".tmp-" + randHex()
}

// OldName returns the hidden name a directory is moved to while it is being
// replaced, e.g. ".第1話.old-3f2a9c1b".
func OldName(name string) string {
	return "." + name + ".old-" + randHex()
}

func randHex() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// WriteFile writes the data produced by write to name atomically: it writes a
// temporary file in the same directory, syncs it, and renames it over name.
// On failure the temporary file is removed and name is left untouched.
func WriteFile(name string, perm os.FileMode, write func(io.Writer) error) error {
	dir, base := filepath.Split(name)
	root, err := os.OpenRoot(dirOrDot(dir))
	if err != nil {
		return err
	}
	defer root.Close()
	return WriteFileIn(root, base, perm, write)
}

// WriteFileIn is WriteFile for a slash-separated name inside root.
func WriteFileIn(root *os.Root, name string, perm os.FileMode, write func(io.Writer) error) (err error) {
	dir, base := path.Split(name)
	tmp := dir + TempName(base)
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			f.Close()
			root.Remove(tmp)
		}
	}()
	if err = write(f); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return root.Rename(tmp, name)
}

// WriteJSON writes v as 2-space indented JSON to name atomically.
func WriteJSON(name string, v any) error {
	data, err := marshal(name, v)
	if err != nil {
		return err
	}
	return WriteFile(name, 0o644, writeBytes(data))
}

// WriteJSONIn is WriteJSON for a slash-separated name inside root.
func WriteJSONIn(root *os.Root, name string, v any) error {
	data, err := marshal(name, v)
	if err != nil {
		return err
	}
	return WriteFileIn(root, name, 0o644, writeBytes(data))
}

func marshal(name string, v any) ([]byte, error) {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode %s: %w", path.Base(filepath.ToSlash(name)), err)
	}
	return append(data, '\n'), nil
}

func writeBytes(data []byte) func(io.Writer) error {
	return func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	}
}

func dirOrDot(dir string) string {
	if dir == "" {
		return "."
	}
	return dir
}
