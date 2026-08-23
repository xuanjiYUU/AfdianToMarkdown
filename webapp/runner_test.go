package webapp

import (
	"AfdianToMarkdown/config"
	"AfdianToMarkdown/storage"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRunnerStatusReportsDownloadProgress(t *testing.T) {
	runner := &Runner{runningID: 7, queued: map[int64]struct{}{7: {}}}
	runner.updateDownload("当前视频", storage.MediaProgress{
		FilePath: "/videos/current.mp4", DownloadedBytes: 25, TotalBytes: 100,
		Elapsed: 5 * time.Second, BytesPerSecond: 5,
	})
	status := runner.Status()
	if status.RunningTaskID != 7 || status.Phase != "downloading" || status.CurrentPost != "当前视频" {
		t.Fatalf("unexpected runner status: %#v", status)
	}
	if status.Download == nil || status.Download.Percent != 25 || status.Download.ETASeconds != 15 || status.Download.FileName != "current.mp4" {
		t.Fatalf("unexpected download progress: %#v", status.Download)
	}
}

func TestCreatorPlanInitialScanPaginatesToEnd(t *testing.T) {
	firstID := "11111111111111111111111111111111"
	secondID := "22222222222222222222222222222222"
	thirdID := "33333333333333333333333333333333"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("publish_sn") == "" {
			_, _ = w.Write([]byte(`{"data":{"has_more":1,"$in_post_ids":["` + firstID + `","` + secondID + `","` + thirdID + `"],"list":[` +
				`{"post_id":"` + firstID + `","title":"one","publish_time":3,"publish_sn":"30"},` +
				`{"post_id":"` + secondID + `","title":"two","publish_time":2,"publish_sn":"20"}]}}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":{"has_more":0,"$in_post_ids":["` + firstID + `","` + secondID + `","` + thirdID + `"],"list":[` +
			`{"post_id":"` + thirdID + `","title":"three","publish_time":1,"publish_sn":"10"}]}}`))
	}))
	defer server.Close()

	store := testStore(t)
	task, err := store.CreateTask(TaskInput{
		SourceType: SourceCreatorPlan, SourceURL: "https://ifdian.net/a/test_creator",
		CreatorID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", PlanID: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		PlanName: "test plan", VideoDir: t.TempDir(), IntervalMinutes: 60, Enabled: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{firstID, secondID, thirdID} {
		if err := store.UpsertSeenPost(SeenPost{TaskID: task.ID, PostID: id, Title: id, PostURL: server.URL + "/post/" + id, Status: "no_video"}); err != nil {
			t.Fatal(err)
		}
	}
	cfg := config.NewConfig("ifdian.net", t.TempDir(), "/cookies.txt")
	cfg.Host = server.Listener.Addr().String()
	cfg.HostUrl = server.URL
	runner := NewRunner(store, cfg, "cookie=value", "auth_token=value")
	stats := RunStats{}
	fullScanDone := false
	if err := runner.executeTask(context.Background(), task, 0, &stats, &fullScanDone); err != nil {
		t.Fatal(err)
	}
	if !fullScanDone || stats.CheckedPosts != 3 || stats.Skipped != 3 {
		t.Fatalf("unexpected plan scan: full=%v stats=%#v", fullScanDone, stats)
	}
}
