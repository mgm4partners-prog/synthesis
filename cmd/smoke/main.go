package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func systemEnv() []string {
	keys := []string{"PATH", "SystemRoot", "WINDIR", "TEMP", "TMP", "TMPDIR", "HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "LANG", "LC_ALL"}
	result := []string{}
	for _, key := range keys {
		if value, ok := os.LookupEnv(key); ok {
			result = append(result, key+"="+value)
		}
	}
	return result
}

func reservePort() (int, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	port := listener.Addr().(*net.TCPAddr).Port
	return port, listener.Close()
}

func checkResponse(client *http.Client, url, contains string) error {
	response, err := client.Get(url)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return fmt.Errorf("%s returned HTTP %d", url, response.StatusCode)
	}
	content, err := io.ReadAll(io.LimitReader(response.Body, 2*1024*1024))
	if err != nil {
		return err
	}
	if !bytes.Contains(content, []byte(contains)) {
		return fmt.Errorf("%s did not contain %q", url, contains)
	}
	return nil
}

func smoke(executable string) error {
	absolute, err := filepath.Abs(executable)
	if err != nil {
		return err
	}
	info, err := os.Stat(absolute)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("compiled executable must be an ordinary file")
	}
	root, err := os.MkdirTemp("", "synthesis-compiled-smoke-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(root)
	port, err := reservePort()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, absolute, "--no-open")
	command.Env = append(systemEnv(), "SYNTHESIS_VAULT="+filepath.Join(root, "vault"), "SYNTHESIS_APP_DATA="+filepath.Join(root, "config"), "SYNTHESIS_HOST=127.0.0.1", "SYNTHESIS_PORT="+strconv.Itoa(port), "SYNTHESIS_OPEN_BROWSER=false")
	var logs bytes.Buffer
	command.Stdout = &logs
	command.Stderr = &logs
	if err := command.Start(); err != nil {
		return err
	}
	defer func() { _ = command.Process.Kill(); _ = command.Wait() }()
	base := "http://127.0.0.1:" + strconv.Itoa(port)
	client := &http.Client{Timeout: time.Second, Transport: &http.Transport{Proxy: nil}}
	ready := false
	for attempt := 0; attempt < 100; attempt++ {
		if checkResponse(client, base+"/api/status", `"status":"ok"`) == nil {
			ready = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !ready {
		return fmt.Errorf("compiled server did not become ready: %s", strings.TrimSpace(logs.String()))
	}
	for _, check := range []struct{ Path, Contains string }{
		{"/", "Synthesis"}, {"/app.bundle.js", "createGraphWorkspace"},
		{"/d3.v7.min.js", "d3"}, {"/graph_renderer.js", "globalThis.d3"},
		{"/graph_workspace.js", "createGraphWorkspace"},
		{"/api_client.js", "createApiClient"}, {"/proposal_review.js", "createProposalReview"},
		{"/discovery_review.js", "createDiscoveryReview"}, {"/ingest_controller.js", "createIngestController"},
		{"/provider_settings.js", "createProviderSettings"}, {"/source_browser.js", "createSourceBrowser"},
		{"/style.css", "body"}, {"/api/schema", "Synthesis wiki schema"},
		{"/api/verify", "verification"}, {"/api/semantic-index", "complete"},
	} {
		if err := checkResponse(client, base+check.Path, check.Contains); err != nil {
			return err
		}
	}
	if _, err := os.Stat(filepath.Join(root, "vault", "vault.json")); err != nil {
		return err
	}
	pdf, err := os.Open("docs/presentations/synthesis_overview.pdf")
	if err != nil {
		return err
	}
	defer pdf.Close()
	worker := exec.CommandContext(ctx, absolute, "--pdf-worker", "500", "500000")
	worker.Env = systemEnv()
	worker.Stdin = pdf
	output, err := worker.Output()
	if err != nil {
		return fmt.Errorf("compiled PDF worker: %w", err)
	}
	var extracted struct {
		Transcript string `json:"transcript"`
		PageCount  int    `json:"pageCount"`
		PageSpans  []struct {
			Start int `json:"start"`
			End   int `json:"end"`
		} `json:"pageSpans"`
		Code string `json:"code"`
	}
	if err := json.Unmarshal(output, &extracted); err != nil {
		return err
	}
	if extracted.Code != "" || extracted.PageCount < 1 || len(extracted.PageSpans) != extracted.PageCount || !strings.HasPrefix(extracted.Transcript, "## PDF page 1") {
		return fmt.Errorf("compiled PDF extraction failed: code=%s pages=%d", extracted.Code, extracted.PageCount)
	}
	for _, span := range extracted.PageSpans {
		if span.Start < 0 || span.End <= span.Start || span.End > len(extracted.Transcript) {
			return errors.New("compiled PDF extraction returned invalid page boundaries")
		}
	}
	return nil
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "Usage: go run ./cmd/smoke <compiled-executable>")
		os.Exit(2)
	}
	if err := smoke(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("Compiled Synthesis smoke passed")
}
