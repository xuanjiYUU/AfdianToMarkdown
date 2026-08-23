package webapp

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

type Store struct {
	db *sql.DB
}

func OpenStore(dbPath string) (*Store, error) {
	if dbPath == "" {
		return nil, errors.New("database path is required")
	}
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		return nil, fmt.Errorf("create database directory: %w", err)
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	store := &Store{db: db}
	if err := store.init(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) init() error {
	statements := []string{
		`PRAGMA journal_mode=WAL`,
		`PRAGMA busy_timeout=5000`,
		`PRAGMA foreign_keys=ON`,
		`CREATE TABLE IF NOT EXISTS tasks (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL DEFAULT '',
			album_url TEXT NOT NULL UNIQUE,
			album_id TEXT NOT NULL UNIQUE,
			source_type TEXT NOT NULL DEFAULT 'album',
			creator_url TEXT NOT NULL DEFAULT '',
			creator_slug TEXT NOT NULL DEFAULT '',
			creator_id TEXT NOT NULL DEFAULT '',
			plan_id TEXT NOT NULL DEFAULT '',
			plan_name TEXT NOT NULL DEFAULT '',
			video_dir TEXT NOT NULL,
			interval_minutes INTEGER NOT NULL,
			download_delay_seconds INTEGER NOT NULL DEFAULT 5,
			enabled INTEGER NOT NULL DEFAULT 1,
			full_scan_done INTEGER NOT NULL DEFAULT 0,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			last_run_at TEXT NOT NULL DEFAULT '',
			next_run_at TEXT NOT NULL DEFAULT '',
			last_status TEXT NOT NULL DEFAULT 'never',
			last_message TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE TABLE IF NOT EXISTS seen_posts (
			task_id INTEGER NOT NULL,
			post_id TEXT NOT NULL,
			title TEXT NOT NULL,
			post_url TEXT NOT NULL,
			publish_time TEXT NOT NULL,
			status TEXT NOT NULL,
			video_path TEXT NOT NULL DEFAULT '',
			last_error TEXT NOT NULL DEFAULT '',
			first_seen_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			PRIMARY KEY (task_id, post_id),
			FOREIGN KEY (task_id) REFERENCES tasks(id) ON DELETE CASCADE
		)`,
		`CREATE TABLE IF NOT EXISTS runs (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			task_id INTEGER NOT NULL,
			started_at TEXT NOT NULL,
			finished_at TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL,
			checked_posts INTEGER NOT NULL DEFAULT 0,
			new_posts INTEGER NOT NULL DEFAULT 0,
			downloaded INTEGER NOT NULL DEFAULT 0,
			skipped INTEGER NOT NULL DEFAULT 0,
			no_video INTEGER NOT NULL DEFAULT 0,
			failed INTEGER NOT NULL DEFAULT 0,
			message TEXT NOT NULL DEFAULT '',
			FOREIGN KEY (task_id) REFERENCES tasks(id) ON DELETE CASCADE
		)`,
		`CREATE TABLE IF NOT EXISTS logs (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			task_id INTEGER,
			run_id INTEGER,
			timestamp TEXT NOT NULL,
			level TEXT NOT NULL,
			event TEXT NOT NULL,
			message TEXT NOT NULL,
			post_title TEXT NOT NULL DEFAULT '',
			FOREIGN KEY (task_id) REFERENCES tasks(id) ON DELETE CASCADE,
			FOREIGN KEY (run_id) REFERENCES runs(id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_tasks_due ON tasks(enabled, next_run_at)`,
		`CREATE INDEX IF NOT EXISTS idx_seen_status ON seen_posts(task_id, status)`,
		`CREATE INDEX IF NOT EXISTS idx_runs_task ON runs(task_id, id DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_logs_task ON logs(task_id, id DESC)`,
	}
	for _, statement := range statements {
		if _, err := s.db.Exec(statement); err != nil {
			return fmt.Errorf("initialize database: %w", err)
		}
	}
	if err := s.ensureColumn("tasks", "download_delay_seconds", "INTEGER NOT NULL DEFAULT 5"); err != nil {
		return err
	}
	for _, migration := range []struct{ name, definition string }{
		{"source_type", "TEXT NOT NULL DEFAULT 'album'"},
		{"creator_url", "TEXT NOT NULL DEFAULT ''"},
		{"creator_slug", "TEXT NOT NULL DEFAULT ''"},
		{"creator_id", "TEXT NOT NULL DEFAULT ''"},
		{"plan_id", "TEXT NOT NULL DEFAULT ''"},
		{"plan_name", "TEXT NOT NULL DEFAULT ''"},
	} {
		if err := s.ensureColumn("tasks", migration.name, migration.definition); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) ensureColumn(table, column, definition string) error {
	rows, err := s.db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return err
	}
	found := false
	for rows.Next() {
		var cid, notNull, primaryKey int
		var name, columnType string
		var defaultValue any
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
			_ = rows.Close()
			return err
		}
		if name == column {
			found = true
		}
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if found {
		return nil
	}
	if _, err := s.db.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + column + ` ` + definition); err != nil {
		return fmt.Errorf("migrate database column %s.%s: %w", table, column, err)
	}
	return nil
}

const taskSelect = `SELECT t.id, t.name, t.album_url, t.album_id, t.source_type, t.creator_url, t.creator_slug,
	t.creator_id, t.plan_id, t.plan_name, t.video_dir, t.interval_minutes, t.download_delay_seconds,
	t.enabled, t.full_scan_done, t.created_at, t.updated_at, t.last_run_at,
	t.next_run_at, t.last_status, t.last_message,
	(SELECT COUNT(*) FROM seen_posts p WHERE p.task_id=t.id),
	(SELECT COUNT(*) FROM seen_posts p WHERE p.task_id=t.id AND p.status='downloaded')
	FROM tasks t`

func scanTask(scanner interface{ Scan(...any) error }) (Task, error) {
	var task Task
	var enabled, fullScan int
	err := scanner.Scan(&task.ID, &task.Name, &task.AlbumURL, &task.AlbumID, &task.SourceType, &task.CreatorURL,
		&task.CreatorSlug, &task.CreatorID, &task.PlanID, &task.PlanName, &task.VideoDir, &task.IntervalMinutes,
		&task.DownloadDelaySeconds, &enabled, &fullScan, &task.CreatedAt, &task.UpdatedAt, &task.LastRunAt,
		&task.NextRunAt, &task.LastStatus, &task.LastMessage, &task.SeenPosts, &task.Downloaded)
	task.Enabled = enabled != 0
	task.FullScanDone = fullScan != 0
	if task.SourceType == SourceCreatorPlan {
		task.SourceURL = task.CreatorURL
	} else {
		task.SourceType = SourceAlbum
		task.SourceURL = task.AlbumURL
	}
	return task, err
}

func (s *Store) CreateTask(input TaskInput) (Task, error) {
	if err := ValidateTaskInput(&input); err != nil {
		return Task{}, err
	}
	albumID := input.PlanID
	if input.SourceType == SourceAlbum {
		_, albumID, _ = ParseAlbumURL(input.AlbumURL)
	}
	now := time.Now().UTC()
	next := ""
	if input.Enabled {
		if input.RunNow {
			next = now.Format(time.RFC3339Nano)
		} else {
			next = now.Add(time.Duration(input.IntervalMinutes) * time.Minute).Format(time.RFC3339Nano)
		}
	}
	result, err := s.db.Exec(`INSERT INTO tasks
		(name, album_url, album_id, source_type, creator_url, creator_slug, creator_id, plan_id, plan_name,
		video_dir, interval_minutes, download_delay_seconds, enabled, created_at, updated_at, next_run_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, input.Name, input.AlbumURL, albumID,
		input.SourceType, input.CreatorURL, input.CreatorSlug, input.CreatorID, input.PlanID, input.PlanName, input.VideoDir,
		input.IntervalMinutes, *input.DownloadDelaySeconds, boolInt(input.Enabled), now.Format(time.RFC3339Nano),
		now.Format(time.RFC3339Nano), next)
	if err != nil {
		return Task{}, friendlyDBError(err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		return Task{}, err
	}
	return s.GetTask(id)
}

func (s *Store) UpdateTask(id int64, input TaskInput) (Task, error) {
	if err := ValidateTaskInput(&input); err != nil {
		return Task{}, err
	}
	albumID := input.PlanID
	if input.SourceType == SourceAlbum {
		_, albumID, _ = ParseAlbumURL(input.AlbumURL)
	}
	existing, err := s.GetTask(id)
	if err != nil {
		return Task{}, err
	}
	next := existing.NextRunAt
	if !input.Enabled {
		next = ""
	} else if !existing.Enabled || input.RunNow {
		next = nowText()
	} else if input.IntervalMinutes != existing.IntervalMinutes {
		next = time.Now().UTC().Add(time.Duration(input.IntervalMinutes) * time.Minute).Format(time.RFC3339Nano)
	}
	resetCache := existing.SourceType != input.SourceType || existing.AlbumID != albumID || existing.VideoDir != input.VideoDir
	tx, err := s.db.Begin()
	if err != nil {
		return Task{}, err
	}
	defer func() { _ = tx.Rollback() }()
	result, err := tx.Exec(`UPDATE tasks SET name=?, album_url=?, album_id=?, source_type=?, creator_url=?, creator_slug=?, creator_id=?, plan_id=?, plan_name=?,
		video_dir=?, interval_minutes=?, download_delay_seconds=?,
		enabled=?, updated_at=?, next_run_at=?, full_scan_done=CASE WHEN ? THEN 0 ELSE full_scan_done END,
		last_status=CASE WHEN ? THEN 'never' ELSE last_status END,
		last_message=CASE WHEN ? THEN '任务来源或下载目录已更换，等待首次扫描' ELSE last_message END WHERE id=?`,
		input.Name, input.AlbumURL, albumID, input.SourceType, input.CreatorURL, input.CreatorSlug, input.CreatorID, input.PlanID,
		input.PlanName, input.VideoDir, input.IntervalMinutes, *input.DownloadDelaySeconds, boolInt(input.Enabled),
		nowText(), next, boolInt(resetCache), boolInt(resetCache), boolInt(resetCache), id)
	if err != nil {
		return Task{}, friendlyDBError(err)
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return Task{}, sql.ErrNoRows
	}
	if resetCache {
		if _, err := tx.Exec(`DELETE FROM seen_posts WHERE task_id=?`, id); err != nil {
			return Task{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Task{}, err
	}
	return s.GetTask(id)
}

func (s *Store) DeleteTask(id int64) error {
	result, err := s.db.Exec(`DELETE FROM tasks WHERE id=?`, id)
	if err != nil {
		return err
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) GetTask(id int64) (Task, error) {
	return scanTask(s.db.QueryRow(taskSelect+` WHERE t.id=?`, id))
}

func (s *Store) ListTasks() ([]Task, error) {
	rows, err := s.db.Query(taskSelect + ` ORDER BY t.id DESC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var tasks []Task
	for rows.Next() {
		task, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		tasks = append(tasks, task)
	}
	return tasks, rows.Err()
}

func (s *Store) ListDueTasks(now time.Time) ([]int64, error) {
	rows, err := s.db.Query(`SELECT id FROM tasks WHERE enabled=1 AND next_run_at<>'' AND next_run_at<=? ORDER BY next_run_at`, now.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Store) ScheduleNow(id int64) error {
	result, err := s.db.Exec(`UPDATE tasks SET next_run_at=?, updated_at=? WHERE id=?`, nowText(), nowText(), id)
	if err != nil {
		return err
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) StartRun(taskID int64) (int64, error) {
	now := nowText()
	result, err := s.db.Exec(`INSERT INTO runs(task_id, started_at, status) VALUES(?, ?, 'running')`, taskID, now)
	if err != nil {
		return 0, err
	}
	runID, err := result.LastInsertId()
	if err != nil {
		return 0, err
	}
	_, err = s.db.Exec(`UPDATE tasks SET last_run_at=?, last_status='running', last_message='正在检查', updated_at=? WHERE id=?`, now, now, taskID)
	return runID, err
}

// RecoverInterruptedRuns repairs state left behind when the service stopped mid-run.
func (s *Store) RecoverInterruptedRuns() error {
	now := time.Now().UTC()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.Query(`SELECT id, enabled, interval_minutes FROM tasks WHERE last_status='running'`)
	if err != nil {
		return err
	}
	type interruptedTask struct {
		id              int64
		enabled         bool
		intervalMinutes int
	}
	var tasks []interruptedTask
	for rows.Next() {
		var task interruptedTask
		var enabled int
		if err := rows.Scan(&task.id, &enabled, &task.intervalMinutes); err != nil {
			_ = rows.Close()
			return err
		}
		task.enabled = enabled != 0
		tasks = append(tasks, task)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE runs SET status='paused', finished_at=?, message='服务停止，任务已中断' WHERE status='running'`, now.Format(time.RFC3339Nano)); err != nil {
		return err
	}
	for _, task := range tasks {
		next := ""
		if task.enabled {
			next = now.Add(time.Duration(task.intervalMinutes) * time.Minute).Format(time.RFC3339Nano)
		}
		if _, err := tx.Exec(`UPDATE tasks SET last_status='paused', last_message='上次运行因服务停止而中断', next_run_at=?, updated_at=? WHERE id=?`,
			next, now.Format(time.RFC3339Nano), task.id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) FinishRun(task Task, runID int64, status, message string, stats RunStats, fullScanDone bool) error {
	now := time.Now().UTC()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var enabled int
	var intervalMinutes int
	if err := tx.QueryRow(`SELECT enabled, interval_minutes FROM tasks WHERE id=?`, task.ID).Scan(&enabled, &intervalMinutes); err != nil {
		return err
	}
	next := ""
	if enabled != 0 {
		next = now.Add(time.Duration(intervalMinutes) * time.Minute).Format(time.RFC3339Nano)
	}
	_, err = tx.Exec(`UPDATE runs SET finished_at=?, status=?, checked_posts=?, new_posts=?, downloaded=?,
		skipped=?, no_video=?, failed=?, message=? WHERE id=?`, now.Format(time.RFC3339Nano), status,
		stats.CheckedPosts, stats.NewPosts, stats.Downloaded, stats.Skipped, stats.NoVideo, stats.Failed, message, runID)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`UPDATE tasks SET last_status=?, last_message=?, next_run_at=?, full_scan_done=?, updated_at=? WHERE id=?`,
		status, message, next, boolInt(fullScanDone), now.Format(time.RFC3339Nano), task.ID)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) GetSeenPost(taskID int64, postID string) (SeenPost, bool, error) {
	var post SeenPost
	err := s.db.QueryRow(`SELECT task_id, post_id, title, post_url, publish_time, status, video_path, last_error
		FROM seen_posts WHERE task_id=? AND post_id=?`, taskID, postID).Scan(&post.TaskID, &post.PostID,
		&post.Title, &post.PostURL, &post.PublishTime, &post.Status, &post.VideoPath, &post.LastError)
	if errors.Is(err, sql.ErrNoRows) {
		return SeenPost{}, false, nil
	}
	return post, err == nil, err
}

func (s *Store) UpsertSeenPost(post SeenPost) error {
	now := nowText()
	_, err := s.db.Exec(`INSERT INTO seen_posts
		(task_id, post_id, title, post_url, publish_time, status, video_path, last_error, first_seen_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(task_id, post_id) DO UPDATE SET title=excluded.title, post_url=excluded.post_url,
		publish_time=excluded.publish_time, status=excluded.status, video_path=excluded.video_path,
		last_error=excluded.last_error, updated_at=excluded.updated_at`, post.TaskID, post.PostID, post.Title,
		post.PostURL, post.PublishTime, post.Status, post.VideoPath, post.LastError, now, now)
	return err
}

func (s *Store) ListFailedPosts(taskID int64, limit int) ([]SeenPost, error) {
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	rows, err := s.db.Query(`SELECT task_id, post_id, title, post_url, publish_time, status, video_path, last_error
		FROM seen_posts WHERE task_id=? AND status='failed' ORDER BY updated_at LIMIT ?`, taskID, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var posts []SeenPost
	for rows.Next() {
		var post SeenPost
		if err := rows.Scan(&post.TaskID, &post.PostID, &post.Title, &post.PostURL, &post.PublishTime,
			&post.Status, &post.VideoPath, &post.LastError); err != nil {
			return nil, err
		}
		posts = append(posts, post)
	}
	return posts, rows.Err()
}

func (s *Store) AddLog(entry LogEntry) error {
	if entry.Timestamp == "" {
		entry.Timestamp = nowText()
	}
	_, err := s.db.Exec(`INSERT INTO logs(task_id, run_id, timestamp, level, event, message, post_title)
		VALUES(NULLIF(?,0), NULLIF(?,0), ?, ?, ?, ?, ?)`, entry.TaskID, entry.RunID, entry.Timestamp,
		entry.Level, entry.Event, entry.Message, entry.PostTitle)
	return err
}

func logFilter(taskID int64, level string) (string, []any) {
	where := ""
	args := []any{}
	if taskID > 0 {
		where = ` WHERE task_id=?`
		args = append(args, taskID)
	}
	if level != "" {
		if where == "" {
			where = ` WHERE level=?`
		} else {
			where += ` AND level=?`
		}
		args = append(args, level)
	}
	return where, args
}

func (s *Store) ListLogs(taskID int64, level string, page, pageSize int) (LogPage, error) {
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 50
	}
	where, args := logFilter(taskID, level)
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM logs l`+where, args...).Scan(&total); err != nil {
		return LogPage{}, err
	}
	totalPages := 0
	if total > 0 {
		totalPages = (total + pageSize - 1) / pageSize
		if page > totalPages {
			page = totalPages
		}
	}
	query := `SELECT l.id, COALESCE(l.task_id,0), COALESCE(t.name,''), COALESCE(l.run_id,0),
		l.timestamp, l.level, l.event, l.message, l.post_title
		FROM logs l LEFT JOIN tasks t ON t.id=l.task_id`
	query += where + ` ORDER BY l.id DESC LIMIT ? OFFSET ?`
	args = append(args, pageSize, (page-1)*pageSize)
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return LogPage{}, err
	}
	defer func() { _ = rows.Close() }()
	logs := make([]LogEntry, 0)
	for rows.Next() {
		var entry LogEntry
		if err := rows.Scan(&entry.ID, &entry.TaskID, &entry.TaskName, &entry.RunID, &entry.Timestamp,
			&entry.Level, &entry.Event, &entry.Message, &entry.PostTitle); err != nil {
			return LogPage{}, err
		}
		logs = append(logs, entry)
	}
	if err := rows.Err(); err != nil {
		return LogPage{}, err
	}
	return LogPage{Items: logs, Page: page, PageSize: pageSize, Total: total, TotalPages: totalPages}, nil
}

func (s *Store) DeleteLogs(taskID int64, level string) (int64, error) {
	where, args := logFilter(taskID, level)
	result, err := s.db.Exec(`DELETE FROM logs`+where, args...)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func (s *Store) ListRuns(taskID int64, limit int) ([]Run, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := s.db.Query(`SELECT id, task_id, started_at, finished_at, status, checked_posts, new_posts,
		downloaded, skipped, no_video, failed, message FROM runs WHERE task_id=? ORDER BY id DESC LIMIT ?`, taskID, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	runs := make([]Run, 0)
	for rows.Next() {
		var run Run
		if err := rows.Scan(&run.ID, &run.TaskID, &run.StartedAt, &run.FinishedAt, &run.Status,
			&run.CheckedPosts, &run.NewPosts, &run.Downloaded, &run.Skipped, &run.NoVideo,
			&run.Failed, &run.Message); err != nil {
			return nil, err
		}
		runs = append(runs, run)
	}
	return runs, rows.Err()
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func friendlyDBError(err error) error {
	if err == nil {
		return nil
	}
	if contains(err.Error(), "UNIQUE constraint failed") {
		return fmt.Errorf("该相册已经存在")
	}
	return err
}

func contains(value, target string) bool {
	for i := 0; i+len(target) <= len(value); i++ {
		if value[i:i+len(target)] == target {
			return true
		}
	}
	return false
}
