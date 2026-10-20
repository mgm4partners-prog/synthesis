package app

import (
	"path/filepath"

	"github.com/The-Strategy-Unit/synthesis/internal/wiki"
)

func SaveWikiSchema(root, value string) (string, error) {
	schema, err := wiki.ValidateSchema(value)
	if err != nil {
		return "", err
	}
	if err := replaceTextFile(filepath.Join(root, "schema.md"), schema); err != nil {
		return "", err
	}
	return schema, nil
}
