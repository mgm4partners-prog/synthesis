package vault

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

// ProcessLock is held independently of the rebuildable catalogue.
type ProcessLock struct {
	db   *sql.DB
	conn *sql.Conn
}

var ErrAlreadyOpen = errors.New("this vault is already open in another Synthesis process")

func AcquireProcessLock(ctx context.Context, root string) (*ProcessLock, error) {
	path := filepath.Join(root, ".synthesis-lock.db")
	info, err := os.Lstat(path)
	if err == nil && (!info.Mode().IsRegular() || info.Size() > 1<<20) {
		return nil, errors.New("vault process lock must be a small ordinary file")
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	conn, err := db.Conn(ctx)
	if err != nil {
		db.Close()
		return nil, err
	}
	for _, statement := range []string{
		"PRAGMA busy_timeout = 0",
		"CREATE TABLE IF NOT EXISTS vault_owner (singleton INTEGER PRIMARY KEY CHECK (singleton = 1))",
		"BEGIN EXCLUSIVE",
		"INSERT OR IGNORE INTO vault_owner (singleton) VALUES (1)",
	} {
		if _, err := conn.ExecContext(ctx, statement); err != nil {
			conn.Close()
			db.Close()
			if strings.Contains(strings.ToLower(err.Error()), "locked") || strings.Contains(strings.ToLower(err.Error()), "busy") {
				return nil, ErrAlreadyOpen
			}
			return nil, fmt.Errorf("acquire vault process lock: %w", err)
		}
	}
	return &ProcessLock{db: db, conn: conn}, nil
}

func (lock *ProcessLock) Release() error {
	if lock == nil || lock.conn == nil {
		return nil
	}
	_, rollbackErr := lock.conn.ExecContext(context.Background(), "ROLLBACK")
	closeErr := lock.conn.Close()
	lock.conn = nil
	if err := lock.db.Close(); err != nil && closeErr == nil {
		closeErr = err
	}
	if rollbackErr != nil {
		return rollbackErr
	}
	return closeErr
}
