package ingest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	youtubeVideoID    = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)
	youtubePlaylistID = regexp.MustCompile(`^[A-Za-z0-9_-]{2,100}$`)
	vttTag            = regexp.MustCompile(`<[^>]+>`)
	vttTimestamp      = regexp.MustCompile(`^\d{2}:\d{2}`)
)

func validateYouTubeURL(value string) (*url.URL, error) {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Host == "" {
		return nil, errors.New("Invalid YouTube URL")
	}
	host := strings.ToLower(parsed.Hostname())
	if parsed.Scheme != "https" || parsed.User != nil || parsed.Port() != "" || (host != "youtube.com" && host != "www.youtube.com" && host != "m.youtube.com" && host != "music.youtube.com" && host != "youtu.be") {
		return nil, errors.New("Only HTTPS YouTube URLs are supported")
	}
	return parsed, nil
}

func NormaliseYouTubeVideoInput(value string) (string, error) {
	value = strings.TrimSpace(value)
	if youtubeVideoID.MatchString(value) {
		return "https://www.youtube.com/watch?v=" + value, nil
	}
	parsed, err := validateYouTubeURL(value)
	if err != nil {
		return "", err
	}
	parts := strings.FieldsFunc(parsed.Path, func(r rune) bool { return r == '/' })
	id := ""
	if strings.EqualFold(parsed.Hostname(), "youtu.be") {
		if len(parts) > 0 {
			id = parts[0]
		}
	} else {
		id = parsed.Query().Get("v")
		if id == "" && len(parts) > 1 && (parts[0] == "shorts" || parts[0] == "embed" || parts[0] == "live") {
			id = parts[1]
		}
	}
	if !youtubeVideoID.MatchString(id) {
		return "", errors.New("YouTube video URL must contain a valid video ID")
	}
	return "https://www.youtube.com/watch?v=" + id, nil
}

func NormaliseYouTubePlaylistInput(value string) (string, error) {
	value = strings.TrimSpace(value)
	id := value
	if !youtubePlaylistID.MatchString(id) {
		parsed, err := validateYouTubeURL(value)
		if err != nil {
			return "", err
		}
		id = strings.TrimSpace(parsed.Query().Get("list"))
	}
	if !youtubePlaylistID.MatchString(id) {
		return "", errors.New("YouTube playlist URL must contain a valid playlist ID")
	}
	return "https://www.youtube.com/playlist?list=" + id, nil
}

type boundedBuffer struct {
	bytes.Buffer
	limit int
}

func (buffer *boundedBuffer) Write(value []byte) (int, error) {
	if buffer.Len()+len(value) > buffer.limit {
		return 0, errors.New("yt-dlp output exceeded its size limit")
	}
	return buffer.Buffer.Write(value)
}

func runYtDlp(ctx context.Context, executable string, outputLimit int, args ...string) (string, error) {
	boundedCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	command := exec.CommandContext(boundedCtx, executable, append([]string{"--no-config"}, args...)...)
	command.WaitDelay = 5 * time.Second
	stdout := &boundedBuffer{limit: outputLimit}
	stderr := &boundedBuffer{limit: 64 * 1024}
	command.Stdout, command.Stderr = stdout, stderr
	if err := command.Run(); err != nil {
		if errors.Is(boundedCtx.Err(), context.DeadlineExceeded) {
			return "", errors.New("YouTube request timed out")
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", errors.New("yt-dlp request failed")
	}
	if !utf8.Valid(stdout.Bytes()) {
		return "", errors.New("yt-dlp output was not valid UTF-8")
	}
	return stdout.String(), nil
}

func ParseVTT(value string) string {
	lines := []string{}
	previous := ""
	for _, line := range strings.Split(value, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "WEBVTT") || strings.HasPrefix(trimmed, "Kind:") || strings.HasPrefix(trimmed, "Language:") || vttTimestamp.MatchString(trimmed) || strings.Contains(trimmed, "-->") || strings.HasPrefix(trimmed, "align:") || strings.HasPrefix(trimmed, "position:") {
			continue
		}
		clean := vttTag.ReplaceAllString(trimmed, "")
		if clean != "" && clean != previous {
			lines = append(lines, clean)
			previous = clean
		}
	}
	return strings.Join(lines, " ")
}

func IngestYouTube(ctx context.Context, executable, language, input string) (Source, error) {
	videoURL, err := NormaliseYouTubeVideoInput(input)
	if err != nil {
		return Source{}, err
	}
	temporary, err := os.MkdirTemp("", "synthesis-youtube-*")
	if err != nil {
		return Source{}, err
	}
	defer os.RemoveAll(temporary)
	title, err := runYtDlp(ctx, executable, 8*1024, "--get-title", videoURL)
	if err != nil {
		return Source{}, errors.New("Unable to fetch the YouTube video title")
	}
	title = strings.TrimSpace(title)
	if title == "" || utf16Length(title) > 500 {
		return Source{}, errors.New("YouTube video title is invalid")
	}
	_, err = runYtDlp(ctx, executable, 8*1024, "--write-auto-sub", "--write-sub", "--skip-download", "--sub-format", "vtt", "--sub-lang", language, "-o", filepath.Join(temporary, "%(id)s"), videoURL)
	if err != nil {
		return Source{}, errors.New("Unable to download YouTube subtitles")
	}
	entries, err := os.ReadDir(temporary)
	if err != nil {
		return Source{}, err
	}
	var subtitlePath string
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".vtt") && entry.Type().IsRegular() {
			subtitlePath = filepath.Join(temporary, entry.Name())
			break
		}
	}
	if subtitlePath == "" {
		return Source{}, errors.New("No subtitle file found. The video may not have English auto-captions.")
	}
	info, err := os.Lstat(subtitlePath)
	if err != nil {
		return Source{}, err
	}
	if !info.Mode().IsRegular() || info.Size() > 10*1024*1024 {
		return Source{}, errors.New("YouTube subtitle file exceeds the configured size limit")
	}
	content, err := os.ReadFile(subtitlePath)
	if err != nil || !utf8.Valid(content) {
		return Source{}, errors.New("YouTube subtitle file is invalid")
	}
	transcript := ParseVTT(string(content))
	if transcript == "" || utf16Length(transcript) > 500_000 {
		return Source{}, errors.New("YouTube transcript exceeds the configured size limit")
	}
	return Source{Title: title, Transcript: transcript, SourceType: "youtube", SourceURL: videoURL}, nil
}

func PlaylistVideos(ctx context.Context, executable, input string, maxItems int) ([]string, error) {
	playlistURL, err := NormaliseYouTubePlaylistInput(input)
	if err != nil {
		return nil, err
	}
	if maxItems < 1 || maxItems > 100 {
		return nil, fmt.Errorf("invalid playlist item limit")
	}
	output, err := runYtDlp(ctx, executable, 64*1024, "--flat-playlist", "--playlist-end", fmt.Sprint(maxItems+1), "--print", "webpage_url", playlistURL)
	if err != nil {
		return nil, errors.New("Unable to fetch the YouTube playlist")
	}
	seen := map[string]bool{}
	urls := []string{}
	for _, line := range strings.Split(strings.TrimSpace(output), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		videoURL, err := NormaliseYouTubeVideoInput(line)
		if err != nil {
			return nil, err
		}
		if !seen[videoURL] {
			seen[videoURL] = true
			urls = append(urls, videoURL)
		}
	}
	if len(urls) == 0 {
		return nil, errors.New("The YouTube playlist contains no accessible videos")
	}
	if len(urls) > maxItems {
		return nil, errors.New("YouTube playlist exceeds the configured item limit")
	}
	return urls, nil
}
