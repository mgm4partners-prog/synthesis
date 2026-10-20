package main

import "testing"

func TestReleaseAsset(t *testing.T) {
	for _, item := range []struct{ os, arch, asset, name string }{
		{"linux", "amd64", "yt-dlp_linux", "yt-dlp"},
		{"linux", "arm64", "yt-dlp_linux_aarch64", "yt-dlp"},
		{"darwin", "arm64", "yt-dlp_macos", "yt-dlp"},
		{"windows", "amd64", "yt-dlp.exe", "yt-dlp.exe"},
	} {
		asset, name, err := releaseAsset(item.os, item.arch)
		if err != nil || asset != item.asset || name != item.name {
			t.Fatalf("%+v: %s, %s, %v", item, asset, name, err)
		}
	}
	if _, _, err := releaseAsset("linux", "386"); err == nil {
		t.Fatal("unsupported architecture accepted")
	}
}
