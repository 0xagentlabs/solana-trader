package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// prepareDatabase uses a private file in a directory other users cannot
// modify. SQLite derives WAL and SHM permissions from the database file.
func prepareDatabase(path string) error {
	if path == "" || path == ":memory:" || strings.HasPrefix(path, "file:") || strings.ContainsAny(path, "?\x00") {
		return errors.New("DATABASE_PATH must be an ordinary local file path, not a SQLite URI")
	}
	dir := filepath.Dir(path)
	info, err := os.Stat(dir)
	if err != nil {
		return fmt.Errorf("database directory: %w", err)
	}
	if !info.IsDir() || info.Mode().Perm()&0022 != 0 {
		return errors.New("database directory must be a directory not writable by group or others")
	}

	// O_EXCL avoids following an existing symlink or overwriting a database.
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if err == nil {
		if err = f.Close(); err != nil {
			return fmt.Errorf("close new database: %w", err)
		}
	} else if !errors.Is(err, os.ErrExist) {
		return fmt.Errorf("create database: %w", err)
	}
	for _, candidate := range []string{path, path + "-wal", path + "-shm", path + "-journal"} {
		info, err := os.Lstat(candidate)
		if errors.Is(err, os.ErrNotExist) && candidate != path {
			continue
		}
		if err != nil {
			return fmt.Errorf("inspect %s: %w", candidate, err)
		}
		if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
			return fmt.Errorf("%s must be a regular file with mode 0600; stop the service and fix its permissions", candidate)
		}
	}
	return nil
}
