package provider

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"unicode/utf8"
)

const maxProfileFileBytes = 64 * 1024

// LoadProfile reads only non-secret provider metadata. Missing settings use
// environment providers; malformed settings fail closed.
func LoadProfile(path string) (*Profile, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, errors.New("Unable to read provider settings")
	}
	if !info.Mode().IsRegular() || info.Size() > maxProfileFileBytes {
		return nil, errors.New("Saved provider settings are invalid")
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.New("Unable to read provider settings")
	}
	if !utf8.Valid(content) {
		return nil, errors.New("Saved provider settings are invalid")
	}
	var profile Profile
	if err := json.Unmarshal(content, &profile); err != nil {
		return nil, errors.New("Saved provider settings are invalid")
	}
	validated, err := ValidateProfile(profile)
	if err != nil {
		return nil, fmt.Errorf("Saved provider settings are invalid: %w", err)
	}
	return &validated, nil
}

func SaveProfile(path string, value Profile) (Profile, error) {
	profile, err := ValidateProfile(value)
	if err != nil {
		return Profile{}, err
	}
	content, err := json.MarshalIndent(profile, "", "  ")
	if err != nil {
		return Profile{}, err
	}
	content = append(content, '\n')
	directory := filepath.Dir(path)
	if err := os.MkdirAll(directory, 0700); err != nil {
		return Profile{}, err
	}
	temporary, err := os.CreateTemp(directory, ".synthesis-provider-*.tmp")
	if err != nil {
		return Profile{}, err
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if err := temporary.Chmod(0600); err != nil {
		temporary.Close()
		return Profile{}, err
	}
	if _, err := temporary.Write(content); err != nil {
		temporary.Close()
		return Profile{}, err
	}
	if err := temporary.Sync(); err != nil {
		temporary.Close()
		return Profile{}, err
	}
	if err := temporary.Close(); err != nil {
		return Profile{}, err
	}
	if err := os.Rename(temporaryPath, path); err != nil {
		return Profile{}, err
	}
	return profile, nil
}
