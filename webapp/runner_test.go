package webapp

import (
	"AfdianToMarkdown/storage"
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
