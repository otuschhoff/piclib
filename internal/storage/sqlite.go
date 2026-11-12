package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	"modernc.org/sqlite"
)

func Open(path string) (*sql.DB, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: absolute}
	q := u.Query()
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "busy_timeout(3000)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "synchronous(FULL)")
	q.Add("_pragma", "fullfsync(1)")
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return db, nil
}

// Backup uses SQLite's online backup API, including committed pages still in WAL.
func Backup(ctx context.Context, source *sql.DB, destination string) (result error) {
	file, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("reserve new backup destination: %w", err)
	}
	defer func() {
		if result != nil {
			if err := os.Remove(destination); err != nil {
				result = errors.Join(result, fmt.Errorf("remove failed backup: %w", err))
			}
		}
	}()
	if err := file.Close(); err != nil {
		return err
	}
	conn, err := source.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, conn.Close()) }()
	absolute, err := filepath.Abs(destination)
	if err != nil {
		return err
	}
	return conn.Raw(func(raw any) error {
		driver, ok := raw.(interface {
			NewBackup(string) (*sqlite.Backup, error)
		})
		if !ok {
			return fmt.Errorf("SQLite driver has no supported online-backup API")
		}
		u := url.URL{Scheme: "file", Path: absolute}
		backup, err := driver.NewBackup(u.String())
		if err != nil {
			return err
		}
		var stepErr error
		for {
			if stepErr = ctx.Err(); stepErr != nil {
				break
			}
			more, err := backup.Step(16)
			if err != nil || !more {
				stepErr = err
				break
			}
		}
		return errors.Join(stepErr, backup.Finish())
	})
}
