package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

func releaseAsset(goos, goarch string) (string, string, error) {
	switch goos {
	case "linux":
		if goarch == "amd64" {
			return "yt-dlp_linux", "yt-dlp", nil
		}
		if goarch == "arm64" {
			return "yt-dlp_linux_aarch64", "yt-dlp", nil
		}
	case "darwin":
		return "yt-dlp_macos", "yt-dlp", nil
	case "windows":
		return "yt-dlp.exe", "yt-dlp.exe", nil
	}
	return "", "", fmt.Errorf("unsupported yt-dlp platform %s/%s", goos, goarch)
}

func run() error {
	asset, name, err := releaseAsset(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return err
	}
	url := "https://github.com/yt-dlp/yt-dlp/releases/latest/download/" + asset
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	response, err := (&http.Client{Timeout: 5 * time.Minute}).Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("download failed: HTTP %d", response.StatusCode)
	}
	if response.ContentLength > 150*1024*1024 {
		return errors.New("yt-dlp download exceeds 150 MiB")
	}
	if err := os.MkdirAll("bundle", 0700); err != nil {
		return err
	}
	target := filepath.Join("bundle", name)
	temp, err := os.CreateTemp("bundle", ".yt-dlp-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	if _, err := io.Copy(temp, io.LimitReader(response.Body, 150*1024*1024+1)); err != nil {
		temp.Close()
		return err
	}
	if stat, err := temp.Stat(); err != nil || stat.Size() > 150*1024*1024 {
		temp.Close()
		return errors.New("yt-dlp download exceeds 150 MiB")
	}
	if err := temp.Chmod(0755); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := os.Rename(temp.Name(), target); err != nil {
		return err
	}
	fmt.Printf("Saved %s\n", target)
	return nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
