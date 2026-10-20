package catalogue

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

func portableSegments(value string) ([]string, error) {
	if value == "" || len(value) > 4096 {
		return nil, errors.New("catalogue file path is invalid")
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return nil, errors.New("catalogue file path is invalid")
		}
	}
	value = strings.ReplaceAll(value, "\\", "/")
	if strings.HasPrefix(value, "/") || (len(value) >= 3 && value[1] == ':' && value[2] == '/') {
		return nil, errors.New("catalogue file path must be vault-relative")
	}
	parts := strings.Split(value, "/")
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return nil, errors.New("catalogue file path must stay inside the vault")
		}
	}
	return parts, nil
}

func (db *DB) ResolvePath(stored string) (string, error) {
	parts, err := portableSegments(stored)
	if err != nil {
		return "", err
	}
	return filepath.Join(append([]string{db.root}, parts...)...), nil
}

func (db *DB) StorePath(path string) (string, error) {
	if filepath.IsAbs(path) {
		relative, err := filepath.Rel(db.root, filepath.Clean(path))
		if err != nil || relative == "" || relative == "." || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			return "", errors.New("catalogue file path must stay inside the vault")
		}
		path = relative
	}
	parts, err := portableSegments(path)
	if err != nil {
		return "", err
	}
	return strings.Join(parts, "/"), nil
}

func (db *DB) normaliseStoredPath(path, directory string) (string, error) {
	stored, err := db.StorePath(path)
	if err == nil {
		return stored, nil
	}
	normalised := strings.ReplaceAll(path, "\\", "/")
	marker := "/" + directory + "/"
	candidates := []string{}
	for searchStart := 0; searchStart < len(normalised); {
		relativeAt := strings.Index(normalised[searchStart:], marker)
		if relativeAt < 0 {
			break
		}
		at := searchStart + relativeAt
		candidate := normalised[at+1:]
		parts, parseErr := portableSegments(candidate)
		if parseErr == nil {
			candidates = append(candidates, strings.Join(parts, "/"))
		}
		searchStart = at + len(marker)
	}
	if len(candidates) == 1 {
		return candidates[0], nil
	}
	if len(candidates) > 1 {
		existing := []string{}
		for _, candidate := range candidates {
			resolved, resolveErr := db.ResolvePath(candidate)
			if resolveErr == nil {
				if _, statErr := os.Stat(resolved); statErr == nil {
					existing = append(existing, candidate)
				}
			}
		}
		if len(existing) == 1 {
			return existing[0], nil
		}
		return "", errors.New("legacy catalogue file path is ambiguous")
	}
	return "", err
}

func (db *DB) normaliseCataloguePaths(ctx context.Context) error {
	type change struct {
		table, path string
		id          int64
	}
	changes := []change{}
	for _, table := range []string{"notes", "sources"} {
		rows, err := db.conn.QueryContext(ctx, "SELECT id, file_path FROM "+table)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id int64
			var path string
			if err := rows.Scan(&id, &path); err != nil {
				rows.Close()
				return err
			}
			stored, err := db.normaliseStoredPath(path, table)
			if err != nil {
				rows.Close()
				return err
			}
			if stored != path {
				changes = append(changes, change{table, stored, id})
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
	}
	if len(changes) == 0 {
		return nil
	}
	return db.Immediate(ctx, func(conn *sql.Conn) error {
		for _, change := range changes {
			if _, err := conn.ExecContext(ctx, fmt.Sprintf("UPDATE %s SET file_path = ? WHERE id = ?", change.table), change.path, change.id); err != nil {
				return err
			}
		}
		return nil
	})
}
