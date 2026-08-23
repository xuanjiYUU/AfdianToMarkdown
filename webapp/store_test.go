package webapp

import (
	"testing"
	"time"
)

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
