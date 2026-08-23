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

func TestParseCreatorURLAndValidatePlanTask(t *testing.T) {
	canonical, slug, err := ParseCreatorURL(" https://ifdian.net/a/520Labula_/?tab=post ")
	if err != nil {
		t.Fatal(err)
	}
	if canonical != "https://ifdian.net/a/520Labula_" || slug != "520Labula_" {
		t.Fatalf("unexpected creator URL: canonical=%q slug=%q", canonical, slug)
	}
	input := TaskInput{
		SourceType: SourceCreatorPlan, SourceURL: canonical,
		CreatorID: "ff8b0492c95811ecb44252540025c377", PlanID: "7100f8187c7c11f1a2bb52540025c377",
		PlanName: "辣堡王会员", VideoDir: "/videos/creator", IntervalMinutes: 60,
	}
	if err := ValidateTaskInput(&input); err != nil {
		t.Fatal(err)
	}
	if input.CreatorSlug != "520Labula_" || input.AlbumURL != canonical+"?plan_id="+input.PlanID {
		t.Fatalf("unexpected normalized plan input: %#v", input)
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
