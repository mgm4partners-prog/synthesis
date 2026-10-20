package startup

import (
	"bytes"
	"context"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf16"

	"github.com/The-Strategy-Unit/synthesis/internal/vault"
)

//go:embed chooser.html
var chooserAssets embed.FS

var chooserTemplate = template.Must(template.ParseFS(chooserAssets, "chooser.html"))

func IsLoopbackHost(host string) bool {
	host = strings.Trim(strings.ToLower(strings.TrimSpace(host)), "[]")
	if host == "localhost" || host == "::1" {
		return true
	}
	parsed := net.ParseIP(host)
	return parsed != nil && parsed.IsLoopback()
}

func ValidateExistingVaultDirectory(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" || len(utf16.Encode([]rune(value))) > 4096 {
		return "", errors.New("Choose a valid vault folder")
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return "", errors.New("Choose a valid vault folder")
		}
	}
	root, err := filepath.Abs(value)
	if err != nil {
		return "", errors.New("Choose a valid vault folder")
	}
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return "", errors.New("The selected vault folder does not exist")
	}
	manifest := filepath.Join(root, "vault.json")
	info, err = os.Stat(manifest)
	if err != nil || !info.Mode().IsRegular() {
		return "", errors.New("The selected folder does not contain vault.json")
	}
	if info.Size() > 16384 {
		return "", errors.New("The selected folder contains an invalid vault.json")
	}
	if _, err := vault.LoadManifest(root); err != nil {
		return "", errors.New("The selected folder contains an invalid vault.json")
	}
	return root, nil
}

type pickerCommand struct {
	Command string
	Args    []string
}

func pickerCommands(goos string) []pickerCommand {
	switch goos {
	case "windows":
		return []pickerCommand{{"powershell.exe", []string{"-NoProfile", "-STA", "-Command", `Add-Type -AssemblyName System.Windows.Forms; $dialog = New-Object System.Windows.Forms.FolderBrowserDialog; $dialog.Description = 'Open a Synthesis vault'; $dialog.ShowNewFolderButton = $false; if ($dialog.ShowDialog() -eq [System.Windows.Forms.DialogResult]::OK) { [Console]::OutputEncoding = [System.Text.Encoding]::UTF8; Write-Output $dialog.SelectedPath }`}}}
	case "darwin":
		return []pickerCommand{{"osascript", []string{"-e", `POSIX path of (choose folder with prompt "Open a Synthesis vault")`}}}
	default:
		return []pickerCommand{{"zenity", []string{"--file-selection", "--directory", "--title=Open a Synthesis vault"}}, {"kdialog", []string{"--getexistingdirectory", ".", "--title", "Open a Synthesis vault"}}}
	}
}

func PickDirectory(ctx context.Context) (string, error) {
	for _, picker := range pickerCommands(runtime.GOOS) {
		timed, cancel := context.WithTimeout(ctx, 5*time.Minute)
		command := exec.CommandContext(timed, picker.Command, picker.Args...)
		command.Stdin = nil
		command.Stderr = io.Discard
		output, err := command.Output()
		cancel()
		if errors.Is(err, exec.ErrNotFound) {
			continue
		}
		if err != nil {
			var exit *exec.ExitError
			if errors.As(err, &exit) {
				return "", nil
			}
			return "", err
		}
		if len(output) > 8192 {
			return "", errors.New("The selected vault path is too long")
		}
		return strings.TrimSpace(string(output)), nil
	}
	return "", nil
}

type chooserData struct{ Nonce, DefaultDirectory, DefaultAction, Message string }
type chooserHandler struct {
	Origin, DefaultDirectory, DefaultAction, Message string
	Selected                                         chan string
	Browse                                           func(context.Context) (string, error)
	mu                                               sync.Mutex
	selected                                         bool
}

func newChooserHandler(origin, defaultDirectory, defaultAction, message string) *chooserHandler {
	return &chooserHandler{Origin: origin, DefaultDirectory: defaultDirectory, DefaultAction: defaultAction, Message: message, Selected: make(chan string, 1), Browse: PickDirectory}
}

func chooserHeaders(w http.ResponseWriter, nonce string) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
	h.Set("Content-Security-Policy", "default-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	if nonce != "" {
		h.Set("Content-Security-Policy", fmt.Sprintf("default-src 'none'; script-src 'nonce-%s'; style-src 'nonce-%s'; connect-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'", nonce, nonce))
	}
}

func chooserJSON(w http.ResponseWriter, status int, value any) {
	chooserHeaders(w, "")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
func chooserError(w http.ResponseWriter, status int, code, message string) {
	chooserJSON(w, status, map[string]any{"error": message, "code": code})
}

func (h *chooserHandler) commit(w http.ResponseWriter, path string) {
	h.mu.Lock()
	if h.selected {
		h.mu.Unlock()
		chooserError(w, 409, "VAULT_OPENING", "A vault is already opening")
		return
	}
	h.selected = true
	h.mu.Unlock()
	chooserJSON(w, 200, map[string]any{"vaultDirectory": path})
	time.AfterFunc(100*time.Millisecond, func() { h.Selected <- path })
}

func readChooserObject(r *http.Request) (map[string]json.RawMessage, error) {
	if strings.ToLower(strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0])) != "application/json" {
		return nil, errors.New("Expected an application/json request")
	}
	if r.ContentLength > 8192 {
		return nil, errors.New("Request is too large")
	}
	content, err := io.ReadAll(io.LimitReader(r.Body, 8193))
	if err != nil {
		return nil, errors.New("Request must contain valid JSON")
	}
	if len(content) > 8192 {
		return nil, errors.New("Request is too large")
	}
	var body map[string]json.RawMessage
	if json.Unmarshal(content, &body) != nil {
		return nil, errors.New("Request must contain valid JSON")
	}
	if body == nil {
		return nil, errors.New("Request must be a JSON object")
	}
	return body, nil
}

func (h *chooserHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if "http://"+r.Host != h.Origin {
		chooserError(w, 404, "NOT_FOUND", "Not found")
		return
	}
	if r.Method == http.MethodGet && r.URL.Path == "/" {
		var random [16]byte
		if _, err := rand.Read(random[:]); err != nil {
			chooserError(w, 500, "INTERNAL_ERROR", "Unable to open vault chooser")
			return
		}
		nonce := hex.EncodeToString(random[:])
		var content bytes.Buffer
		if err := chooserTemplate.Execute(&content, chooserData{nonce, h.DefaultDirectory, h.DefaultAction, h.Message}); err != nil {
			chooserError(w, 500, "INTERNAL_ERROR", "Unable to open vault chooser")
			return
		}
		chooserHeaders(w, nonce)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(content.Bytes())
		return
	}
	if r.Method == http.MethodGet && r.URL.Path == "/api/status" {
		chooserJSON(w, 200, map[string]any{"status": "choosing-vault"})
		return
	}
	if r.Method != http.MethodPost || !strings.HasPrefix(r.URL.Path, "/api/vault/") {
		chooserError(w, 404, "NOT_FOUND", "Not found")
		return
	}
	if r.Header.Get("Origin") != h.Origin {
		chooserError(w, 403, "ORIGIN_NOT_ALLOWED", "Origin not allowed")
		return
	}
	body, err := readChooserObject(r)
	if err != nil {
		chooserError(w, 400, "INVALID_REQUEST", err.Error())
		return
	}
	switch r.URL.Path {
	case "/api/vault/default":
		if len(body) != 0 {
			chooserError(w, 422, "INVALID_VAULT", "Default vault request must be empty")
			return
		}
		h.commit(w, h.DefaultDirectory)
	case "/api/vault/open":
		if len(body) != 1 || body["path"] == nil {
			chooserError(w, 422, "INVALID_VAULT", "Vault request must contain only a path")
			return
		}
		var path string
		if json.Unmarshal(body["path"], &path) != nil {
			chooserError(w, 422, "INVALID_VAULT", "Choose a valid vault folder")
			return
		}
		selected, err := ValidateExistingVaultDirectory(path)
		if err != nil {
			chooserError(w, 422, "INVALID_VAULT", err.Error())
			return
		}
		h.commit(w, selected)
	case "/api/vault/browse":
		if len(body) != 0 {
			chooserError(w, 422, "INVALID_VAULT", "Vault browse request must be empty")
			return
		}
		selected, err := h.Browse(r.Context())
		if err != nil {
			chooserError(w, 422, "INVALID_VAULT", err.Error())
			return
		}
		if selected == "" {
			chooserJSON(w, 200, map[string]any{"cancelled": true})
			return
		}
		selected, err = ValidateExistingVaultDirectory(selected)
		if err != nil {
			chooserError(w, 422, "INVALID_VAULT", err.Error())
			return
		}
		h.commit(w, selected)
	default:
		chooserError(w, 404, "NOT_FOUND", "Not found")
	}
}

func ChooseVault(ctx context.Context, host string, port int, defaultDirectory, defaultAction, message string, openBrowser bool) (string, error) {
	if !IsLoopbackHost(host) {
		return "", errors.New("The vault chooser is available only on a loopback host")
	}
	listener, err := net.Listen("tcp", net.JoinHostPort(host, fmt.Sprint(port)))
	if err != nil {
		return "", err
	}
	defer listener.Close()
	origin := "http://" + net.JoinHostPort(host, fmt.Sprint(port))
	handler := newChooserHandler(origin, defaultDirectory, defaultAction, message)
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 60 * time.Second}
	finished := make(chan error, 1)
	go func() {
		err := server.Serve(listener)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		finished <- err
	}()
	if openBrowser {
		go func() { _ = OpenBrowser(origin) }()
	}
	fmt.Printf("Open browser to: %s\n", origin)
	select {
	case path := <-handler.Selected:
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdown)
		return path, nil
	case err := <-finished:
		return "", err
	case <-ctx.Done():
		_ = server.Close()
		return "", ctx.Err()
	}
}
