package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

const driveProtectedRecord = "protected-directories"

// Root grants resolve trusted OS-selected aliases (for example /var on macOS).
// Apply that same identity to private paths, including a not-yet-created leaf.
func driveResolvedPath(name string) (string, error) {
	if !filepath.IsAbs(name) || filepath.Clean(name) != name {
		return "", ErrInvariant
	}
	var missing []string
	for {
		resolved, err := filepath.EvalSymlinks(name)
		if err == nil {
			for j := len(missing) - 1; j >= 0; j-- {
				resolved = filepath.Join(resolved, missing[j])
			}
			return resolved, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if info, statErr := os.Lstat(name); statErr == nil && info.Mode()&os.ModeSymlink != 0 {
			return "", ErrInvariant
		}
		parent := filepath.Dir(name)
		if parent == name {
			return "", err
		}
		missing = append(missing, filepath.Base(name))
		name = parent
	}
}

func drivePathsOverlap(a, b string) bool {
	a = norm.NFC.String(cases.Fold().String(filepath.Clean(a)))
	b = norm.NFC.String(cases.Fold().String(filepath.Clean(b)))
	return a == b || strings.HasPrefix(a, b+string(filepath.Separator)) || strings.HasPrefix(b, a+string(filepath.Separator)) || a == string(filepath.Separator) || b == string(filepath.Separator)
}

func driveProtectedPaths(ctx context.Context, tx *sql.Tx) ([]string, error) {
	var raw string
	err := tx.QueryRowContext(ctx, "SELECT data FROM drive_records WHERE kind='account' AND id=?", driveProtectedRecord).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var record struct {
		Paths []string `json:"protectedDirectories"`
	}
	err = json.Unmarshal([]byte(raw), &record)
	return record.Paths, err
}

func checkDriveProtectedRoot(ctx context.Context, tx *sql.Tx, name string) error {
	paths, err := driveProtectedPaths(ctx, tx)
	if err != nil {
		return err
	}
	if len(paths) == 0 {
		return nil
	}
	name, err = driveResolvedPath(name)
	if err != nil {
		return err
	}
	for _, private := range paths {
		private, err = driveResolvedPath(private)
		if err != nil {
			return err
		}
		if drivePathsOverlap(name, private) {
			return errors.Join(ErrRootOverlap, ErrInvariant)
		}
	}
	return nil
}

// RegisterDriveProtectedPath is trusted startup configuration, not a browser
// command. It fences current and future root grants before any secret is stored.
// Old locations remain fenced after a configuration change or disconnect.
func (s *Store) RegisterDriveProtectedPath(ctx context.Context, name string) error {
	name, err := driveResolvedPath(name)
	if err != nil {
		return err
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT path FROM roots WHERE forgotten=0")
		if err != nil {
			return err
		}
		for rows.Next() {
			var root string
			if err := rows.Scan(&root); err != nil {
				rows.Close()
				return err
			}
			root, err = driveResolvedPath(root)
			if err != nil {
				rows.Close()
				return err
			}
			if drivePathsOverlap(root, name) {
				rows.Close()
				return ErrRootOverlap
			}
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		paths, err := driveProtectedPaths(ctx, tx)
		if err != nil {
			return err
		}
		for _, path := range paths {
			if path == name {
				return nil
			}
		}
		if len(paths) >= 200 {
			return ErrBusy
		}
		data, err := json.Marshal(struct {
			Paths []string `json:"protectedDirectories"`
		}{append(paths, name)})
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO drive_records(kind,id,data,updated_ns) VALUES('account',?,?,0)
			ON CONFLICT(kind,id) DO UPDATE SET data=excluded.data,revision=drive_records.revision+1`, driveProtectedRecord, string(data))
		return err
	})
}
