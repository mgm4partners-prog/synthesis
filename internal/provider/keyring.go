package provider

import (
	"errors"
	"strings"
	"unicode"

	keyring "github.com/zalando/go-keyring"
)

const keyringService = "com.strategyunit.synthesis"

type SecretKind string

const (
	ChatSecret      SecretKind = "llm"
	EmbeddingSecret SecretKind = "embedding"
)

type keyringBackend interface {
	Get(service, account string) (string, error)
	Set(service, account, value string) error
	Delete(service, account string) error
}

type nativeKeyring struct{}

func (nativeKeyring) Get(service, account string) (string, error) {
	return keyring.Get(service, account)
}
func (nativeKeyring) Set(service, account, value string) error {
	return keyring.Set(service, account, value)
}
func (nativeKeyring) Delete(service, account string) error {
	return keyring.Delete(service, account)
}

type SecretStore struct{ backend keyringBackend }

func NewSecretStore() *SecretStore { return &SecretStore{backend: nativeKeyring{}} }

func (store *SecretStore) Get(kind SecretKind) (string, error) {
	if kind != ChatSecret && kind != EmbeddingSecret {
		return "", errors.New("invalid provider secret kind")
	}
	value, err := store.backend.Get(keyringService, string(kind))
	if errors.Is(err, keyring.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", errors.New("OS credential storage is unavailable")
	}
	return value, nil
}

func (store *SecretStore) Set(kind SecretKind, value string) error {
	if kind != ChatSecret && kind != EmbeddingSecret {
		return errors.New("invalid provider secret kind")
	}
	secret := strings.TrimSpace(value)
	if secret == "" || len([]rune(secret)) > 4096 {
		return errors.New("API key must be 1-4096 printable characters")
	}
	for _, r := range secret {
		if unicode.IsControl(r) {
			return errors.New("API key must be 1-4096 printable characters")
		}
	}
	if err := store.backend.Set(keyringService, string(kind), secret); err != nil {
		return errors.New("OS credential storage is unavailable")
	}
	return nil
}

func (store *SecretStore) Delete(kind SecretKind) error {
	if kind != ChatSecret && kind != EmbeddingSecret {
		return errors.New("invalid provider secret kind")
	}
	if err := store.backend.Delete(keyringService, string(kind)); err != nil && !errors.Is(err, keyring.ErrNotFound) {
		return errors.New("OS credential storage is unavailable")
	}
	return nil
}
