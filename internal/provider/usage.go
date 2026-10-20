package provider

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"
)

const RemoteOutputTokenWarningThreshold = 1_000_000

type UsageSummary struct {
	Period           string `json:"period"`
	OutputTokens     int64  `json:"outputTokens"`
	WarningThreshold int64  `json:"warningThreshold"`
	HasWarning       bool   `json:"hasWarning"`
}

type usageLedger struct {
	Version      int    `json:"version"`
	Period       string `json:"period"`
	OutputTokens int64  `json:"outputTokens"`
}

type UsageStore struct {
	path   string
	mutex  sync.Mutex
	ledger *usageLedger
}

var usagePeriod = regexp.MustCompile(`^\d{4}-(?:0[1-9]|1[0-2])$`)

func NewUsageStore(path string) *UsageStore { return &UsageStore{path: path} }

func (store *UsageStore) current(now time.Time) (usageLedger, error) {
	period := now.UTC().Format("2006-01")
	if store.ledger == nil {
		info, err := os.Lstat(store.path)
		if errors.Is(err, os.ErrNotExist) {
			store.ledger = &usageLedger{Version: 1, Period: period}
		} else if err != nil {
			return usageLedger{}, err
		} else {
			if !info.Mode().IsRegular() || info.Size() > 65536 {
				return usageLedger{}, errors.New("Provider usage data is invalid")
			}
			content, err := os.ReadFile(store.path)
			if err != nil {
				return usageLedger{}, err
			}
			var loaded usageLedger
			if err := json.Unmarshal(content, &loaded); err != nil || loaded.Version != 1 || !usagePeriod.MatchString(loaded.Period) || loaded.OutputTokens < 0 || loaded.OutputTokens > 9_007_199_254_740_991 {
				return usageLedger{}, errors.New("Provider usage data is invalid")
			}
			store.ledger = &loaded
		}
	}
	if store.ledger.Period != period {
		store.ledger = &usageLedger{Version: 1, Period: period}
	}
	return *store.ledger, nil
}

func usageSummary(value usageLedger) UsageSummary {
	return UsageSummary{value.Period, value.OutputTokens, RemoteOutputTokenWarningThreshold, value.OutputTokens > RemoteOutputTokenWarningThreshold}
}

func (store *UsageStore) Summary(now time.Time) (UsageSummary, error) {
	store.mutex.Lock()
	defer store.mutex.Unlock()
	ledger, err := store.current(now)
	if err != nil {
		return UsageSummary{}, err
	}
	return usageSummary(ledger), nil
}

func (store *UsageStore) Record(tokens int64, now time.Time) (UsageSummary, error) {
	if tokens < 0 || tokens > 9_007_199_254_740_991 {
		return UsageSummary{}, errors.New("Output token usage is invalid")
	}
	store.mutex.Lock()
	defer store.mutex.Unlock()
	ledger, err := store.current(now)
	if err != nil {
		return UsageSummary{}, err
	}
	if tokens == 0 {
		return usageSummary(ledger), nil
	}
	if ledger.OutputTokens > 9_007_199_254_740_991-tokens {
		return UsageSummary{}, errors.New("Output token usage exceeds the supported range")
	}
	updated := usageLedger{Version: 1, Period: ledger.Period, OutputTokens: ledger.OutputTokens + tokens}
	content, err := json.MarshalIndent(updated, "", "  ")
	if err != nil {
		return UsageSummary{}, err
	}
	directory := filepath.Dir(store.path)
	if err := os.MkdirAll(directory, 0700); err != nil {
		return UsageSummary{}, err
	}
	temporary, err := os.CreateTemp(directory, ".synthesis-usage-*.tmp")
	if err != nil {
		return UsageSummary{}, err
	}
	defer os.Remove(temporary.Name())
	if err := temporary.Chmod(0600); err != nil {
		temporary.Close()
		return UsageSummary{}, err
	}
	if _, err := temporary.Write(append(content, '\n')); err != nil {
		temporary.Close()
		return UsageSummary{}, err
	}
	if err := temporary.Sync(); err != nil {
		temporary.Close()
		return UsageSummary{}, err
	}
	if err := temporary.Close(); err != nil {
		return UsageSummary{}, err
	}
	if err := os.Rename(temporary.Name(), store.path); err != nil {
		return UsageSummary{}, err
	}
	store.ledger = &updated
	return usageSummary(updated), nil
}
