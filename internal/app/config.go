package app

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/The-Strategy-Unit/synthesis/internal/provider"
)

const Version = "0.3.0"

type Config struct {
	VaultDir         string
	AppDataDir       string
	Host             string
	Port             int
	OpenBrowser      bool
	PublicOrigin     string
	TrustProxyAuth   bool
	AllowedEmails    []string
	IngesterEmails   []string
	ChatAPIBase      string
	ChatAPIKey       string
	ExtractModel     string
	ConsolidateModel string
	IntegrateModel   string
	RewriteModel     string
	EmbedAPIBase     string
	EmbedAPIKey      string
	EmbedModel       string
	EmbedDimensions  int
	YtDlpPath        string
	SubtitlesLang    string
}

func environmentPath(value string) string { return strings.TrimSpace(value) }

func platformHome(goos string, getEnv func(string) string) string {
	if goos != "windows" {
		if home := environmentPath(getEnv("HOME")); home != "" {
			return home
		}
		return "."
	}
	if profile := environmentPath(getEnv("USERPROFILE")); profile != "" {
		return profile
	}
	if drive, path := environmentPath(getEnv("HOMEDRIVE")), environmentPath(getEnv("HOMEPATH")); drive != "" && path != "" {
		return strings.TrimRight(drive, `\/`) + `\` + strings.TrimLeft(path, `\/`)
	}
	if home := environmentPath(getEnv("HOME")); len(home) >= 3 && home[1] == ':' || strings.HasPrefix(home, `\\`) {
		return home
	}
	return "."
}

func platformJoin(goos string, parts ...string) string {
	if goos != "windows" {
		return filepath.Join(parts...)
	}
	result := strings.TrimRight(parts[0], `\/`)
	for _, part := range parts[1:] {
		result += `\` + strings.Trim(part, `\/`)
	}
	return result
}

func DefaultVaultDir(goos string, getEnv func(string) string) string {
	return platformJoin(goos, platformHome(goos, getEnv), "Synthesis")
}

func DefaultAppDataDir(goos string, getEnv func(string) string) string {
	home := platformHome(goos, getEnv)
	if goos == "windows" {
		if appData := environmentPath(getEnv("APPDATA")); appData != "" {
			return platformJoin(goos, appData, "Synthesis")
		}
		return platformJoin(goos, home, "Synthesis")
	}
	if goos == "darwin" {
		return platformJoin(goos, home, "Library", "Application Support", "Synthesis")
	}
	configHome := environmentPath(getEnv("XDG_CONFIG_HOME"))
	if configHome == "" {
		configHome = platformJoin(goos, home, ".config")
	}
	return platformJoin(goos, configHome, "synthesis")
}

func envOr(getEnv func(string) string, key, fallback string) string {
	if value := getEnv(key); value != "" {
		return value
	}
	return fallback
}

func envBool(getEnv func(string) string, key string, fallback bool) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(getEnv(key))) {
	case "":
		return fallback, nil
	case "1", "true", "yes", "on":
		return true, nil
	case "0", "false", "no", "off":
		return false, nil
	default:
		return false, fmt.Errorf("%s must be a boolean", key)
	}
}

func envCSV(getEnv func(string) string, key string) []string {
	seen := map[string]bool{}
	values := []string{}
	for _, value := range strings.Split(getEnv(key), ",") {
		value = strings.ToLower(strings.TrimSpace(value))
		if value != "" && !seen[value] {
			values = append(values, value)
			seen[value] = true
		}
	}
	return values
}

func origin(value string) (string, error) {
	if value == "" {
		return "", nil
	}
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.User != nil || (parsed.Path != "" && parsed.Path != "/") || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", errors.New("SYNTHESIS_PUBLIC_ORIGIN must contain only an HTTP(S) scheme and host")
	}
	normalised := parsed.Scheme + "://" + parsed.Host
	if strings.TrimSuffix(strings.TrimSpace(value), "/") != normalised {
		return "", errors.New("SYNTHESIS_PUBLIC_ORIGIN must contain only an HTTP(S) scheme and host")
	}
	return normalised, nil
}

func DefaultYtDlp(goos, executable string, isFile func(string) bool) string {
	name := "yt-dlp"
	if goos == "windows" {
		name += ".exe"
	}
	adjacent := filepath.Join(filepath.Dir(executable), name)
	if isFile(adjacent) {
		return adjacent
	}
	return name
}

func LoadConfig(getEnv func(string) string) (Config, error) {
	goos := runtime.GOOS
	port := 8000
	if parsed, err := strconv.Atoi(getEnv("SYNTHESIS_PORT")); err == nil {
		port = parsed
	}
	if port < 1 {
		port = 1
	}
	if port > 65535 {
		port = 65535
	}
	openBrowser, err := envBool(getEnv, "SYNTHESIS_OPEN_BROWSER", true)
	if err != nil {
		return Config{}, err
	}
	trustProxy, err := envBool(getEnv, "SYNTHESIS_TRUST_PROXY_AUTH", false)
	if err != nil {
		return Config{}, err
	}
	publicOrigin, err := origin(getEnv("SYNTHESIS_PUBLIC_ORIGIN"))
	if err != nil {
		return Config{}, err
	}
	dimensions := 768
	if parsed, err := strconv.Atoi(getEnv("SYNTHESIS_EMBED_DIMENSIONS")); err == nil {
		dimensions = parsed
	}
	if dimensions < 64 {
		dimensions = 64
	}
	executable, _ := os.Executable()
	isFile := func(path string) bool {
		info, err := os.Stat(path)
		return err == nil && info.Mode().IsRegular()
	}
	chatBase := envOr(getEnv, "SYNTHESIS_API_BASE", "http://localhost:11434/v1")
	chatKey := envOr(getEnv, "SYNTHESIS_API_KEY", "ollama")
	config := Config{
		VaultDir:   envOr(getEnv, "SYNTHESIS_VAULT", DefaultVaultDir(goos, getEnv)),
		AppDataDir: envOr(getEnv, "SYNTHESIS_APP_DATA", DefaultAppDataDir(goos, getEnv)),
		Host:       envOr(getEnv, "SYNTHESIS_HOST", "127.0.0.1"), Port: port,
		OpenBrowser: openBrowser, PublicOrigin: publicOrigin, TrustProxyAuth: trustProxy,
		AllowedEmails:  envCSV(getEnv, "SYNTHESIS_ALLOWED_EMAILS"),
		IngesterEmails: envCSV(getEnv, "SYNTHESIS_INGESTER_EMAILS"),
		ChatAPIBase:    chatBase, ChatAPIKey: chatKey,
		ExtractModel:     envOr(getEnv, "SYNTHESIS_EXTRACT_MODEL", "qwen3.6:27b"),
		ConsolidateModel: envOr(getEnv, "SYNTHESIS_CONSOLIDATE_MODEL", "qwen3.6:27b"),
		IntegrateModel:   envOr(getEnv, "SYNTHESIS_INTEGRATE_MODEL", "qwen3.6:27b"),
		RewriteModel:     envOr(getEnv, "SYNTHESIS_REWRITE_MODEL", "qwen3.6:27b"),
		EmbedAPIBase:     envOr(getEnv, "SYNTHESIS_EMBED_API_BASE", chatBase),
		EmbedAPIKey:      envOr(getEnv, "SYNTHESIS_EMBED_API_KEY", chatKey),
		EmbedModel:       envOr(getEnv, "SYNTHESIS_EMBED_MODEL", "nomic-embed-text-v2-moe:latest"),
		EmbedDimensions:  dimensions,
		YtDlpPath:        envOr(getEnv, "SYNTHESIS_YT_DLP_PATH", DefaultYtDlp(goos, executable, isFile)),
		SubtitlesLang:    envOr(getEnv, "SYNTHESIS_SUBTITLES_LANG", "en"),
	}
	if err := ValidateRuntimeConfig(config); err != nil {
		return Config{}, err
	}
	return config, nil
}

func ValidateRuntimeConfig(value Config) error {
	if !loopback(value.Host) || value.TrustProxyAuth {
		allowed := map[string]bool{}
		for _, email := range value.AllowedEmails {
			allowed[email] = true
		}
		included := true
		for _, email := range value.IngesterEmails {
			included = included && allowed[email]
		}
		if !value.TrustProxyAuth || !strings.HasPrefix(value.PublicOrigin, "https://") || len(value.AllowedEmails) == 0 || len(value.IngesterEmails) == 0 || !included {
			return errors.New("trusted proxy mode and non-loopback listeners require an HTTPS public origin, trusted proxy authentication, and explicit viewer and ingester allowlists")
		}
	}
	if _, err := provider.ValidateAPIBase(value.ChatAPIBase, "SYNTHESIS_API_BASE"); err != nil {
		return err
	}
	if _, err := provider.ValidateAPIBase(value.EmbedAPIBase, "SYNTHESIS_EMBED_API_BASE"); err != nil {
		return err
	}
	return nil
}

func loopback(host string) bool {
	host = strings.ToLower(strings.Trim(host, "[]"))
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}
