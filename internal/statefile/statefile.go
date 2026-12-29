// Package statefile reads and writes the small JSON files that say which keys and certificates
// there are. The MCP server is another process with the same files.
package statefile

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/diver80/mailcove/internal/config"
)

// Read fills v from the file p. ok is false when there is nothing to take over: no file, or a
// damaged one, which is kept under another name because the next Write would replace it. An error
// says that the file is there but could not be read: it must not be written over.
func Read(p string, v any) (ok bool, err error) {
	raw, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if json.Unmarshal(raw, v) != nil {
		return false, os.Rename(p, p+".damaged-"+time.Now().UTC().Format("20060102T150405"))
	}
	return true, nil
}

// ReadBackup is Read for a file written with Backup: if it is missing or damaged, its copy counts.
func ReadBackup(p string, v any) (ok bool, err error) {
	if ok, err := Read(p, v); ok || err != nil {
		return ok, err
	}
	return Read(p+".bak", v)
}

// Locked runs fn while no other process changes the files that p stands for.
func Locked(p string, fn func() error) error { return config.WithFileLock(p, fn) }

// File is a file and what it is to say.
type File struct {
	Path  string
	Value any
	// Backup keeps a second copy next to it, for what cannot be put together again: the names under
	// which the keychain holds the own keys.
	Backup bool
}

// Write replaces the files, in this order. All are written out before the first one counts, or a
// full disk could leave half a change. A file that says the same already is left alone.
func Write(files ...File) error {
	var ready []string
	stage := func(p string, raw []byte) error {
		if old, err := os.ReadFile(p); err == nil && bytes.Equal(old, raw) {
			return nil
		}
		ready = append(ready, p)
		return writeSynced(p+".tmp", raw)
	}
	for _, f := range files {
		raw, err := json.MarshalIndent(f.Value, "", "  ")
		if err != nil {
			return err
		}
		if err := stage(f.Path, raw); err != nil {
			return err
		}
		if f.Backup {
			if err := stage(f.Path+".bak", raw); err != nil {
				return err
			}
		}
	}
	for _, p := range ready {
		if err := os.Rename(p+".tmp", p); err != nil && !strings.HasSuffix(p, ".bak") {
			return err // without its copy the file still counts, and the next change makes it again
		}
	}
	return nil
}

func writeSynced(p string, raw []byte) error {
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(raw)
	if err == nil {
		err = f.Sync() // or a power loss leaves an empty file under the final name
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}
