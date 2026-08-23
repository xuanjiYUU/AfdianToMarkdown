package storage

import (
	"AfdianToMarkdown/config"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestScanExistingVideos(t *testing.T) {
	root := t.TempDir()
	nested := filepath.Join(root, "nested")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	existing := filepath.Join(nested, "A_Title.2_video.MP4")
	if err := os.WriteFile(existing, []byte("video"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "A_Title_video.txt"), []byte("not video"), 0o644); err != nil {
		t.Fatal(err)
	}

	index, err := ScanExistingVideos(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(index) != 1 {
		t.Fatalf("expected one indexed video, got %d", len(index))
	}

	cfg := &config.Config{ExistingVideos: index}
	got, ok := findExistingVideo(cfg, "A:Title.2")
	if !ok {
		t.Fatal("expected sanitized, case-insensitive title to match existing video")
	}
	if got != existing {
		t.Fatalf("expected %q, got %q", existing, got)
	}
}

func TestDownloadVideoWithProgressUsesAtomicPartFile(t *testing.T) {
	payload := strings.Repeat("video-data-", 32*1024)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "360448")
		_, _ = w.Write([]byte(payload))
	}))
	defer server.Close()

	videoDir := t.TempDir()
	cfg := &config.Config{VideoDir: videoDir, ExistingVideos: map[string]string{}}
	var updates []MediaProgress
	local, skipped, err := DownloadVideoIfMissingWithProgress(context.Background(), cfg,
		filepath.Join(t.TempDir(), "post.md"), "progress test", server.URL+"/video.mp4",
		func(progress MediaProgress) { updates = append(updates, progress) })
	if err != nil {
		t.Fatal(err)
	}
	if skipped || len(updates) < 2 {
		t.Fatalf("expected progress updates for a new download: skipped=%v updates=%d", skipped, len(updates))
	}
	contents, err := os.ReadFile(local)
	if err != nil {
		t.Fatal(err)
	}
	if string(contents) != payload {
		t.Fatalf("downloaded payload mismatch: got=%d want=%d", len(contents), len(payload))
	}
	if _, err := os.Stat(local + ".part"); !os.IsNotExist(err) {
		t.Fatalf("part file should not remain after success: %v", err)
	}
	last := updates[len(updates)-1]
	if last.DownloadedBytes != int64(len(payload)) || last.TotalBytes != int64(len(payload)) || last.BytesPerSecond <= 0 {
		t.Fatalf("unexpected final progress: %#v", last)
	}
}

func TestDownloadVideoCancellationRemovesPartFile(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1048576")
		flusher, _ := w.(http.Flusher)
		for i := 0; i < 1024; i++ {
			if _, err := w.Write(make([]byte, 1024)); err != nil {
				return
			}
			flusher.Flush()
			select {
			case <-r.Context().Done():
				return
			case <-time.After(time.Millisecond):
			}
		}
	}))
	defer server.Close()

	videoDir := t.TempDir()
	cfg := &config.Config{VideoDir: videoDir, ExistingVideos: map[string]string{}}
	ctx, cancel := context.WithCancel(context.Background())
	_, _, err := DownloadVideoIfMissingWithProgress(ctx, cfg, filepath.Join(t.TempDir(), "post.md"),
		"cancel test", server.URL+"/video.mp4", func(progress MediaProgress) {
			if progress.DownloadedBytes > 0 {
				cancel()
			}
		})
	if err == nil {
		t.Fatal("expected cancellation error")
	}
	finalPath := filepath.Join(videoDir, "cancel test_video.mp4")
	if _, statErr := os.Stat(finalPath); !os.IsNotExist(statErr) {
		t.Fatalf("final file should not exist after cancellation: %v", statErr)
	}
	if _, statErr := os.Stat(finalPath + ".part"); !os.IsNotExist(statErr) {
		t.Fatalf("part file should be removed after cancellation: %v", statErr)
	}
}

func TestScanExistingVideosCreatesDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "new", "videos")
	index, err := ScanExistingVideos(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(index) != 0 {
		t.Fatalf("expected empty index, got %d", len(index))
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		t.Fatalf("expected video directory to be created: %v", err)
	}
}

func TestEnsureVideoDirectoryWritableCreatesAndCleansProbe(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "new", "videos")
	if err := EnsureVideoDirectoryWritable(dir); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("write probe should be removed, found %d entries", len(entries))
	}
}

func TestEnsureVideoDirectoryWritableRejectsFilePath(t *testing.T) {
	filePath := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(filePath, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := EnsureVideoDirectoryWritable(filePath); err == nil {
		t.Fatal("expected a file path to fail the directory write preflight")
	}
}
