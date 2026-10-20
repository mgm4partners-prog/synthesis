package provider

import (
	"strings"
	"testing"

	keyring "github.com/zalando/go-keyring"
)

type testKeyring struct {
	values map[string]string
}

func (backend *testKeyring) Get(service, account string) (string, error) {
	value, found := backend.values[service+"/"+account]
	if !found {
		return "", keyring.ErrNotFound
	}
	return value, nil
}
func (backend *testKeyring) Set(service, account, value string) error {
	backend.values[service+"/"+account] = value
	return nil
}
func (backend *testKeyring) Delete(service, account string) error {
	delete(backend.values, service+"/"+account)
	return nil
}

func TestSecretStoreUsesExistingServiceAndAccounts(t *testing.T) {
	backend := &testKeyring{values: map[string]string{}}
	store := &SecretStore{backend: backend}
	for _, kind := range []SecretKind{ChatSecret, EmbeddingSecret} {
		if err := store.Set(kind, " key-value "); err != nil {
			t.Fatal(err)
		}
		if got := backend.values[keyringService+"/"+string(kind)]; got != "key-value" {
			t.Fatalf("wrong keyring namespace for %s", kind)
		}
		value, err := store.Get(kind)
		if err != nil || value != "key-value" {
			t.Fatalf("read %s: %q, %v", kind, value, err)
		}
		if err := store.Delete(kind); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Set(ChatSecret, strings.Repeat("x", 4097)); err == nil {
		t.Fatal("accepted oversized secret")
	}
	if err := store.Set(ChatSecret, "bad\nkey"); err == nil {
		t.Fatal("accepted control character")
	}
	if _, err := store.Get("other"); err == nil {
		t.Fatal("accepted invalid secret kind")
	}
}
