package vault

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

type Manifest struct {
	FormatVersion int    `json:"formatVersion"`
	VaultID       string `json:"vaultId"`
	CreatedAt     string `json:"createdAt"`
}

var (
	uuidPattern = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	isoPattern  = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{3}Z$`)
)

func validateManifest(m Manifest) error {
	if m.FormatVersion != 1 {
		return errors.New("vault manifest formatVersion must be 1")
	}
	if !uuidPattern.MatchString(m.VaultID) {
		return errors.New("vault manifest vaultId must be a UUID")
	}
	if !isoPattern.MatchString(m.CreatedAt) {
		return errors.New("vault manifest createdAt must be an ISO UTC timestamp")
	}
	if _, err := time.Parse("2006-01-02T15:04:05.000Z", m.CreatedAt); err != nil {
		return errors.New("vault manifest createdAt must be an ISO UTC timestamp")
	}
	return nil
}

func LoadManifest(root string) (Manifest, error) {
	path := filepath.Join(root, "vault.json")
	info, err := os.Lstat(path)
	if err != nil {
		return Manifest{}, err
	}
	if !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return Manifest{}, errors.New("vault manifest must be a small ordinary file")
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return Manifest{}, err
	}
	var m Manifest
	if err := json.Unmarshal(content, &m); err != nil {
		return Manifest{}, errors.New("vault manifest contains invalid JSON")
	}
	if err := validateManifest(m); err != nil {
		return Manifest{}, err
	}
	return m, nil
}

func EnsureManifest(root string) (Manifest, error) {
	if err := os.MkdirAll(root, 0700); err != nil {
		return Manifest{}, err
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return Manifest{}, err
	}
	id[6] = id[6]&0x0f | 0x40
	id[8] = id[8]&0x3f | 0x80
	m := Manifest{
		FormatVersion: 1,
		VaultID:       fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:]),
		CreatedAt:     time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
	}
	path := filepath.Join(root, "vault.json")
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, os.ErrExist) {
		return LoadManifest(root)
	}
	if err != nil {
		return Manifest{}, err
	}
	content, err := json.MarshalIndent(m, "", "  ")
	if err == nil {
		_, err = file.Write(append(content, '\n'))
	}
	closeErr := file.Close()
	if err != nil {
		return Manifest{}, err
	}
	if closeErr != nil {
		return Manifest{}, closeErr
	}
	return m, nil
}
