package webapp

import (
	"AfdianToMarkdown/config"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTaskAPIUsesDefaultAndExplicitVideoDirectories(t *testing.T) {
	store := testStore(t)
	runner := NewRunner(store, config.NewConfig("ifdian.net", "/data", "/cookies.txt"), "", "")
	runner.baseConfig.VideoDir = "/videos/default"
	handler := NewServer(store, runner, "test").Handler()

	create := func(body string) Task {
		t.Helper()
		request := httptest.NewRequest(http.MethodPost, "/api/tasks", strings.NewReader(body))
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusCreated {
			t.Fatalf("create failed: status=%d body=%s", response.Code, response.Body.String())
		}
		var task Task
		if err := json.NewDecoder(response.Body).Decode(&task); err != nil {
			t.Fatal(err)
		}
		return task
	}

	first := create(`{"album_url":"https://ifdian.net/album/11111111111111111111111111111111","interval_minutes":60,"enabled":false}`)
	second := create(`{"album_url":"https://ifdian.net/album/22222222222222222222222222222222","video_dir":"/videos/custom","interval_minutes":60,"enabled":false}`)
	if first.VideoDir != "/videos/default" || second.VideoDir != "/videos/custom" {
		t.Fatalf("unexpected API directories: first=%q second=%q", first.VideoDir, second.VideoDir)
	}
}

func TestPostIDFromURL(t *testing.T) {
	if got := postIDFromURL("https://ifdian.net/album/abc/post-123"); got != "post-123" {
		t.Fatalf("unexpected post id: %q", got)
	}
}

func TestPauseTaskAPI(t *testing.T) {
	store := testStore(t)
	task, err := store.CreateTask(TaskInput{
		AlbumURL: "https://ifdian.net/album/33333333333333333333333333333333",
		VideoDir: "/videos/pause", IntervalMinutes: 60, Enabled: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	runner := NewRunner(store, config.NewConfig("ifdian.net", "/data", "/cookies.txt"), "", "")
	runCtx, cancel := context.WithCancel(context.Background())
	runner.runningID = task.ID
	runner.runningCancel = cancel
	handler := NewServer(store, runner, "test").Handler()

	request := httptest.NewRequest(http.MethodPost, "/api/tasks/"+"1"+"/pause", strings.NewReader(`{}`))
	request.SetPathValue("id", "1")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusAccepted {
		t.Fatalf("pause failed: status=%d body=%s", response.Code, response.Body.String())
	}
	select {
	case <-runCtx.Done():
	default:
		t.Fatal("pause endpoint did not cancel the running context")
	}
}
