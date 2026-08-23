package webapp

import "testing"

func TestValidateTaskInput(t *testing.T) {
	input := TaskInput{
		AlbumURL:        " https://ifdian.net/album/7BF96D02BC7A11ECBC7452540025C377?ignored=yes ",
		VideoDir:        "/data/videos/album-a/../album-b",
		IntervalMinutes: 30,
	}
	if err := ValidateTaskInput(&input); err != nil {
		t.Fatal(err)
	}
	if input.AlbumURL != "https://ifdian.net/album/7bf96d02bc7a11ecbc7452540025c377" {
		t.Fatalf("unexpected canonical URL: %s", input.AlbumURL)
	}
	if input.VideoDir != "/data/videos/album-b" {
		t.Fatalf("unexpected clean video dir: %s", input.VideoDir)
	}
	if input.DownloadDelaySeconds == nil || *input.DownloadDelaySeconds != 5 {
		t.Fatalf("expected default download delay 5, got %#v", input.DownloadDelaySeconds)
	}
}

func TestValidateTaskInputAllowsZeroDownloadDelay(t *testing.T) {
	delay := 0
	input := TaskInput{AlbumURL: "https://ifdian.net/album/11111111111111111111111111111111",
		VideoDir: "/videos", IntervalMinutes: 60, DownloadDelaySeconds: &delay}
	if err := ValidateTaskInput(&input); err != nil {
		t.Fatal(err)
	}
}

func TestValidateTaskInputRejectsUnsafeVideoDir(t *testing.T) {
	for _, videoDir := range []string{"", "relative/videos", "/"} {
		input := TaskInput{
			AlbumURL:        "https://ifdian.net/album/7bf96d02bc7a11ecbc7452540025c377",
			VideoDir:        videoDir,
			IntervalMinutes: 60,
		}
		if err := ValidateTaskInput(&input); err == nil {
			t.Fatalf("expected %q to be rejected", videoDir)
		}
	}
}
