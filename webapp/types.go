package webapp

import (
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var albumIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{32}$`)

const (
	SourceAlbum       = "album"
	SourceCreatorPlan = "creator_plan"
)

type Task struct {
	ID                   int64  `json:"id"`
	Name                 string `json:"name"`
	AlbumURL             string `json:"album_url"`
	AlbumID              string `json:"album_id"`
	SourceType           string `json:"source_type"`
	SourceURL            string `json:"source_url"`
	CreatorURL           string `json:"creator_url,omitempty"`
	CreatorSlug          string `json:"creator_slug,omitempty"`
	CreatorID            string `json:"creator_id,omitempty"`
	PlanID               string `json:"plan_id,omitempty"`
	PlanName             string `json:"plan_name,omitempty"`
	VideoDir             string `json:"video_dir"`
	IntervalMinutes      int    `json:"interval_minutes"`
	DownloadDelaySeconds int    `json:"download_delay_seconds"`
	Enabled              bool   `json:"enabled"`
	FullScanDone         bool   `json:"full_scan_done"`
	CreatedAt            string `json:"created_at"`
	UpdatedAt            string `json:"updated_at"`
	LastRunAt            string `json:"last_run_at,omitempty"`
	NextRunAt            string `json:"next_run_at,omitempty"`
	LastStatus           string `json:"last_status"`
	LastMessage          string `json:"last_message"`
	SeenPosts            int    `json:"seen_posts"`
	Downloaded           int    `json:"downloaded"`
}

type TaskInput struct {
	Name                 string `json:"name"`
	AlbumURL             string `json:"album_url"`
	SourceType           string `json:"source_type"`
	SourceURL            string `json:"source_url"`
	CreatorURL           string `json:"creator_url"`
	CreatorSlug          string `json:"creator_slug"`
	CreatorID            string `json:"creator_id"`
	PlanID               string `json:"plan_id"`
	PlanName             string `json:"plan_name"`
	VideoDir             string `json:"video_dir"`
	IntervalMinutes      int    `json:"interval_minutes"`
	DownloadDelaySeconds *int   `json:"download_delay_seconds"`
	Enabled              bool   `json:"enabled"`
	RunNow               bool   `json:"run_now"`
}

type SeenPost struct {
	TaskID      int64
	PostID      string
	Title       string
	PostURL     string
	PublishTime string
	Status      string
	VideoPath   string
	LastError   string
}

type Run struct {
	ID           int64  `json:"id"`
	TaskID       int64  `json:"task_id"`
	StartedAt    string `json:"started_at"`
	FinishedAt   string `json:"finished_at,omitempty"`
	Status       string `json:"status"`
	CheckedPosts int    `json:"checked_posts"`
	NewPosts     int    `json:"new_posts"`
	Downloaded   int    `json:"downloaded"`
	Skipped      int    `json:"skipped"`
	NoVideo      int    `json:"no_video"`
	Failed       int    `json:"failed"`
	Message      string `json:"message"`
}

type RunStats struct {
	CheckedPosts int `json:"checked_posts"`
	NewPosts     int `json:"new_posts"`
	Downloaded   int `json:"downloaded"`
	Skipped      int `json:"skipped"`
	NoVideo      int `json:"no_video"`
	Failed       int `json:"failed"`
}

type LogEntry struct {
	ID        int64  `json:"id"`
	TaskID    int64  `json:"task_id,omitempty"`
	TaskName  string `json:"task_name,omitempty"`
	RunID     int64  `json:"run_id,omitempty"`
	Timestamp string `json:"timestamp"`
	Level     string `json:"level"`
	Event     string `json:"event"`
	Message   string `json:"message"`
	PostTitle string `json:"post_title,omitempty"`
}

type LogPage struct {
	Items      []LogEntry `json:"items"`
	Page       int        `json:"page"`
	PageSize   int        `json:"page_size"`
	Total      int        `json:"total"`
	TotalPages int        `json:"total_pages"`
}

func ParseAlbumURL(raw string) (canonicalURL string, albumID string, err error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" {
		return "", "", fmt.Errorf("相册地址必须是有效的 HTTPS URL")
	}
	host := strings.ToLower(u.Hostname())
	if host != "ifdian.net" && host != "afdian.com" {
		return "", "", fmt.Errorf("仅支持 ifdian.net 或 afdian.com")
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) != 2 || parts[0] != "album" || !albumIDPattern.MatchString(parts[1]) {
		return "", "", fmt.Errorf("相册地址格式应为 https://ifdian.net/album/32位ID")
	}
	albumID = strings.ToLower(parts[1])
	return fmt.Sprintf("https://%s/album/%s", host, albumID), albumID, nil
}

func ParseCreatorURL(raw string) (canonicalURL string, creatorSlug string, err error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" {
		return "", "", fmt.Errorf("创作者地址必须是有效的 HTTPS URL")
	}
	host := strings.ToLower(u.Hostname())
	if host != "ifdian.net" && host != "afdian.com" {
		return "", "", fmt.Errorf("仅支持 ifdian.net 或 afdian.com")
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) != 2 || parts[0] != "a" || strings.TrimSpace(parts[1]) == "" {
		return "", "", fmt.Errorf("创作者地址格式应为 https://ifdian.net/a/创作者标识")
	}
	creatorSlug = parts[1]
	return fmt.Sprintf("https://%s/a/%s", host, creatorSlug), creatorSlug, nil
}

func ValidateTaskInput(input *TaskInput) error {
	input.Name = strings.TrimSpace(input.Name)
	if len([]rune(input.Name)) > 120 {
		return fmt.Errorf("任务名称不能超过 120 个字符")
	}
	if input.IntervalMinutes == 0 {
		input.IntervalMinutes = 60
	}
	if input.IntervalMinutes < 5 || input.IntervalMinutes > 43200 {
		return fmt.Errorf("检查周期必须在 5 到 43200 分钟之间")
	}
	if input.DownloadDelaySeconds == nil {
		defaultDelay := 5
		input.DownloadDelaySeconds = &defaultDelay
	}
	if *input.DownloadDelaySeconds < 0 || *input.DownloadDelaySeconds > 60 {
		return fmt.Errorf("视频下载间隔必须在 0 到 60 秒之间")
	}
	if input.SourceType == "" {
		input.SourceType = SourceAlbum
	}
	switch input.SourceType {
	case SourceAlbum:
		rawURL := input.SourceURL
		if strings.TrimSpace(rawURL) == "" {
			rawURL = input.AlbumURL
		}
		canonical, _, err := ParseAlbumURL(rawURL)
		if err != nil {
			return err
		}
		input.SourceURL = canonical
		input.AlbumURL = canonical
		input.CreatorURL = ""
		input.CreatorSlug = ""
		input.CreatorID = ""
		input.PlanID = ""
		input.PlanName = ""
	case SourceCreatorPlan:
		rawURL := input.SourceURL
		if strings.TrimSpace(rawURL) == "" {
			rawURL = input.CreatorURL
		}
		canonical, slug, err := ParseCreatorURL(rawURL)
		if err != nil {
			return err
		}
		input.SourceURL = canonical
		input.CreatorURL = canonical
		input.CreatorSlug = slug
		input.CreatorID = strings.ToLower(strings.TrimSpace(input.CreatorID))
		input.PlanID = strings.ToLower(strings.TrimSpace(input.PlanID))
		input.PlanName = strings.TrimSpace(input.PlanName)
		if !albumIDPattern.MatchString(input.CreatorID) || !albumIDPattern.MatchString(input.PlanID) {
			return fmt.Errorf("请先读取并选择有效的创作者档位")
		}
		if input.PlanName == "" {
			return fmt.Errorf("档位名称不能为空")
		}
		input.AlbumURL = canonical + "?plan_id=" + input.PlanID
	default:
		return fmt.Errorf("不支持的任务来源类型")
	}
	input.VideoDir = filepath.Clean(strings.TrimSpace(input.VideoDir))
	if input.VideoDir == "." || !filepath.IsAbs(input.VideoDir) {
		return fmt.Errorf("下载目录必须是绝对路径")
	}
	if input.VideoDir == string(filepath.Separator) {
		return fmt.Errorf("下载目录不能是根目录")
	}
	return nil
}

func nowText() string {
	return time.Now().UTC().Format(time.RFC3339Nano)
}
