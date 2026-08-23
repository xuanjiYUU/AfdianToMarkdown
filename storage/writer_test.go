package storage

import (
	"AfdianToMarkdown/config"
	"os"
	"path/filepath"
	"testing"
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
