package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"sparkstudio/backend/internal/ai"
	"sparkstudio/backend/internal/egress"
	"sparkstudio/backend/internal/models"
)

const (
	cloneSourceMaxBytes = 220 << 20
	cloneReferenceMax   = 24 << 20
	cloneMaxSeconds     = 180.0
	cloneMinShotSeconds = 0.4
	cloneMaxShots       = 36
	cloneMaxPhotoPages  = 5
)

type cloneClipRange struct {
	Start         float64
	End           float64
	ContinuesShot bool
}

type cloneVideoProbe struct {
	Duration float64
	Width    int
	Height   int
	HasAudio bool
}

type cloneAnalysisMedia struct {
	HasVideo        bool
	SourceDuration  float64
	SourceRatio     string
	Ranges          []cloneClipRange
	VideoKey        string
	FrameKeys       []string
	EvidenceKeys    [][]string
	RangeFrameRefs  [][]ai.Reference
	ProductKeys     []string
	PhotoPageCount  int
	SourceImageKeys []string
	SourceImageURLs []string
	ProductRefCount int
	SourceRefCount  int
	SampledFrames   int
	Note            string
}

func ffmpegBinary() string {
	if value := strings.TrimSpace(os.Getenv("FFMPEG_PATH")); value != "" {
		return value
	}
	return "ffmpeg"
}

func ffprobeBinary() string {
	if value := strings.TrimSpace(os.Getenv("FFPROBE_PATH")); value != "" {
		return value
	}
	return "ffprobe"
}

func ytDlpBinary() string {
	if value := strings.TrimSpace(os.Getenv("YTDLP_PATH")); value != "" {
		return value
	}
	candidates := []string{
		filepath.Join("backend", ".tools", "yt-dlp.exe"),
		filepath.Join(".tools", "yt-dlp.exe"),
	}
	for _, candidate := range candidates {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			if absolute, err := filepath.Abs(candidate); err == nil {
				return absolute
			}
			return candidate
		}
	}
	if path, err := exec.LookPath("yt-dlp.exe"); err == nil {
		return path
	}
	if path, err := exec.LookPath("yt-dlp"); err == nil {
		return path
	}
	return ""
}

func downloadCloneWithYtDlp(ctx context.Context, sourceURL, destination string) error {
	parsed, err := url.Parse(cloneDownloaderURL(sourceURL))
	if err != nil || parsed.User != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") {
		return errors.New("请输入受支持平台的公开作品链接")
	}
	host := strings.ToLower(parsed.Hostname())
	supported := false
	for _, domain := range []string{"douyin.com", "iesdouyin.com", "xiaohongshu.com", "xhslink.com", "tiktok.com"} {
		if host == domain || strings.HasSuffix(host, "."+domain) {
			supported = true
			break
		}
	}
	if !supported {
		return errors.New("请输入抖音、小红书或 TikTok 的公开作品链接")
	}
	binary := ytDlpBinary()
	if binary == "" {
		return errors.New("yt-dlp 未安装")
	}
	args := []string{
		"--ignore-config", "--no-playlist", "--max-filesize", "200M",
		"--socket-timeout", "20", "--retries", "1", "--fragment-retries", "1",
		"--no-progress", "--no-warnings", "--no-mtime",
		"--format", "best[ext=mp4]/best",
		"--output", destination,
	}
	cookies := strings.TrimSpace(os.Getenv("YTDLP_COOKIES"))
	if cookies == "" {
		candidate := filepath.Join(filepath.Dir(binary), "cookies.txt")
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			cookies = candidate
		}
	}
	if cookies != "" {
		args = append(args, "--cookies", cookies)
	}
	if browser := strings.TrimSpace(os.Getenv("YTDLP_BROWSER")); browser != "" {
		args = append(args, "--cookies-from-browser", browser)
	}
	args = append(args, "--", sourceURL)
	runCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(runCtx, binary, args...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		message := strings.TrimSpace(string(output))
		if message == "" {
			message = err.Error()
		}
		return fmt.Errorf("yt-dlp 下载失败：%s", truncateRunes(message, 220))
	}
	info, err := os.Stat(destination)
	if err != nil || info.Size() == 0 {
		return errors.New("yt-dlp 未生成有效视频")
	}
	return nil
}

var cloneDouyinShareID = regexp.MustCompile(`(?i)iesdouyin\.com/share/(?:video|note)/([0-9]{6,})`)

func cloneDownloaderURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return trimmed
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "iesdouyin.com" || strings.HasSuffix(host, ".iesdouyin.com") {
		if match := cloneDouyinShareID.FindStringSubmatch(trimmed); len(match) == 2 {
			return "https://www.douyin.com/video/" + match[1]
		}
	}
	return trimmed
}

func cloneDownloaderCandidates(raw string) []string {
	trimmed := strings.TrimSpace(raw)
	normalized := cloneDownloaderURL(trimmed)
	candidates := []string{normalized}
	for _, prefix := range []string{"https://www.iesdouyin.com/share/video/", "https://www.douyin.com/video/"} {
		if strings.HasPrefix(normalized, prefix) {
			id := strings.Trim(strings.TrimPrefix(normalized, prefix), "/")
			if id != "" {
				alternative := "https://www.douyin.com/video/" + id
				if prefix == "https://www.douyin.com/video/" {
					alternative = "https://www.iesdouyin.com/share/video/" + id + "/"
				}
				if alternative != normalized {
					candidates = append(candidates, alternative)
				}
			}
			break
		}
	}
	if trimmed != normalized && trimmed != "" {
		candidates = append(candidates, trimmed)
	}
	return candidates
}

func cloneVideoContentType(mimeType string) bool {
	mediaType := strings.ToLower(strings.TrimSpace(strings.Split(mimeType, ";")[0]))
	return strings.HasPrefix(mediaType, "video/") || mediaType == "application/octet-stream"
}

func cloneJobTempDir(jobID uint) (string, error) {
	dir := filepath.Join(os.TempDir(), "sparkstudio-clone", strconv.FormatUint(uint64(jobID), 10))
	if err := os.RemoveAll(dir); err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, nil
}

func (s *Server) downloadCloneResource(
	ctx context.Context, rawURL, referer string, limit int64,
) ([]byte, string, error) {
	if err := egress.ValidateURL(rawURL); err != nil {
		return nil, "", fmt.Errorf("素材地址无效：%w", err)
	}
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" {
		return nil, "", errors.New("素材地址无效")
	}
	if limit <= 0 {
		limit = cloneReferenceMax
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0 Safari/537.36")
	req.Header.Set("Accept", "*/*")
	if strings.TrimSpace(referer) != "" {
		req.Header.Set("Referer", referer)
	}
	client := egress.MediaClient(3 * time.Minute)
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("素材读取失败（HTTP %d）", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, "", err
	}
	if int64(len(data)) > limit {
		return nil, "", errors.New("素材超过大小限制")
	}
	mimeType := strings.Split(resp.Header.Get("Content-Type"), ";")[0]
	if mimeType == "" {
		mimeType = http.DetectContentType(data)
	}
	return data, mimeType, nil
}

func (s *Server) downloadCloneResourceToFile(ctx context.Context, rawURL, referer, destination string, limit int64) (string, error) {
	if err := egress.ValidateURL(rawURL); err != nil {
		return "", err
	}
	if limit <= 0 {
		limit = cloneReferenceMax
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0 Safari/537.36")
	req.Header.Set("Accept", "*/*")
	if strings.TrimSpace(referer) != "" {
		req.Header.Set("Referer", referer)
	}
	client := egress.MediaClient(3 * time.Minute)
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("素材读取失败（HTTP %d）", resp.StatusCode)
	}
	file, err := os.OpenFile(destination, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	var head [512]byte
	headLen, readErr := io.ReadFull(resp.Body, head[:])
	if readErr != nil && !errors.Is(readErr, io.EOF) && !errors.Is(readErr, io.ErrUnexpectedEOF) {
		_ = file.Close()
		_ = os.Remove(destination)
		return "", readErr
	}
	written := int64(0)
	if headLen > 0 {
		n, writeErr := file.Write(head[:headLen])
		if writeErr != nil {
			_ = file.Close()
			_ = os.Remove(destination)
			return "", writeErr
		}
		written += int64(n)
	}
	remaining := limit - written + 1
	if remaining > 0 && readErr == nil {
		n, copyErr := io.Copy(file, io.LimitReader(resp.Body, remaining))
		if copyErr != nil {
			_ = file.Close()
			_ = os.Remove(destination)
			return "", copyErr
		}
		written += n
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(destination)
		return "", err
	}
	if written > limit {
		_ = os.Remove(destination)
		return "", errors.New("素材超过大小限制")
	}
	mimeType := strings.Split(resp.Header.Get("Content-Type"), ";")[0]
	if mimeType == "" && headLen > 0 {
		mimeType = http.DetectContentType(head[:headLen])
	}
	return mimeType, nil
}

func (s *Server) storeCloneSourceVideoFile(ctx context.Context, jobID, ownerID uint, filePath, mimeType, ext string) (string, error) {
	file, err := os.Open(filePath)
	if err != nil {
		return "", err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	if info.Size() == 0 {
		return "", errors.New("原视频文件为空")
	}
	if ext == "" {
		ext = ".mp4"
	}
	if mimeType == "" {
		mimeType = "video/mp4"
	}
	key := newObjectKey(fmt.Sprintf("clone-sources/%d/%d", ownerID, jobID), ext)
	if err := s.putObject(ctx, key, file, info.Size(), mimeType); err != nil {
		return "", err
	}
	return key, nil
}

var ffmpegSem = make(chan struct{}, 4)

func acquireFFmpeg(ctx context.Context) (func(), error) {
	select {
	case ffmpegSem <- struct{}{}:
		return func() { <-ffmpegSem }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func probeCloneVideo(ctx context.Context, path string) (cloneVideoProbe, error) {
	probeCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, ffprobeBinary(),
		"-v", "error", "-print_format", "json", "-show_format", "-show_streams", path,
	)
	output, err := cmd.Output()
	if err != nil {
		return cloneVideoProbe{}, fmt.Errorf("无法读取视频信息：%w", err)
	}
	var parsed struct {
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
		Streams []struct {
			CodecType string `json:"codec_type"`
			Width     int    `json:"width"`
			Height    int    `json:"height"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(output, &parsed); err != nil {
		return cloneVideoProbe{}, err
	}
	duration, _ := strconv.ParseFloat(parsed.Format.Duration, 64)
	result := cloneVideoProbe{Duration: duration}
	for _, stream := range parsed.Streams {
		switch stream.CodecType {
		case "video":
			if result.Width == 0 {
				result.Width = stream.Width
				result.Height = stream.Height
			}
		case "audio":
			result.HasAudio = true
		}
	}
	if result.Duration <= 0 {
		return cloneVideoProbe{}, errors.New("视频缺少有效时长")
	}
	return result, nil
}

func trimCloneVideo(ctx context.Context, source, destination string, seconds float64) error {
	if seconds <= 0 {
		seconds = cloneMaxSeconds
	}
	release, err := acquireFFmpeg(ctx)
	if err != nil {
		return err
	}
	defer release()
	trimCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(trimCtx, ffmpegBinary(),
		"-y", "-hide_banner", "-loglevel", "error",
		"-i", source, "-t", fmt.Sprintf("%.3f", seconds), "-c", "copy", destination,
	)
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("视频截取失败：%s", strings.TrimSpace(string(output)))
	}
	return nil
}

var scenePTSRegexp = regexp.MustCompile(`pts_time:([0-9]+(?:\.[0-9]+)?)`)

func detectCloneShots(ctx context.Context, path string, duration float64) ([]cloneClipRange, error) {
	if duration <= 0 {
		return nil, errors.New("原视频时长无效")
	}
	limit := mathMin(duration, cloneMaxSeconds)
	shotCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	cuts, err := detectVideoShotCuts(shotCtx, path, limit, "select='gt(scene,0.12)',showinfo")
	if err != nil {
		return nil, err
	}
	ranges := shotRangesFromCuts(cuts, limit)
	if len(ranges) == 0 {
		return nil, errors.New("原视频过短，无法获得有效镜头")
	}
	return ranges, nil
}

func detectVideoShotCuts(ctx context.Context, path string, duration float64, filter string) ([]float64, error) {
	cmd := exec.CommandContext(ctx, ffmpegBinary(),
		"-hide_banner", "-nostats", "-protocol_whitelist", "file,pipe", "-t", fmt.Sprintf("%.6f", duration), "-i", path,
		"-map", "0:v:0", "-filter:v", filter, "-an", "-f", "null", "-",
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("FFmpeg 镜头检测失败：%w", err)
	}
	var cuts []float64
	for _, match := range scenePTSRegexp.FindAllStringSubmatch(string(output), -1) {
		if value, err := strconv.ParseFloat(match[1], 64); err == nil {
			cuts = append(cuts, value)
		}
	}
	return cuts, nil
}

func shotRangesFromCuts(cuts []float64, duration float64) []cloneClipRange {
	boundaries := []float64{0}
	for _, value := range cuts {
		if value < duration-cloneMinShotSeconds && value-boundaries[len(boundaries)-1] >= cloneMinShotSeconds {
			boundaries = append(boundaries, value)
		}
	}
	return rangesFromBoundaries(append(boundaries, duration))
}

func rangesFromBoundaries(boundaries []float64) []cloneClipRange {
	if len(boundaries) < 2 {
		return nil
	}
	sort.Float64s(boundaries)
	ranges := make([]cloneClipRange, 0, len(boundaries)-1)
	for index := 0; index < len(boundaries)-1; index++ {
		start, end := boundaries[index], boundaries[index+1]
		if end-start < 0.25 {
			continue
		}
		ranges = append(ranges, cloneClipRange{Start: start, End: end})
	}
	return ranges
}

func extractCloneFrame(ctx context.Context, videoPath string, timestamp float64, destination string) error {
	if timestamp < 0 {
		timestamp = 0
	}
	release, err := acquireFFmpeg(ctx)
	if err != nil {
		return err
	}
	defer release()
	frameCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(frameCtx, ffmpegBinary(),
		"-y", "-hide_banner", "-loglevel", "error",
		"-ss", fmt.Sprintf("%.3f", timestamp), "-i", videoPath,
		"-frames:v", "1", "-vf", "scale='min(640,iw)':-2", "-q:v", "4", destination,
	)
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("关键帧抽取失败：%s", strings.TrimSpace(string(output)))
	}
	if info, err := os.Stat(destination); err != nil || info.Size() == 0 {
		return errors.New("关键帧抽取结果为空")
	}
	return nil
}

func concatCloneVideos(ctx context.Context, clips []string, destination string) error {
	if len(clips) == 0 {
		return errors.New("没有可合成的视频片段")
	}
	if len(clips) == 1 {
		return copyCloneFile(clips[0], destination)
	}
	dir := filepath.Dir(destination)
	manifest := filepath.Join(dir, "concat.ffconcat")
	var builder strings.Builder
	builder.WriteString("ffconcat version 1.0\n")
	for _, clip := range clips {
		builder.WriteString("file '" + strings.ReplaceAll(filepath.ToSlash(clip), "'", `'\''`) + "'\n")
	}
	if err := os.WriteFile(manifest, []byte(builder.String()), 0o644); err != nil {
		return err
	}
	release, err := acquireFFmpeg(ctx)
	if err != nil {
		return err
	}
	defer release()
	copyCtx, copyCancel := context.WithTimeout(ctx, 90*time.Second)
	defer copyCancel()
	cmd := exec.CommandContext(copyCtx, ffmpegBinary(),
		"-y", "-hide_banner", "-loglevel", "error",
		"-f", "concat", "-safe", "0", "-i", manifest, "-c", "copy", destination,
	)
	if output, err := cmd.CombinedOutput(); err == nil {
		if info, statErr := os.Stat(destination); statErr == nil && info.Size() > 0 {
			return nil
		}
	} else {
		_ = output
	}
	probe, err := probeCloneVideo(ctx, clips[0])
	if err != nil {
		return err
	}
	width, height := probe.Width, probe.Height
	if width <= 0 || height <= 0 {
		width, height = 720, 1280
	}
	filter := fmt.Sprintf(
		"scale=%d:%d:force_original_aspect_ratio=decrease,pad=%d:%d:(ow-iw)/2:(oh-ih)/2,setsar=1,fps=30",
		width, height, width, height,
	)
	encodeCtx, encodeCancel := context.WithTimeout(ctx, 3*time.Minute)
	defer encodeCancel()
	cmd = exec.CommandContext(encodeCtx, ffmpegBinary(),
		"-y", "-hide_banner", "-loglevel", "error",
		"-f", "concat", "-safe", "0", "-i", manifest,
		"-vf", filter, "-c:v", "libx264", "-preset", "veryfast", "-crf", "20",
		"-pix_fmt", "yuv420p", "-movflags", "+faststart", "-c:a", "aac", "-b:a", "160k",
		destination,
	)
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("视频合成失败：%s", strings.TrimSpace(string(output)))
	}
	return nil
}

func muxCloneSourceAudio(ctx context.Context, videoPath, sourceVideoPath, destination string) (bool, error) {
	probe, err := probeCloneVideo(ctx, sourceVideoPath)
	if err != nil || !probe.HasAudio {
		return false, nil
	}
	release, err := acquireFFmpeg(ctx)
	if err != nil {
		return false, err
	}
	defer release()
	muxCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(muxCtx, ffmpegBinary(),
		"-y", "-hide_banner", "-loglevel", "error",
		"-i", videoPath, "-i", sourceVideoPath,
		"-map", "0:v:0", "-map", "1:a:0",
		"-c:v", "copy", "-c:a", "aac", "-b:a", "192k",
		"-af", "apad", "-shortest", "-movflags", "+faststart", destination,
	)
	if output, err := cmd.CombinedOutput(); err != nil {
		return false, fmt.Errorf("原片音频合成失败：%s", strings.TrimSpace(string(output)))
	}
	return true, nil
}

func copyCloneFile(source, destination string) error {
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer input.Close()
	output, err := os.Create(destination)
	if err != nil {
		return err
	}
	defer output.Close()
	if _, err := io.Copy(output, input); err != nil {
		return err
	}
	return output.Sync()
}

func (s *Server) storeCloneSourceVideo(
	ctx context.Context, jobID, ownerID uint, data []byte, mimeType, ext string,
) (string, error) {
	if len(data) == 0 {
		return "", errors.New("原视频为空")
	}
	if mimeType == "" {
		mimeType = "video/mp4"
	}
	key := newObjectKey(fmt.Sprintf("clone-sources/%d/%d", ownerID, jobID), ext)
	if err := s.putObject(ctx, key, bytes.NewReader(data), int64(len(data)), mimeType); err != nil {
		return "", err
	}
	return key, nil
}

func (s *Server) storeCloneFrame(
	ctx context.Context, jobID, ownerID uint, sceneIndex int, role string, data []byte,
) (string, error) {
	prefix := fmt.Sprintf("clone-frames/%d/%d/shot-%02d-%s", ownerID, jobID, sceneIndex, role)
	key := newObjectKey(prefix, ".jpg")
	if err := s.putObject(ctx, key, bytes.NewReader(data), int64(len(data)), "image/jpeg"); err != nil {
		return "", err
	}
	return key, nil
}

func (s *Server) storeCloneSourceImage(
	ctx context.Context, jobID, ownerID uint, index int, data []byte, mimeType string,
) (string, []byte, string, error) {
	extension := ".jpg"
	switch {
	case strings.Contains(mimeType, "png"):
		extension = ".png"
	case strings.Contains(mimeType, "webp"):
		extension = ".webp"
	}
	data, extension = normalizeStoredImage(ctx, data, mimeType, extension)
	if extension == ".jpg" {
		mimeType = "image/jpeg"
	}
	prefix := fmt.Sprintf("clone-sources/%d/%d/source-%02d", ownerID, jobID, index)
	key := newObjectKey(prefix, extension)
	if err := s.putObject(ctx, key, bytes.NewReader(data), int64(len(data)), mimeType); err != nil {
		return "", nil, "", err
	}
	return key, data, mimeType, nil
}

func (s *Server) cloneProductReferences(
	ctx context.Context, ownerID uint, productID uint, maxImages int,
) ([]ai.Reference, int, error) {
	if productID == 0 {
		return nil, 0, nil
	}
	var images []struct {
		URL  string
		Name string
	}
	err := s.DB.Table("product_images").
		Select("product_images.url, product_images.name").
		Joins("JOIN products ON products.id = product_images.product_id").
		Where("product_images.product_id = ? AND products.owner_user_id = ?", productID, ownerID).
		Order("product_images.sort_order asc, product_images.id asc").
		Scan(&images).Error
	if err != nil {
		return nil, 0, err
	}
	if maxImages < 1 {
		maxImages = 4
	}
	references := make([]ai.Reference, 0, maxImages)
	seen := make(map[[sha256.Size]byte]bool)
	for _, image := range images {
		if len(references) >= maxImages {
			break
		}
		if strings.TrimSpace(image.URL) == "" {
			continue
		}
		data := s.loadCloneProductImage(ctx, ownerID, image.URL)
		mimeType := http.DetectContentType(data)
		if !strings.HasPrefix(mimeType, "image/") {
			continue
		}
		digest := sha256.Sum256(data)
		if seen[digest] {
			continue
		}
		seen[digest] = true
		name := image.Name
		if strings.TrimSpace(name) == "" {
			name = fmt.Sprintf("商品参考图%d", len(references)+1)
		}
		ext := extensionForMIME(mimeType, "")
		key := newObjectKey(fmt.Sprintf("clone-references/%d/product", ownerID), ext)
		if err := s.putObject(ctx, key, bytes.NewReader(data), int64(len(data)), mimeType); err != nil {
			return nil, 0, fmt.Errorf("商品参考图转存失败：%w", err)
		}
		references = append(references, ai.Reference{
			Name: name, Kind: "image", Role: "product_reference", MIME: mimeType,
			URL: s.objectURL(key), Data: data, StorageKey: key,
		})
	}
	return references, len(references), nil
}

func (s *Server) loadCloneProductImage(ctx context.Context, ownerID uint, imageURL string) []byte {
	var keys []string
	if parsed, err := url.Parse(imageURL); err == nil {
		path := strings.TrimLeft(parsed.Path, "/")
		keys = []string{path, strings.TrimPrefix(path, "api/v1/media/"), strings.TrimPrefix(path, "uploads/")}
	}
	var asset models.Asset
	if err := s.DB.Where("owner_user_id = ? AND kind = ?", ownerID, "image").
		Where("(url = ? OR object_key IN ?)", imageURL, keys).First(&asset).Error; err == nil && asset.ObjectKey != "" {
		if ref, ok := s.loadCloneReferenceData(ctx, asset.ObjectKey, "", ""); ok {
			return ref.Data
		}
	}
	imageCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	data, _, _ := s.downloadCloneResource(imageCtx, imageURL, "", cloneReferenceMax)
	return data
}

var collectionImageKeyOrder = map[string]int{
	"provider_data": -5, "aweme_info": -4, "itemstruct": -3, "note": -2,
	"images": 0, "image_list": 1, "imagelist": 2, "noteimages": 3, "images_list": 4,
	"note_card": 5, "noteinfo": 6, "imagepost": 7, "image_post_info": 8,
	"photomodeimageinfo": 9, "imageurl": 10, "image_url": 11,
	"urldefault": 12, "url_default": 13, "originurl": 14, "origin_url": 15,
	"cover": 16, "info_list": 17, "info_list_2": 18, "url": 19,
}

func firstCollectedImageURL(value interface{}) string {
	switch typed := value.(type) {
	case string:
		parsed, err := url.Parse(strings.TrimSpace(typed))
		if err == nil && parsed.User == nil && parsed.Host != "" && (parsed.Scheme == "https" || parsed.Scheme == "http") {
			return parsed.String()
		}
	case []interface{}:
		for _, entry := range typed {
			if url := firstCollectedImageURL(entry); url != "" {
				return url
			}
		}
	case map[string]interface{}:
		for _, key := range []string{"imageURL", "imageUrl", "image_url", "display_image", "url_default", "urlDefault", "origin_url", "url_size_large",
			"url_pre", "url", "url_list", "urlList", "info_list", "info_list_2"} {
			if url := firstCollectedImageURL(typed[key]); url != "" {
				return url
			}
		}
	}
	return ""
}

func collectionImageURLs(rawJSON string, coverURL string) []string {
	urls := make([]string, 0, 8)
	seen := map[string]bool{}
	appendURL := func(value string) {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			return
		}
		lower := strings.ToLower(value)
		if !(strings.Contains(lower, ".jpg") || strings.Contains(lower, ".jpeg") ||
			strings.Contains(lower, ".png") || strings.Contains(lower, ".webp") ||
			strings.Contains(lower, "imageview") || strings.Contains(lower, "image/") ||
			strings.Contains(lower, "ci.xiaohongshu.com") || strings.Contains(lower, "sns-img") ||
			strings.Contains(lower, "douyinpic") || strings.Contains(lower, "p3-sign") ||
			strings.Contains(lower, "xhscdn.com") || strings.Contains(lower, "tiktokcdn") || strings.Contains(lower, "byteimg.com") ||
			strings.Contains(lower, "aliyuncs.com")) {
			return
		}
		if strings.Contains(lower, "avatar") || strings.Contains(lower, "profile") {
			return
		}
		seen[value] = true
		urls = append(urls, value)
	}
	var walk func(value interface{}, depth int)
	walk = func(value interface{}, depth int) {
		if depth > 7 || len(urls) >= 8 {
			return
		}
		switch typed := value.(type) {
		case map[string]interface{}:
			keys := make([]string, 0, len(typed))
			for key := range typed {
				keys = append(keys, key)
			}
			sort.SliceStable(keys, func(i, j int) bool {
				left, leftOK := collectionImageKeyOrder[strings.ToLower(keys[i])]
				right, rightOK := collectionImageKeyOrder[strings.ToLower(keys[j])]
				if leftOK != rightOK {
					return leftOK
				}
				if left != right {
					return left < right
				}
				return keys[i] < keys[j]
			})
			for _, key := range keys {
				item := typed[key]
				lower := strings.ToLower(key)
				switch lower {
				case "imageurl", "image_url", "urldefault", "url_default", "originurl", "origin_url":
					if text, ok := item.(string); ok {
						appendURL(text)
					}
				case "images", "image_list", "imagelist", "noteimages", "images_list":
					if items, ok := item.([]interface{}); ok {
						for _, entry := range items {
							if len(urls) >= 8 {
								return
							}
							appendURL(firstCollectedImageURL(entry))
						}
					}
				case "cover":
					appendURL(firstCollectedImageURL(item))
				case "provider_data", "aweme_info", "itemstruct", "note", "note_card", "noteinfo", "imagepost", "image_post_info", "photomodeimageinfo":
					walk(item, depth+1)
				case "url", "info_list", "info_list_2":
					if text, ok := item.(string); ok && lower == "url" {
						appendURL(text)
					} else {
						walk(item, depth+1)
					}
				}
			}
		case []interface{}:
			for _, item := range typed {
				walk(item, depth+1)
			}
		}
	}
	if strings.TrimSpace(rawJSON) != "" {
		var parsed interface{}
		if json.Unmarshal([]byte(rawJSON), &parsed) == nil {
			walk(parsed, 0)
		}
	}
	if len(urls) == 0 && strings.TrimSpace(coverURL) != "" {
		appendURL(coverURL)
	}
	return urls
}

func cloneRangeTimeLabel(start, end float64) string {
	return fmt.Sprintf("%.1f–%.1fs", start, end)
}

func normalizeCloneURL(value string) string {
	trimmed := strings.TrimSpace(value)
	if index := strings.IndexAny(trimmed, "?#"); index >= 0 {
		trimmed = trimmed[:index]
	}
	trimmed = strings.TrimRight(trimmed, "/")
	return strings.ToLower(trimmed)
}

func cloneRangesPrompt(ranges []cloneClipRange, labels []string) string {
	if len(ranges) == 0 {
		return ""
	}
	var builder strings.Builder
	builder.WriteString("原片分镜时间段（每段对应一个条目，按顺序完整覆盖）：\n")
	for index, clipped := range ranges {
		label := ""
		if index < len(labels) {
			label = "，" + labels[index]
		}
		if clipped.ContinuesShot {
			label += "，延续上一段机位与画面，无剪辑切点"
		}
		builder.WriteString(fmt.Sprintf(
			"第%d段：%.2f–%.2fs（%.2f 秒）%s\n",
			index+1, clipped.Start, clipped.End, clipped.End-clipped.Start, label,
		))
	}
	return builder.String()
}

func cloneExtensionForMIME(mimeType string) string {
	if extensions, err := mime.ExtensionsByType(strings.Split(mimeType, ";")[0]); err == nil {
		for _, extension := range extensions {
			switch strings.ToLower(extension) {
			case ".mp4", ".webm", ".mov":
				return strings.ToLower(extension)
			}
		}
	}
	return ".mp4"
}

func mathMin(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

func mathRound(value float64) float64 {
	if value < 0 {
		return float64(int(value - 0.5))
	}
	return float64(int(value + 0.5))
}
