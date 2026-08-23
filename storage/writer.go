package storage

import (
	"AfdianToMarkdown/afdian"
	"AfdianToMarkdown/config"
	"AfdianToMarkdown/utils"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	md "github.com/JohannesKaufmann/html-to-markdown"
	"github.com/carlmjohnson/requests"
	"golang.org/x/exp/slog"
)

// SavePostIfNotExist 检查文件是否存在，不存在则下载并保存文章
func SavePostIfNotExist(cfg *config.Config, filePath string, article afdian.Post, authToken string, disableComment bool, converter *md.Converter) (skipped bool, err error) {
	if cfg.MediaOnly {
		if existing, ok := findExistingVideo(cfg, article.Name); ok {
			slog.Info("视频已存在，跳过帖子", "article", article.Name, "path", existing)
			return true, nil
		}

		// 媒体专用模式：只下载音频/视频，不保存帖子内容
		_, audio, video, err := afdian.GetPostContent(cfg, article.Url, authToken, converter)
		if err != nil {
			return false, err
		}
		_, _, err = downloadMediaFile(cfg, filePath, article.Name, audio, "audio")
		if err != nil {
			return false, err
		}
		_, _, err = downloadMediaFile(cfg, filePath, article.Name, video, "video")
		if err != nil {
			return false, err
		}
		slog.Info("媒体下载完成（媒体专用模式）", "article", article.Name)
		return false, nil
	}

	_, err = os.Stat(filePath)
	fileExists := err == nil || os.IsExist(err)
	if !fileExists {
		slog.Info("Saving file:", "path", filePath)
		content, audio, video, err := afdian.GetPostContent(cfg, article.Url, authToken, converter)
		if err != nil {
			return false, err
		}
		//TODO:不支持图文混排
		picContent, err := getPictures(filePath, article)
		if err != nil {
			return false, err
		}

		audioContent := renderMedia(cfg, filePath, article.Name, audio, "audio")
		videoContent := renderMedia(cfg, filePath, article.Name, video, "video")
		mediaContent := ""
		if audioContent != "" || videoContent != "" {
			mediaContent = "### 媒体\n\n" + audioContent + videoContent
		}

		referUrl := strings.Replace(article.Url, "post", "p", 1)
		articleContent := fmt.Sprintf("## %s\n\n### Refer\n\n%s\n\n### 正文\n\n%s\n\n%s\n\n%s",
			article.Name, referUrl, content, picContent, mediaContent)

		if !disableComment {
			commentString, hotCommentString, err := afdian.GetPostComment(cfg, article.Url, authToken)
			if err != nil {
				return false, err
			}
			articleContent = fmt.Sprintf("%s\n\n%s\n\n%s", articleContent, hotCommentString, commentString)
		}

		if err := os.WriteFile(filePath, []byte(articleContent), os.ModePerm); err != nil {
			return false, err
		}
	} else {
		slog.Info("File exists:", "path", filePath)
		return true, nil
	}
	return false, nil
}

func getPictures(filePath string, article afdian.Post) (string, error) {
	if len(article.Pictures) == 0 {
		return "", nil
	}
	assetsDir := filepath.Join(filepath.Dir(filePath), utils.ImgDir)
	if err := os.MkdirAll(assetsDir, os.ModePerm); err != nil {
		return "", fmt.Errorf("create assets directory error: %v", err)
	}
	picContent := ""
	// 下载并保存图片到本地
	for i, pictureUrl := range article.Pictures {
		// 生成本地图片文件名
		ext := filepath.Ext(strings.SplitN(pictureUrl, "?", 2)[0])
		if ext == "" {
			ext = ".jpg" // 默认扩展名
		}
		localFileName := fmt.Sprintf("%s_%d%s", utils.ToSafeFilename(article.Name), i, ext)
		localFilePath := filepath.Join(assetsDir, localFileName)

		slog.Info("Downloading picture in:", "article", article.Name, "url", pictureUrl)
		// 使用requests下载图片
		err := requests.
			URL(pictureUrl).
			Header("user-agent", afdian.ChromeUserAgent).
			ToFile(localFilePath).
			Fetch(context.Background())

		if err != nil {
			slog.Error("Failed to download image:", "url", pictureUrl, "error", err)
			// 如果下载失败，使用原始URL
			picContent += fmt.Sprintf("![image](%s)\n", pictureUrl)
			continue
		}

		// 使用相对路径引用本地图片
		relPath := path.Join(utils.ImgDir, localFileName)
		picContent += fmt.Sprintf("![image](%s)\n", relPath)
	}
	return picContent, nil
}

// renderMedia 生成媒体标签：cfg.DownloadMedia 启用时尝试下载到本地，未启用或下载失败时回退到远程 URL
func renderMedia(cfg *config.Config, filePath, articleName, mediaUrl, label string) string {
	if mediaUrl == "" {
		return ""
	}

	src := mediaUrl
	if cfg.DownloadMedia {
		if local, skipped, err := downloadMediaFile(cfg, filePath, articleName, mediaUrl, label); err != nil {
			slog.Error("Failed to download media", "label", label, "url", mediaUrl, "error", err)
		} else {
			src = local
			if !skipped {
				afdian.MediaDownloadDelay()
			}
		}
	}

	return fmt.Sprintf("<%s controls src=\"%s\"></%s>\n\n", label, src, label)
}

func downloadMediaFile(cfg *config.Config, filePath, articleName, mediaUrl, label string) (local string, skipped bool, err error) {
	return downloadMediaFileContext(context.Background(), cfg, filePath, articleName, mediaUrl, label, nil)
}

// MediaProgress describes one streaming media download. TotalBytes is zero when
// the server does not provide a Content-Length header.
type MediaProgress struct {
	FilePath        string
	DownloadedBytes int64
	TotalBytes      int64
	Elapsed         time.Duration
	BytesPerSecond  float64
}

type MediaProgressFunc func(MediaProgress)

var mediaHTTPClient = &http.Client{
	Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
	},
}

func downloadMediaFileContext(ctx context.Context, cfg *config.Config, filePath, articleName, mediaUrl, label string, progress MediaProgressFunc) (local string, skipped bool, err error) {
	if mediaUrl == "" {
		return "", false, nil
	}
	if label == "video" {
		if existing, ok := findExistingVideo(cfg, articleName); ok {
			slog.Info("Video exists, skipping download", "article", articleName, "path", existing)
			return existing, true, nil
		}
	}

	assetsDir := filepath.Join(filepath.Dir(filePath), utils.ImgDir)
	if label == "video" && cfg.VideoDir != "" {
		assetsDir = cfg.VideoDir
	}
	if err := os.MkdirAll(assetsDir, os.ModePerm); err != nil {
		return "", false, fmt.Errorf("create media directory error: %v", err)
	}

	ext := filepath.Ext(strings.SplitN(mediaUrl, "?", 2)[0])
	if ext == "" {
		if label == "audio" {
			ext = ".mp3"
		} else {
			ext = ".mp4"
		}
	}
	localFileName := fmt.Sprintf("%s_%s%s", utils.ToSafeFilename(articleName), label, ext)
	localFilePath := filepath.Join(assetsDir, localFileName)
	if _, err := os.Stat(localFilePath); err == nil {
		if label == "video" {
			rememberVideo(cfg, localFilePath)
		}
		slog.Info("Media file exists, skipping download", "label", label, "article", articleName, "path", localFilePath)
		return localFilePath, true, nil
	} else if !os.IsNotExist(err) {
		return "", false, fmt.Errorf("stat media file: %w", err)
	}

	slog.Info("Downloading media", "label", label, "article", articleName, "url", mediaUrl)
	if err := streamMediaFile(ctx, mediaUrl, localFilePath, progress); err != nil {
		return "", false, err
	}
	if label == "video" {
		rememberVideo(cfg, localFilePath)
	}

	if label == "video" && cfg.VideoDir != "" {
		return localFilePath, false, nil
	}
	return path.Join(utils.ImgDir, localFileName), false, nil
}

func streamMediaFile(ctx context.Context, mediaURL, localFilePath string, progress MediaProgressFunc) (err error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, mediaURL, nil)
	if err != nil {
		return err
	}
	request.Header.Set("user-agent", afdian.ChromeUserAgent)
	response, err := mediaHTTPClient.Do(request)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		_, _ = io.CopyN(io.Discard, response.Body, 4096)
		return fmt.Errorf("download media: unexpected HTTP status %s", response.Status)
	}

	partPath := localFilePath + ".part"
	file, err := os.OpenFile(partPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	completed := false
	defer func() {
		_ = file.Close()
		if !completed {
			_ = os.Remove(partPath)
		}
	}()

	started := time.Now()
	lastUpdate := started.Add(-time.Second)
	var downloaded int64
	report := func(force bool) {
		if progress == nil {
			return
		}
		now := time.Now()
		if !force && now.Sub(lastUpdate) < 250*time.Millisecond {
			return
		}
		elapsed := now.Sub(started)
		speed := float64(0)
		if elapsed > 0 {
			speed = float64(downloaded) / elapsed.Seconds()
		}
		progress(MediaProgress{FilePath: localFilePath, DownloadedBytes: downloaded,
			TotalBytes: max(response.ContentLength, 0), Elapsed: elapsed, BytesPerSecond: speed})
		lastUpdate = now
	}
	report(true)
	buffer := make([]byte, 1024*1024)
	for {
		readCount, readErr := response.Body.Read(buffer)
		if readCount > 0 {
			written, writeErr := file.Write(buffer[:readCount])
			downloaded += int64(written)
			report(false)
			if writeErr != nil {
				return writeErr
			}
			if written != readCount {
				return io.ErrShortWrite
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return readErr
		}
	}
	report(true)
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Rename(partPath, localFilePath); err != nil {
		return err
	}
	completed = true
	return nil
}

var videoExtensions = map[string]struct{}{
	".3gp": {}, ".avi": {}, ".flv": {}, ".m2ts": {}, ".m4v": {}, ".mkv": {},
	".mov": {}, ".mp4": {}, ".mpeg": {}, ".mpg": {}, ".mts": {}, ".ts": {}, ".webm": {}, ".wmv": {},
}

// ScanExistingVideos 递归扫描目录并建立大小写不敏感的视频标题索引。
func ScanExistingVideos(videoDir string) (map[string]string, error) {
	if err := os.MkdirAll(videoDir, 0o755); err != nil {
		return nil, err
	}
	videos := make(map[string]string)
	err := filepath.WalkDir(videoDir, func(filePath string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(entry.Name()))
		if _, ok := videoExtensions[ext]; !ok {
			return nil
		}
		rememberVideoIn(videos, filePath)
		return nil
	})
	return videos, err
}

// EnsureVideoDirectoryWritable verifies the exact operations required by the
// atomic downloader: create, close, rename, and remove a file in videoDir.
// Some NAS mounts expose ACL metadata that is not actually enforced, so a
// mode-bit inspection alone is not a reliable preflight.
func EnsureVideoDirectoryWritable(videoDir string) error {
	if strings.TrimSpace(videoDir) == "" {
		return errors.New("video directory is empty")
	}
	if err := os.MkdirAll(videoDir, 0o755); err != nil {
		return fmt.Errorf("create video directory: %w", err)
	}

	probe, err := os.CreateTemp(videoDir, ".afdian-write-probe-*")
	if err != nil {
		return fmt.Errorf("create file in video directory: %w", err)
	}
	probePath := probe.Name()
	cleanupPath := probePath
	defer func() { _ = os.Remove(cleanupPath) }()
	if err := probe.Close(); err != nil {
		return fmt.Errorf("close file in video directory: %w", err)
	}

	renamedPath := probePath + ".renamed"
	if err := os.Rename(probePath, renamedPath); err != nil {
		return fmt.Errorf("rename file in video directory: %w", err)
	}
	cleanupPath = renamedPath
	if err := os.Remove(renamedPath); err != nil {
		return fmt.Errorf("remove file in video directory: %w", err)
	}
	cleanupPath = ""
	return nil
}

func articleKey(name string) string {
	return strings.ToLower(strings.TrimSpace(utils.ToSafeFilename(name)))
}

func rememberVideoIn(index map[string]string, filePath string) {
	if index == nil {
		return
	}
	name := filepath.Base(filePath)
	key := articleKey(strings.TrimSuffix(name, filepath.Ext(name)))
	if strings.HasSuffix(key, "_video") {
		key = strings.TrimSuffix(key, "_video")
	}
	index[key] = filePath
}

func rememberVideo(cfg *config.Config, filePath string) {
	if cfg.ExistingVideos == nil {
		cfg.ExistingVideos = make(map[string]string)
	}
	rememberVideoIn(cfg.ExistingVideos, filePath)
}

func findExistingVideo(cfg *config.Config, articleName string) (string, bool) {
	if cfg == nil || len(cfg.ExistingVideos) == 0 {
		return "", false
	}
	key := articleKey(articleName)
	existing, ok := cfg.ExistingVideos[key]
	return existing, ok
}

// FindExistingVideo 按当前文件名归一化规则查找已有视频。
func FindExistingVideo(cfg *config.Config, articleName string) (string, bool) {
	return findExistingVideo(cfg, articleName)
}

// DownloadVideoIfMissing 下载单个视频；已有同标题视频时返回 skipped=true。
func DownloadVideoIfMissing(cfg *config.Config, filePath, articleName, videoURL string) (local string, skipped bool, err error) {
	return downloadMediaFile(cfg, filePath, articleName, videoURL, "video")
}

// DownloadVideoIfMissingContext 下载单个视频，并允许取消进行中的 HTTP 请求。
func DownloadVideoIfMissingContext(ctx context.Context, cfg *config.Config, filePath, articleName, videoURL string) (local string, skipped bool, err error) {
	return downloadMediaFileContext(ctx, cfg, filePath, articleName, videoURL, "video", nil)
}

// DownloadVideoIfMissingWithProgress streams a video to an atomic .part file
// and reports progress while still supporting immediate cancellation.
func DownloadVideoIfMissingWithProgress(ctx context.Context, cfg *config.Config, filePath, articleName, videoURL string, progress MediaProgressFunc) (local string, skipped bool, err error) {
	return downloadMediaFileContext(ctx, cfg, filePath, articleName, videoURL, "video", progress)
}
