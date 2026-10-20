package vault

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"
)

type ExportSnapshot struct {
	File      *os.File
	FileCount int
	path      string
}

func (snapshot *ExportSnapshot) Close() error {
	if snapshot == nil || snapshot.File == nil {
		return nil
	}
	err := snapshot.File.Close()
	snapshot.File = nil
	if removeErr := os.Remove(snapshot.path); err == nil {
		err = removeErr
	}
	return err
}

type exportFile struct {
	path, archivePath string
	info              os.FileInfo
}

func collectExportFile(root, path string, files *[]exportFile) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return errors.New("vault export does not follow symbolic links")
	}
	if info.Mode().IsRegular() {
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		archivePath := filepath.ToSlash(relative)
		if archivePath == "" || archivePath == "." || strings.HasPrefix(archivePath, "../") || strings.HasPrefix(archivePath, "/") {
			return errors.New("vault export encountered an unsafe path")
		}
		for _, r := range archivePath {
			if unicode.IsControl(r) {
				return errors.New("vault export encountered an unsafe path")
			}
		}
		*files = append(*files, exportFile{path, archivePath, info})
		return nil
	}
	if !info.IsDir() {
		return errors.New("vault export supports only regular files and directories")
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := collectExportFile(root, filepath.Join(path, entry.Name()), files); err != nil {
			return err
		}
	}
	return nil
}

// Export creates a stable tar snapshot of authoritative files only. The caller
// owns the snapshot and must Close it after streaming or cancellation.
func Export(root string) (*ExportSnapshot, error) {
	if _, err := EnsureManifest(root); err != nil {
		return nil, err
	}
	files := []exportFile{}
	for _, path := range []string{"vault.json", "schema.md", "notes", "sources", "history"} {
		if err := collectExportFile(root, filepath.Join(root, path), &files); err != nil {
			return nil, err
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].archivePath < files[j].archivePath })
	file, err := os.CreateTemp("", "synthesis-vault-export-*.tar")
	if err != nil {
		return nil, err
	}
	snapshot := &ExportSnapshot{File: file, FileCount: len(files), path: file.Name()}
	completed := false
	defer func() {
		if !completed {
			_ = snapshot.Close()
		}
	}()
	archive := tar.NewWriter(file)
	for _, entry := range files {
		header := &tar.Header{
			Name: entry.archivePath, Mode: 0644, Size: entry.info.Size(),
			ModTime: time.Unix(0, 0), Typeflag: tar.TypeReg, Format: tar.FormatUSTAR,
		}
		if err := archive.WriteHeader(header); err != nil {
			return nil, fmt.Errorf("export %s: %w", entry.archivePath, err)
		}
		input, err := os.Open(entry.path)
		if err != nil {
			return nil, err
		}
		copied, copyErr := io.CopyN(archive, input, entry.info.Size())
		closeErr := input.Close()
		if copyErr != nil {
			return nil, copyErr
		}
		if closeErr != nil {
			return nil, closeErr
		}
		if copied != entry.info.Size() {
			return nil, errors.New("vault export source changed during snapshot")
		}
	}
	if err := archive.Close(); err != nil {
		return nil, err
	}
	if err := file.Sync(); err != nil {
		return nil, err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	completed = true
	return snapshot, nil
}
