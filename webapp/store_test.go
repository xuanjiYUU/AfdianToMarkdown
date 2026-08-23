package webapp

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestListFailedPostsReturnsEntireRetrySnapshot(t *testing.T) {
	store := testStore(t)
	task, err := store.CreateTask(TaskInput{
		AlbumURL: "https://ifdian.net/album/abababababababababababababababab",
		VideoDir: t.TempDir(), IntervalMinutes: 60, Enabled: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	for index := 0; index < 125; index++ {
		id := fmt.Sprintf("post-%03d", index)
		if err := store.UpsertSeenPost(SeenPost{TaskID: task.ID, PostID: id, Title: id, Status: "failed", LastError: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.UpsertSeenPost(SeenPost{TaskID: task.ID, PostID: "done", Title: "done", Status: "downloaded"}); err != nil {
		t.Fatal(err)
	}
	failed, err := store.ListFailedPosts(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(failed) != 125 {
		t.Fatalf("expected all 125 failed posts, got %d", len(failed))
	}
}

func TestStoreMigratesDownloadDelayForExistingDatabase(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "legacy.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE tasks (
		id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL DEFAULT '', album_url TEXT NOT NULL UNIQUE,
		album_id TEXT NOT NULL UNIQUE, video_dir TEXT NOT NULL, interval_minutes INTEGER NOT NULL,
		enabled INTEGER NOT NULL DEFAULT 1, full_scan_done INTEGER NOT NULL DEFAULT 0, created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL, last_run_at TEXT NOT NULL DEFAULT '', next_run_at TEXT NOT NULL DEFAULT '',
		last_status TEXT NOT NULL DEFAULT 'never', last_message TEXT NOT NULL DEFAULT '')`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO tasks(name, album_url, album_id, video_dir, interval_minutes, created_at, updated_at)
		VALUES('legacy', 'https://ifdian.net/album/eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee',
		'eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee', '/videos/legacy', 60, 'now', 'now')`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	store, err := OpenStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	task, err := store.GetTask(1)
	if err != nil {
		t.Fatal(err)
	}
	if task.DownloadDelaySeconds != 5 || task.SourceType != SourceAlbum || task.SourceURL != task.AlbumURL {
		t.Fatalf("unexpected migrated task: %#v", task)
	}
}

func testStore(t *testing.T) *Store {
	t.Helper()
	store, err := OpenStore(t.TempDir() + "/cache/afdian.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func TestStoreSupportsPerAlbumDirectoriesInOneDatabase(t *testing.T) {
	store := testStore(t)
	first, err := store.CreateTask(TaskInput{
		Name: "first", AlbumURL: "https://ifdian.net/album/7bf96d02bc7a11ecbc7452540025c377",
		VideoDir: "/videos/first", IntervalMinutes: 10, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.CreateTask(TaskInput{
		Name: "second", AlbumURL: "https://ifdian.net/album/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		VideoDir: "/videos/second", IntervalMinutes: 20, Enabled: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	if first.VideoDir == second.VideoDir || first.VideoDir != "/videos/first" || second.VideoDir != "/videos/second" {
		t.Fatalf("task directories were not preserved: %#v %#v", first, second)
	}

	if err := store.UpsertSeenPost(SeenPost{TaskID: first.ID, PostID: "p1", Title: "one", PostURL: "https://ifdian.net/p/p1", Status: "downloaded", VideoPath: "/videos/first/one.mp4"}); err != nil {
		t.Fatal(err)
	}
	got, exists, err := store.GetSeenPost(first.ID, "p1")
	if err != nil || !exists || got.VideoPath != "/videos/first/one.mp4" {
		t.Fatalf("unexpected cached post: %#v exists=%v err=%v", got, exists, err)
	}
	tasks, err := store.ListTasks()
	if err != nil || len(tasks) != 2 || tasks[1].Downloaded != 1 {
		t.Fatalf("unexpected task list: %#v err=%v", tasks, err)
	}
	updated, err := store.UpdateTask(first.ID, TaskInput{
		Name: first.Name, AlbumURL: first.AlbumURL, VideoDir: "/videos/moved", IntervalMinutes: 10, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.FullScanDone || updated.SeenPosts != 0 || updated.VideoDir != "/videos/moved" {
		t.Fatalf("directory change did not reset cache: %#v", updated)
	}
}

func TestStoreSupportsCreatorPlanTask(t *testing.T) {
	store := testStore(t)
	task, err := store.CreateTask(TaskInput{
		Name: "creator plan", SourceType: SourceCreatorPlan, SourceURL: "https://ifdian.net/a/520Labula_",
		CreatorID: "ff8b0492c95811ecb44252540025c377", PlanID: "7100f8187c7c11f1a2bb52540025c377",
		PlanName: "辣堡王会员", VideoDir: "/videos/labula", IntervalMinutes: 60, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if task.SourceType != SourceCreatorPlan || task.SourceURL != "https://ifdian.net/a/520Labula_" ||
		task.PlanName != "辣堡王会员" || task.AlbumID != task.PlanID {
		t.Fatalf("unexpected creator plan task: %#v", task)
	}
}

func TestFinishRunRespectsTaskPausedDuringRun(t *testing.T) {
	store := testStore(t)
	task, err := store.CreateTask(TaskInput{
		AlbumURL: "https://ifdian.net/album/bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		VideoDir: "/videos/paused", IntervalMinutes: 10, Enabled: true, RunNow: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	runID, err := store.StartRun(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.UpdateTask(task.ID, TaskInput{
		AlbumURL: task.AlbumURL, VideoDir: task.VideoDir, IntervalMinutes: 10, Enabled: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.FinishRun(task, runID, "success", "done", RunStats{}, true); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetTask(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Enabled || got.NextRunAt != "" || !got.FullScanDone {
		t.Fatalf("pause was overwritten at run finish: %#v", got)
	}
	if _, err := time.Parse(time.RFC3339Nano, got.UpdatedAt); err != nil {
		t.Fatalf("bad updated timestamp: %v", err)
	}
}

func TestRecoverInterruptedRuns(t *testing.T) {
	store := testStore(t)
	task, err := store.CreateTask(TaskInput{
		AlbumURL: "https://ifdian.net/album/cccccccccccccccccccccccccccccccc",
		VideoDir: "/videos/recover", IntervalMinutes: 10, Enabled: true, RunNow: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	runID, err := store.StartRun(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.RecoverInterruptedRuns(); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetTask(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.LastStatus != "paused" || got.NextRunAt == "" {
		t.Fatalf("unexpected recovered task: %#v", got)
	}
	runs, err := store.ListRuns(task.ID, 1)
	if err != nil || len(runs) != 1 || runs[0].ID != runID || runs[0].Status != "paused" || runs[0].FinishedAt == "" {
		t.Fatalf("unexpected recovered run: %#v err=%v", runs, err)
	}
}

func TestLogPaginationFilteringAndDelete(t *testing.T) {
	store := testStore(t)
	task, err := store.CreateTask(TaskInput{
		AlbumURL: "https://ifdian.net/album/dddddddddddddddddddddddddddddddd",
		VideoDir: "/videos/logs", IntervalMinutes: 60, Enabled: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	levels := []string{"info", "error", "info", "debug", "info"}
	for index, level := range levels {
		if err := store.AddLog(LogEntry{TaskID: task.ID, Level: level, Event: "test", Message: "message", PostTitle: string(rune('a' + index))}); err != nil {
			t.Fatal(err)
		}
	}
	page, err := store.ListLogs(task.ID, "info", 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 3 || page.TotalPages != 2 || page.Page != 2 || len(page.Items) != 1 || page.Items[0].Level != "info" {
		t.Fatalf("unexpected log page: %#v", page)
	}
	deleted, err := store.DeleteLogs(task.ID, "error")
	if err != nil || deleted != 1 {
		t.Fatalf("unexpected delete result: deleted=%d err=%v", deleted, err)
	}
	remaining, err := store.ListLogs(task.ID, "", 1, 50)
	if err != nil || remaining.Total != 4 {
		t.Fatalf("unexpected remaining logs: %#v err=%v", remaining, err)
	}
}
