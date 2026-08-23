package webapp

import (
	"AfdianToMarkdown/config"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestTaskAPIUsesDefaultAndExplicitVideoDirectories(t *testing.T) {
	store := testStore(t)
	runner := NewRunner(store, config.NewConfig("ifdian.net", "/data", "/cookies.txt"), "", "")
	videoRoot := t.TempDir()
	defaultDir := filepath.Join(videoRoot, "default")
	customDir := filepath.Join(videoRoot, "custom")
	runner.baseConfig.VideoDir = defaultDir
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
	second := create(`{"album_url":"https://ifdian.net/album/22222222222222222222222222222222","video_dir":"` + customDir + `","interval_minutes":60,"enabled":false}`)
	if first.VideoDir != defaultDir || second.VideoDir != customDir {
		t.Fatalf("unexpected API directories: first=%q second=%q", first.VideoDir, second.VideoDir)
	}
}

func TestCreatorPlanDiscoveryAndTaskCreationAPI(t *testing.T) {
	creatorID := "ff8b0492c95811ecb44252540025c377"
	planID := "7100f8187c7c11f1a2bb52540025c377"
	afdianServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/user/get-profile-by-slug":
			_, _ = w.Write([]byte(`{"ec":200,"data":{"user":{"user_id":"` + creatorID + `","name":"辣不辣Hyo"}}}`))
		case "/api/creator/get-plans":
			_, _ = w.Write([]byte(`{"ec":200,"data":{"list":[{"plan_id":"` + planID + `","name":"辣堡王会员","price":"40.00","status":1}],"planIdCountMap":{"` + planID + `":"602"}}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer afdianServer.Close()

	store := testStore(t)
	cfg := config.NewConfig("ifdian.net", "/data", "/cookies.txt")
	cfg.Host = strings.TrimPrefix(afdianServer.URL, "http://")
	cfg.HostUrl = afdianServer.URL
	runner := NewRunner(store, cfg, "cookie=value", "auth_token=value")
	handler := NewServer(store, runner, "test").Handler()

	discover := httptest.NewRequest(http.MethodGet, "/api/creator-plans?creator_url=https%3A%2F%2Fifdian.net%2Fa%2F520Labula_", nil)
	discoverResponse := httptest.NewRecorder()
	handler.ServeHTTP(discoverResponse, discover)
	if discoverResponse.Code != http.StatusOK || !strings.Contains(discoverResponse.Body.String(), `"post_count":602`) {
		t.Fatalf("discover failed: status=%d body=%s", discoverResponse.Code, discoverResponse.Body.String())
	}

	body := `{"name":"creator plan","source_type":"creator_plan","source_url":"https://ifdian.net/a/520Labula_","plan_id":"` + planID + `","video_dir":"` + filepath.Join(t.TempDir(), "labula") + `","interval_minutes":60,"enabled":false}`
	create := httptest.NewRequest(http.MethodPost, "/api/tasks", strings.NewReader(body))
	createResponse := httptest.NewRecorder()
	handler.ServeHTTP(createResponse, create)
	if createResponse.Code != http.StatusCreated {
		t.Fatalf("create failed: status=%d body=%s", createResponse.Code, createResponse.Body.String())
	}
	var task Task
	if err := json.NewDecoder(createResponse.Body).Decode(&task); err != nil {
		t.Fatal(err)
	}
	if task.SourceType != SourceCreatorPlan || task.CreatorID != creatorID || task.PlanID != planID || task.PlanName != "辣堡王会员" {
		t.Fatalf("unexpected creator plan task: %#v", task)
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
