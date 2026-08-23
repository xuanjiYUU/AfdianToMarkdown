package webapp

import (
	"AfdianToMarkdown/afdian"
	"AfdianToMarkdown/config"
	"AfdianToMarkdown/storage"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"time"

	md "github.com/JohannesKaufmann/html-to-markdown"
	"golang.org/x/exp/slog"
)

type RunnerStatus struct {
	RunningTaskID int64 `json:"running_task_id,omitempty"`
	QueueLength   int   `json:"queue_length"`
}

type Runner struct {
	store         *Store
	baseConfig    *config.Config
	cookieString  string
	authToken     string
	queue         chan int64
	mu            sync.Mutex
	queued        map[int64]struct{}
	runningID     int64
	runningCancel context.CancelFunc
	wg            sync.WaitGroup
}

var ErrTaskNotRunning = errors.New("任务当前没有在运行")

func NewRunner(store *Store, cfg *config.Config, cookieString, authToken string) *Runner {
	return &Runner{
		store:        store,
		baseConfig:   cfg,
		cookieString: cookieString,
		authToken:    authToken,
		queue:        make(chan int64, 128),
		queued:       make(map[int64]struct{}),
	}
}

func (r *Runner) Start(ctx context.Context) {
	if err := r.store.RecoverInterruptedRuns(); err != nil {
		slog.Error("恢复中断任务状态失败", "error", err)
	}
	r.wg.Add(2)
	go func() {
		defer r.wg.Done()
		r.worker(ctx)
	}()
	go func() {
		defer r.wg.Done()
		r.scheduler(ctx)
	}()
}

func (r *Runner) Wait(ctx context.Context) error {
	done := make(chan struct{})
	go func() {
		r.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *Runner) Status() RunnerStatus {
	r.mu.Lock()
	defer r.mu.Unlock()
	return RunnerStatus{RunningTaskID: r.runningID, QueueLength: len(r.queued)}
}

func (r *Runner) Trigger(taskID int64) error {
	if _, err := r.store.GetTask(taskID); err != nil {
		return err
	}
	if err := r.store.ScheduleNow(taskID); err != nil {
		return err
	}
	r.enqueue(taskID)
	return nil
}

func (r *Runner) Pause(taskID int64) error {
	if _, err := r.store.GetTask(taskID); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.runningID != taskID || r.runningCancel == nil {
		return ErrTaskNotRunning
	}
	r.runningCancel()
	return nil
}

func (r *Runner) scheduler(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	r.enqueueDue()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			r.enqueueDue()
		}
	}
}

func (r *Runner) enqueueDue() {
	ids, err := r.store.ListDueTasks(time.Now())
	if err != nil {
		slog.Error("查询到期任务失败", "error", err)
		return
	}
	for _, id := range ids {
		r.enqueue(id)
	}
}

func (r *Runner) enqueue(taskID int64) {
	r.mu.Lock()
	if _, exists := r.queued[taskID]; exists {
		r.mu.Unlock()
		return
	}
	r.queued[taskID] = struct{}{}
	r.mu.Unlock()
	select {
	case r.queue <- taskID:
	default:
		r.mu.Lock()
		delete(r.queued, taskID)
		r.mu.Unlock()
		slog.Error("任务队列已满", "task_id", taskID)
	}
}

func (r *Runner) worker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case taskID := <-r.queue:
			runCtx, cancel := context.WithCancel(ctx)
			r.mu.Lock()
			r.runningID = taskID
			r.runningCancel = cancel
			r.mu.Unlock()
			r.runTask(runCtx, taskID)
			cancel()
			r.mu.Lock()
			r.runningID = 0
			r.runningCancel = nil
			delete(r.queued, taskID)
			r.mu.Unlock()
		}
	}
}

func (r *Runner) runTask(ctx context.Context, taskID int64) {
	task, err := r.store.GetTask(taskID)
	if err != nil {
		if err != sql.ErrNoRows {
			slog.Error("读取任务失败", "task_id", taskID, "error", err)
		}
		return
	}
	runID, err := r.store.StartRun(task.ID)
	if err != nil {
		slog.Error("创建运行记录失败", "task_id", task.ID, "error", err)
		return
	}
	stats := RunStats{}
	fullScanDone := task.FullScanDone
	r.log(task, runID, "info", "run_start", fmt.Sprintf("开始检查相册，模式：%s", scanMode(task.FullScanDone)), "")

	status, message := "success", "检查完成"
	if err := r.executeTask(ctx, task, runID, &stats, &fullScanDone); errors.Is(err, context.Canceled) {
		status = "paused"
		message = "已暂停当前工作"
		r.log(task, runID, "info", "run_paused", message, "")
	} else if err != nil {
		status = "failed"
		message = err.Error()
		stats.Failed++
		r.log(task, runID, "error", "run_failed", message, "")
	} else if stats.Failed > 0 {
		status = "partial"
		message = fmt.Sprintf("检查完成，%d 项失败，将在下次重试", stats.Failed)
	}
	if status != "failed" && status != "paused" {
		message = fmt.Sprintf("检查 %d，新发现 %d，下载 %d，跳过 %d，无视频 %d，失败 %d",
			stats.CheckedPosts, stats.NewPosts, stats.Downloaded, stats.Skipped, stats.NoVideo, stats.Failed)
		r.log(task, runID, "info", "run_finish", message, "")
	}
	if err := r.store.FinishRun(task, runID, status, message, stats, fullScanDone); err != nil {
		slog.Error("保存运行结果失败", "task_id", task.ID, "error", err)
	}
}

func (r *Runner) executeTask(ctx context.Context, task Task, runID int64, stats *RunStats, fullScanDone *bool) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}
	cfg := *r.baseConfig
	cfg.VideoDir = task.VideoDir
	videos, err := storage.ScanExistingVideos(cfg.VideoDir)
	if err != nil {
		return fmt.Errorf("扫描视频目录失败: %w", err)
	}
	cfg.ExistingVideos = videos
	converter := md.NewConverter("", true, nil)

	failedPosts, err := r.store.ListFailedPosts(task.ID, 100)
	if err != nil {
		return fmt.Errorf("读取失败重试队列: %w", err)
	}
	for _, cached := range failedPosts {
		if err := ctx.Err(); err != nil {
			return err
		}
		post := afdian.Post{Name: cached.Title, Url: cached.PostURL}
		if published, err := time.Parse(time.RFC3339Nano, cached.PublishTime); err == nil {
			post.PublishTime = published
		}
		if err := r.processPost(ctx, task, runID, &cfg, converter, post, cached.PostID, stats); err != nil {
			return err
		}
	}

	info, err := afdian.GetAlbumInfoContext(ctx, &cfg, task.AlbumID, r.cookieString)
	if err != nil {
		return fmt.Errorf("读取相册信息失败: %w", err)
	}
	r.log(task, runID, "info", "album_info", fmt.Sprintf("相册 %s，共 %d 篇帖子", info.AlbumName, info.PostCount), "")

	seenThisRun := make(map[string]struct{})
	initialScan := !task.FullScanDone
	for offset := int64(0); ; offset += 10 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if initialScan && offset >= info.PostCount {
			break
		}
		posts, err := afdian.GetAlbumPostPageContext(ctx, &cfg, task.AlbumID, r.cookieString, offset, "desc")
		if err != nil {
			return fmt.Errorf("读取相册第 %d 页失败: %w", offset/10+1, err)
		}
		if len(posts) == 0 {
			break
		}
		unseenOnPage := 0
		for _, post := range posts {
			if err := ctx.Err(); err != nil {
				return err
			}
			postID := postIDFromURL(post.Url)
			if postID == "" {
				continue
			}
			if _, duplicate := seenThisRun[postID]; duplicate {
				continue
			}
			seenThisRun[postID] = struct{}{}
			stats.CheckedPosts++
			cached, exists, err := r.store.GetSeenPost(task.ID, postID)
			if err != nil {
				return fmt.Errorf("读取帖子缓存失败: %w", err)
			}
			if exists && cached.Status != "failed" {
				stats.Skipped++
				continue
			}
			unseenOnPage++
			stats.NewPosts++
			if err := r.processPost(ctx, task, runID, &cfg, converter, post, postID, stats); err != nil {
				return err
			}
		}
		if !initialScan && unseenOnPage == 0 {
			r.log(task, runID, "info", "cache_boundary", fmt.Sprintf("第 %d 页全部已缓存，停止继续翻页", offset/10+1), "")
			break
		}
		if err := waitContext(ctx, time.Duration(afdian.DelayMs)*time.Millisecond); err != nil {
			return err
		}
	}
	if initialScan {
		*fullScanDone = true
	}
	return nil
}

func (r *Runner) processPost(ctx context.Context, task Task, runID int64, cfg *config.Config, converter *md.Converter, post afdian.Post, postID string, stats *RunStats) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	seen := SeenPost{
		TaskID:      task.ID,
		PostID:      postID,
		Title:       post.Name,
		PostURL:     post.Url,
		PublishTime: post.PublishTime.UTC().Format(time.RFC3339Nano),
	}
	if existing, ok := storage.FindExistingVideo(cfg, post.Name); ok {
		seen.Status = "skipped_existing"
		seen.VideoPath = existing
		stats.Skipped++
		if err := r.store.UpsertSeenPost(seen); err != nil {
			return err
		}
		r.log(task, runID, "info", "skip_existing", "已存在同标题视频，跳过", post.Name)
		return nil
	}

	_, _, videoURL, err := afdian.GetPostContentContext(ctx, cfg, post.Url, r.authToken, converter)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if err != nil {
		seen.Status = "failed"
		seen.LastError = err.Error()
		stats.Failed++
		if storeErr := r.store.UpsertSeenPost(seen); storeErr != nil {
			return storeErr
		}
		r.log(task, runID, "error", "post_failed", err.Error(), post.Name)
		return nil
	}
	if videoURL == "" {
		seen.Status = "no_video"
		stats.NoVideo++
		if err := r.store.UpsertSeenPost(seen); err != nil {
			return err
		}
		r.log(task, runID, "debug", "no_video", "帖子不包含视频，已缓存", post.Name)
		return nil
	}

	pseudoPath := filepath.Join(cfg.DataDir, ".web", fmt.Sprintf("task-%d.md", task.ID))
	local, skipped, err := storage.DownloadVideoIfMissingContext(ctx, cfg, pseudoPath, post.Name, videoURL)
	if errors.Is(err, context.Canceled) {
		return err
	}
	if err != nil {
		seen.Status = "failed"
		seen.LastError = err.Error()
		stats.Failed++
		if storeErr := r.store.UpsertSeenPost(seen); storeErr != nil {
			return storeErr
		}
		r.log(task, runID, "error", "download_failed", err.Error(), post.Name)
		return nil
	}
	seen.VideoPath = local
	if skipped {
		seen.Status = "skipped_existing"
		stats.Skipped++
		r.log(task, runID, "info", "skip_existing", "下载前再次确认文件已存在，跳过", post.Name)
	} else {
		seen.Status = "downloaded"
		stats.Downloaded++
		r.log(task, runID, "info", "downloaded", fmt.Sprintf("下载完成：%s", local), post.Name)
		if err := r.store.UpsertSeenPost(seen); err != nil {
			return err
		}
		if err := afdian.MediaDownloadDelayContext(ctx); err != nil {
			return err
		}
		return nil
	}
	return r.store.UpsertSeenPost(seen)
}

func waitContext(ctx context.Context, duration time.Duration) error {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (r *Runner) log(task Task, runID int64, level, event, message, postTitle string) {
	entry := LogEntry{TaskID: task.ID, RunID: runID, Level: level, Event: event, Message: message, PostTitle: postTitle}
	if err := r.store.AddLog(entry); err != nil {
		slog.Error("写入 Web 日志失败", "error", err)
	}
	switch level {
	case "error":
		slog.Error(message, "task", task.Name, "post", postTitle)
	case "debug":
		slog.Debug(message, "task", task.Name, "post", postTitle)
	default:
		slog.Info(message, "task", task.Name, "post", postTitle)
	}
}

func scanMode(fullScanDone bool) string {
	if fullScanDone {
		return "增量检查"
	}
	return "首次完整建缓存"
}

func postIDFromURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) == 0 {
		return ""
	}
	return parts[len(parts)-1]
}
