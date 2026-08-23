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

func TestLogPaginationAndFilteredDeleteAPI(t *testing.T) {
	store := testStore(t)
	task, err := store.CreateTask(TaskInput{
		AlbumURL: "https://ifdian.net/album/44444444444444444444444444444444",
		VideoDir: "/videos/api-logs", IntervalMinutes: 60, Enabled: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, level := range []string{"info", "error", "info"} {
		if err := store.AddLog(LogEntry{TaskID: task.ID, Level: level, Event: "test", Message: level}); err != nil {
			t.Fatal(err)
		}
	}
	runner := NewRunner(store, config.NewConfig("ifdian.net", "/data", "/cookies.txt"), "", "")
	handler := NewServer(store, runner, "test").Handler()

	listRequest := httptest.NewRequest(http.MethodGet, "/api/logs?task_id=1&level=info&page=1&page_size=1", nil)
	listResponse := httptest.NewRecorder()
	handler.ServeHTTP(listResponse, listRequest)
	if listResponse.Code != http.StatusOK {
		t.Fatalf("list failed: status=%d body=%s", listResponse.Code, listResponse.Body.String())
	}
	var page LogPage
	if err := json.NewDecoder(listResponse.Body).Decode(&page); err != nil {
		t.Fatal(err)
	}
	if page.Total != 2 || page.TotalPages != 2 || len(page.Items) != 1 {
		t.Fatalf("unexpected API page: %#v", page)
	}

	deleteRequest := httptest.NewRequest(http.MethodDelete, "/api/logs?task_id=1&level=error", nil)
	deleteResponse := httptest.NewRecorder()
	handler.ServeHTTP(deleteResponse, deleteRequest)
	if deleteResponse.Code != http.StatusOK || !strings.Contains(deleteResponse.Body.String(), `"deleted":1`) {
		t.Fatalf("delete failed: status=%d body=%s", deleteResponse.Code, deleteResponse.Body.String())
	}

	badRequest := httptest.NewRequest(http.MethodDelete, "/api/logs?task_id=not-a-number", nil)
	badResponse := httptest.NewRecorder()
	handler.ServeHTTP(badResponse, badRequest)
	if badResponse.Code != http.StatusBadRequest {
		t.Fatalf("invalid destructive filter should fail, got %d", badResponse.Code)
	}
}
