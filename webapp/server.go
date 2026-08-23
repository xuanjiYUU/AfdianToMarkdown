package webapp

import (
	"AfdianToMarkdown/afdian"
	"AfdianToMarkdown/storage"
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"golang.org/x/exp/slog"
)

//go:embed static/*
var staticFiles embed.FS

type Server struct {
	store     *Store
	runner    *Runner
	startedAt time.Time
	version   string
}

func NewServer(store *Store, runner *Runner, version string) *Server {
	return &Server{store: store, runner: runner, startedAt: time.Now(), version: version}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("GET /api/status", s.status)
	mux.HandleFunc("GET /api/tasks", s.listTasks)
	mux.HandleFunc("GET /api/creator-plans", s.creatorPlans)
	mux.HandleFunc("POST /api/tasks", s.createTask)
	mux.HandleFunc("PUT /api/tasks/{id}", s.updateTask)
	mux.HandleFunc("DELETE /api/tasks/{id}", s.deleteTask)
	mux.HandleFunc("POST /api/tasks/{id}/run", s.runTask)
	mux.HandleFunc("POST /api/tasks/{id}/pause", s.pauseTask)
	mux.HandleFunc("GET /api/tasks/{id}/runs", s.listRuns)
	mux.HandleFunc("GET /api/logs", s.listLogs)
	mux.HandleFunc("DELETE /api/logs", s.deleteLogs)
	mux.Handle("/", staticHandler())
	return securityHeaders(mux)
}

func (s *Server) Serve(ctx context.Context, addr string) error {
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", addr, err)
	}
	s.runner.Start(ctx)
	httpServer := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       90 * time.Second,
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- httpServer.Serve(listener) }()
	slog.Info("Afdian Web 服务已启动", "addr", listener.Addr().String())
	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			return err
		}
		return s.runner.Wait(shutdownCtx)
	case err := <-serveErr:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "time": nowText()})
}

func (s *Server) status(w http.ResponseWriter, _ *http.Request) {
	tasks, err := s.store.ListTasks()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                true,
		"version":           s.version,
		"started_at":        s.startedAt.UTC().Format(time.RFC3339Nano),
		"server_time":       nowText(),
		"task_count":        len(tasks),
		"runner":            s.runner.Status(),
		"default_video_dir": s.runner.baseConfig.VideoDir,
	})
}

func (s *Server) listTasks(w http.ResponseWriter, _ *http.Request) {
	tasks, err := s.store.ListTasks()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if tasks == nil {
		tasks = []Task{}
	}
	writeJSON(w, http.StatusOK, tasks)
}

func (s *Server) creatorPlans(w http.ResponseWriter, r *http.Request) {
	_, slug, err := ParseCreatorURL(r.URL.Query().Get("creator_url"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	plans, err := afdian.GetCreatorPlansContext(r.Context(), s.runner.baseConfig, slug, s.runner.cookieString)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	if plans == nil {
		plans = []afdian.CreatorPlan{}
	}
	writeJSON(w, http.StatusOK, plans)
}

func (s *Server) resolveCreatorPlan(ctx context.Context, input *TaskInput) error {
	if input.SourceType != SourceCreatorPlan {
		return nil
	}
	canonical, slug, err := ParseCreatorURL(input.SourceURL)
	if err != nil {
		return err
	}
	plans, err := afdian.GetCreatorPlansContext(ctx, s.runner.baseConfig, slug, s.runner.cookieString)
	if err != nil {
		return err
	}
	for _, plan := range plans {
		if plan.PlanID == strings.ToLower(strings.TrimSpace(input.PlanID)) {
			input.SourceURL = canonical
			input.CreatorURL = canonical
			input.CreatorSlug = slug
			input.CreatorID = plan.CreatorID
			input.PlanID = plan.PlanID
			input.PlanName = plan.Name
			return nil
		}
	}
	return errors.New("所选档位不存在或已停用，请重新读取档位")
}

func (s *Server) createTask(w http.ResponseWriter, r *http.Request) {
	var input TaskInput
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if strings.TrimSpace(input.VideoDir) == "" {
		input.VideoDir = s.runner.baseConfig.VideoDir
	}
	if err := s.resolveCreatorPlan(r.Context(), &input); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := ValidateTaskInput(&input); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := storage.EnsureVideoDirectoryWritable(input.VideoDir); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("下载目录不可写，请检查目录属主和权限: %w", err))
		return
	}
	task, err := s.store.CreateTask(input)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	_ = s.store.AddLog(LogEntry{TaskID: task.ID, Level: "info", Event: "task_created", Message: "创建定时任务"})
	if input.RunNow {
		_ = s.runner.Trigger(task.ID)
	}
	writeJSON(w, http.StatusCreated, task)
}

func (s *Server) updateTask(w http.ResponseWriter, r *http.Request) {
	id, err := requestID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var input TaskInput
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if strings.TrimSpace(input.VideoDir) == "" {
		input.VideoDir = s.runner.baseConfig.VideoDir
	}
	if err := s.resolveCreatorPlan(r.Context(), &input); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := ValidateTaskInput(&input); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if s.runner.Status().RunningTaskID == id {
		existing, getErr := s.store.GetTask(id)
		if getErr != nil {
			writeStoreError(w, getErr)
			return
		}
		if input.AlbumURL != existing.AlbumURL || input.VideoDir != existing.VideoDir {
			writeError(w, http.StatusConflict, errors.New("任务运行时不能更换相册或下载目录"))
			return
		}
	}
	if err := storage.EnsureVideoDirectoryWritable(input.VideoDir); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("下载目录不可写，请检查目录属主和权限: %w", err))
		return
	}
	task, err := s.store.UpdateTask(id, input)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	_ = s.store.AddLog(LogEntry{TaskID: task.ID, Level: "info", Event: "task_updated", Message: "更新任务配置"})
	if input.RunNow {
		_ = s.runner.Trigger(task.ID)
	}
	writeJSON(w, http.StatusOK, task)
}

func (s *Server) deleteTask(w http.ResponseWriter, r *http.Request) {
	id, err := requestID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if s.runner.Status().RunningTaskID == id {
		writeError(w, http.StatusConflict, errors.New("任务正在运行，暂时不能删除"))
		return
	}
	if err := s.store.DeleteTask(id); err != nil {
		writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) runTask(w http.ResponseWriter, r *http.Request) {
	id, err := requestID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.runner.Trigger(id); err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"queued": true, "task_id": id})
}

func (s *Server) pauseTask(w http.ResponseWriter, r *http.Request) {
	id, err := requestID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.runner.Pause(id); err != nil {
		if errors.Is(err, ErrTaskNotRunning) {
			writeError(w, http.StatusConflict, err)
			return
		}
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"pausing": true, "task_id": id})
}

func (s *Server) listRuns(w http.ResponseWriter, r *http.Request) {
	id, err := requestID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	runs, err := s.store.ListRuns(id, queryInt(r, "limit", 20))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, runs)
}

func (s *Server) listLogs(w http.ResponseWriter, r *http.Request) {
	taskID, err := logTaskIDQuery(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	level, err := logLevelQuery(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	logs, err := s.store.ListLogs(taskID, level,
		queryInt(r, "page", 1), queryInt(r, "page_size", 50))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, logs)
}

func (s *Server) deleteLogs(w http.ResponseWriter, r *http.Request) {
	taskID, err := logTaskIDQuery(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	level, err := logLevelQuery(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	deleted, err := s.store.DeleteLogs(taskID, level)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": deleted})
}

func staticHandler() http.Handler {
	sub, err := fs.Sub(staticFiles, "static")
	if err != nil {
		panic(err)
	}
	files := http.FileServer(http.FS(sub))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		clean := strings.TrimPrefix(r.URL.Path, "/")
		if clean == "" {
			clean = "index.html"
		}
		if file, err := sub.Open(clean); err == nil {
			_ = file.Close()
			files.ServeHTTP(w, r)
			return
		}
		index, _ := fs.ReadFile(sub, "index.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(index)
	})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self'; script-src 'self'; img-src 'self' data:")
		next.ServeHTTP(w, r)
	})
}

func decodeJSON(r *http.Request, destination any) error {
	reader := io.LimitReader(r.Body, 1<<20)
	decoder := json.NewDecoder(reader)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return fmt.Errorf("无效请求: %w", err)
	}
	return nil
}

func requestID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, errors.New("无效任务 ID")
	}
	return id, nil
}

func queryInt(r *http.Request, name string, fallback int) int {
	value, err := strconv.Atoi(r.URL.Query().Get(name))
	if err != nil {
		return fallback
	}
	return value
}

func logLevelQuery(r *http.Request) (string, error) {
	level := strings.TrimSpace(strings.ToLower(r.URL.Query().Get("level")))
	switch level {
	case "", "info", "debug", "error":
		return level, nil
	default:
		return "", errors.New("无效日志级别")
	}
}

func logTaskIDQuery(r *http.Request) (int64, error) {
	raw := strings.TrimSpace(r.URL.Query().Get("task_id"))
	if raw == "" {
		return 0, nil
	}
	taskID, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || taskID < 0 {
		return 0, errors.New("无效日志任务 ID")
	}
	return taskID, nil
}

func writeStoreError(w http.ResponseWriter, err error) {
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, errors.New("任务不存在"))
		return
	}
	writeError(w, http.StatusBadRequest, err)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
