package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"sparkstudio/backend/internal/ai"
	"sparkstudio/backend/internal/models"
	"sparkstudio/backend/internal/tikhub"
)

func (s *Server) snapshotClonePhotoAssets(ctx context.Context, job models.StudioJob, ids []uint) ([]ai.Reference, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var assets []models.Asset
	if err := s.DB.Where("owner_user_id = ? AND kind = ? AND id IN ?", job.OwnerUserID, "image", ids).Find(&assets).Error; err != nil {
		return nil, err
	}
	byID := make(map[uint]models.Asset, len(assets))
	for _, asset := range assets {
		byID[asset.ID] = asset
	}
	references := make([]ai.Reference, 0, len(ids))
	for _, id := range ids {
		asset, exists := byID[id]
		if !exists {
			return nil, errors.New("选择的图片素材已不存在，请重新选择")
		}
		ref, ok := s.loadCloneReferenceData(ctx, asset.ObjectKey, asset.Name, "product_reference")
		if !ok {
			return nil, fmt.Errorf("无法读取素材「%s」，请重新选择", asset.Name)
		}
		key := newObjectKey(fmt.Sprintf("clone-references/%d/%d/target", job.OwnerUserID, job.ID), extensionForMIME(ref.MIME, ""))
		if err := s.putObject(ctx, key, bytes.NewReader(ref.Data), int64(len(ref.Data)), ref.MIME); err != nil {
			return nil, err
		}
		ref.StorageKey = key
		ref.URL = s.objectURL(key)
		references = append(references, ref)
	}
	return references, nil
}

func (s *Server) findCloneCollectionItem(ownerID uint, sourceURL string) *models.CollectionItem {
	target := normalizeCloneURL(sourceURL)
	if target == "" {
		return nil
	}
	var exact models.CollectionItem
	if err := s.DB.Where("owner_user_id = ? AND url = ?", ownerID, sourceURL).
		Order("id desc").First(&exact).Error; err == nil {
		return &exact
	}
	var candidates []models.CollectionItem
	if err := s.DB.Where("owner_user_id = ?", ownerID).Order("id desc").Limit(80).Find(&candidates).Error; err != nil {
		return nil
	}
	for index := range candidates {
		item := &candidates[index]
		itemURL := normalizeCloneURL(item.URL)
		if itemURL == "" {
			continue
		}
		if itemURL == target || strings.Contains(target, itemURL) || strings.Contains(itemURL, target) {
			return item
		}
		if item.ExternalID != "" && strings.Contains(sourceURL, item.ExternalID) {
			return item
		}
	}
	return nil
}

func (s *Server) cloneSourceNote(ctx context.Context, ownerID uint, sourceURL string) (*models.CollectionItem, error) {
	if item := s.findCloneCollectionItem(ownerID, sourceURL); item != nil {
		return item, nil
	}
	if strings.TrimSpace(sourceURL) == "" {
		return nil, nil
	}
	noteID := tikhub.XiaohongshuNoteID(sourceURL)
	if noteID == "" {
		return nil, nil
	}
	var tk models.TikhubConfig
	if err := s.DB.First(&tk).Error; err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("读取 TikHub 配置失败：%w", err)
		}
		return nil, errors.New("这条原帖不在个人采集库中，请先采集该笔记或启用 TikHub 通道后再复刻")
	}
	if !tk.Enabled {
		return nil, errors.New("这条原帖不在个人采集库中，请先采集该笔记或启用 TikHub 通道后再复刻")
	}
	client, err := tikhub.New(tikhub.Config{
		BaseURL: tk.BaseURL, APIKey: decryptSecret(tk.APIKey), ProxyURL: tk.ProxyURL,
	})
	if err != nil {
		return nil, err
	}
	noteCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	note, err := client.XiaohongshuNote(noteCtx, noteID, sourceURL)
	if err != nil {
		return nil, fmt.Errorf("读取原帖失败：%w", err)
	}
	raw, _ := json.Marshal(note.Raw)
	if len(raw) > 4<<20 {
		raw = []byte(`{"truncated":true}`)
	}
	metrics, _ := json.Marshal(note.Metrics)
	return &models.CollectionItem{
		OwnerUserID: ownerID, Platform: "xiaohongshu", ExternalID: note.ExternalID,
		Title: note.Title, Description: note.Description, Author: note.Author,
		URL: firstNonEmptyText(note.URL, sourceURL), CoverURL: note.CoverURL,
		MediaURL: note.MediaURL, ContentType: note.ContentType, Duration: note.Duration,
		PublishedAt: note.PublishedAt, Heat: note.Heat,
		MetricsJSON: string(metrics), RawJSON: string(raw),
	}, nil
}

func clonePhotoSourceError(imageURLCount int) error {
	if imageURLCount == 0 {
		return errors.New("没有读到原帖图片，无法按原帖复刻。请先在采集页采集这条笔记，或改用不带原链接的图文创作")
	}
	return errors.New("原帖图片全部下载失败，无法按原帖复刻。请稍后重试或先采集这条笔记")
}

const cloneStoryboardTargetSeconds = 5.0

func splitCloneStoryboardRanges(shots []cloneClipRange) []cloneClipRange {
	counts := make([]int, len(shots))
	for index := range counts {
		counts[index] = 1
	}
	total := len(shots)
	for total < cloneMaxShots {
		longestIndex, longestSeconds := -1, cloneStoryboardTargetSeconds
		for index, shot := range shots {
			seconds := (shot.End - shot.Start) / float64(counts[index])
			if seconds > longestSeconds {
				longestIndex, longestSeconds = index, seconds
			}
		}
		if longestIndex == -1 {
			break
		}
		counts[longestIndex]++
		total++
	}

	ranges := make([]cloneClipRange, 0, total)
	for index, shot := range shots {
		start := shot.Start
		for part := 1; part <= counts[index]; part++ {
			end := shot.End
			if part < counts[index] {
				end = shot.Start + (shot.End-shot.Start)*float64(part)/float64(counts[index])
			}
			ranges = append(ranges, cloneClipRange{Start: start, End: end, ContinuesShot: part > 1})
			start = end
		}
	}
	return ranges
}

func cloneEvidencePositions(ranges []cloneClipRange) [][]float64 {
	positions := make([][]float64, len(ranges))
	if len(ranges) == 0 {
		return positions
	}
	for index, clip := range ranges {
		positions[index] = []float64{clip.Start + (clip.End-clip.Start)*0.5}
	}

	// Keep at least one frame per segment. Use the remaining budget for a
	// second frame on the longest segments so short clips stay cheap.
	budget := max(24, len(ranges))
	remaining := budget - len(ranges)
	if remaining <= 0 {
		return positions
	}
	order := make([]int, len(ranges))
	for index := range order {
		order[index] = index
	}
	sort.SliceStable(order, func(i, j int) bool {
		a, b := ranges[order[i]], ranges[order[j]]
		return a.End-a.Start > b.End-b.Start
	})
	for _, index := range order {
		if remaining == 0 {
			break
		}
		clip := ranges[index]
		if clip.End-clip.Start < 1.2 {
			continue
		}
		positions[index] = []float64{
			clip.Start + (clip.End-clip.Start)*0.18,
			clip.Start + (clip.End-clip.Start)*0.82,
		}
		remaining--
	}
	return positions
}

func (s *Server) extractCloneEvidenceFrames(
	ctx context.Context, job models.StudioJob, sourcePath, tempDir string,
	ranges []cloneClipRange, firstReference int,
) ([]string, [][]string, [][]ai.Reference, []ai.Reference, []string, error) {
	positions := cloneEvidencePositions(ranges)
	frameKeys := make([]string, len(ranges))
	evidenceKeys := make([][]string, len(ranges))
	rangeRefs := make([][]ai.Reference, len(ranges))
	for index := range ranges {
		evidenceKeys[index] = make([]string, len(positions[index]))
		rangeRefs[index] = make([]ai.Reference, len(positions[index]))
	}

	type frameSample struct {
		rangeIndex int
		frameIndex int
		timestamp  float64
	}
	samples := make([]frameSample, 0, len(ranges)*2)
	for index, timestamps := range positions {
		for frameIndex, timestamp := range timestamps {
			samples = append(samples, frameSample{rangeIndex: index, frameIndex: frameIndex, timestamp: timestamp})
		}
	}
	if len(samples) == 0 {
		return frameKeys, evidenceKeys, rangeRefs, nil, nil, nil
	}

	workCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	workers := min(4, len(samples))
	sem := make(chan struct{}, workers)
	var wait sync.WaitGroup
	var errOnce sync.Once
	var firstErr error
	var failedRange int
	fail := func(rangeIndex int, err error) {
		errOnce.Do(func() {
			firstErr = err
			failedRange = rangeIndex
			cancel()
		})
	}
	for _, sample := range samples {
		wait.Add(1)
		go func(sample frameSample) {
			defer wait.Done()
			select {
			case sem <- struct{}{}:
			case <-workCtx.Done():
				return
			}
			defer func() { <-sem }()
			framePath := filepath.Join(tempDir, fmt.Sprintf("evidence-%02d-%02d.jpg", sample.rangeIndex+1, sample.frameIndex+1))
			if err := extractCloneFrame(workCtx, sourcePath, sample.timestamp, framePath); err != nil {
				fail(sample.rangeIndex, err)
				return
			}
			data, err := os.ReadFile(framePath)
			if err != nil {
				fail(sample.rangeIndex, err)
				return
			}
			key, err := s.storeCloneFrame(workCtx, job.ID, job.OwnerUserID, sample.rangeIndex+1, fmt.Sprintf("evidence-%d", sample.frameIndex+1), data)
			if err != nil {
				fail(sample.rangeIndex, err)
				return
			}
			evidenceKeys[sample.rangeIndex][sample.frameIndex] = key
			rangeRefs[sample.rangeIndex][sample.frameIndex] = ai.Reference{
				Kind: "image", MIME: "image/jpeg", Data: data,
			}
		}(sample)
	}
	wait.Wait()
	if firstErr != nil {
		return nil, nil, nil, nil, nil, fmt.Errorf("原片第 %d 段抽帧失败：%w", failedRange+1, firstErr)
	}

	flat := make([]ai.Reference, 0, len(samples))
	labels := make([]string, 0, len(ranges))
	cursor := firstReference
	for index := range ranges {
		for frameIndex, key := range evidenceKeys[index] {
			if key == "" {
				return nil, nil, nil, nil, nil, fmt.Errorf("原片第 %d 段缺少关键帧", index+1)
			}
			flat = append(flat, rangeRefs[index][frameIndex])
		}
		if len(evidenceKeys[index]) > 0 {
			frameKeys[index] = evidenceKeys[index][0]
		}
		switch len(evidenceKeys[index]) {
		case 0:
			labels = append(labels, "")
		case 1:
			labels = append(labels, fmt.Sprintf("参考图 %d", cursor))
		default:
			labels = append(labels, fmt.Sprintf("参考图 %d–%d（段内按时间顺序排列）", cursor, cursor+len(evidenceKeys[index])-1))
		}
		cursor += len(evidenceKeys[index])
	}
	return frameKeys, evidenceKeys, rangeRefs, flat, labels, nil
}

func (s *Server) resolveCloneAnalysis(
	ctx context.Context, job models.StudioJob, req *cloneAnalyzeReq,
) (cloneAnalysisMedia, []ai.Reference, []string, error) {
	media := cloneAnalysisMedia{}
	references := make([]ai.Reference, 0, 12)

	if req.ProductID > 0 {
		var product models.Product
		if err := s.DB.Where("id = ? AND owner_user_id = ?", req.ProductID, job.OwnerUserID).
			First(&product).Error; err == nil {
			req.Product = product.Name
			if strings.TrimSpace(product.Description) != "" {
				req.Product += "：" + product.Description
			}
		}
	}
	productLimit := 4
	if req.Mode == "photo" {
		productLimit = 2
	}
	productRefs, _, err := s.cloneProductReferences(ctx, job.OwnerUserID, req.ProductID, productLimit)
	if err != nil {
		return media, nil, nil, err
	}
	if req.Mode == "photo" {
		assetRefs, err := s.snapshotClonePhotoAssets(ctx, job, req.PhotoAssetIDs)
		if err != nil {
			return media, nil, nil, err
		}
		if req.ProductID == 0 {
			names := make([]string, 0, len(assetRefs))
			for _, ref := range assetRefs {
				names = append(names, ref.Name)
			}
			req.Product = truncateRunes(strings.Join(names, "、"), 300)
		}
		productRefs = mergeCloneReferences(productRefs, assetRefs, productLimit+len(assetRefs))
	}
	productCount := len(productRefs)
	media.ProductRefCount = productCount
	for _, reference := range productRefs {
		media.ProductKeys = append(media.ProductKeys, reference.StorageKey)
	}

	item, err := s.cloneSourceNote(ctx, job.OwnerUserID, req.SourceURL)
	if err != nil {
		return media, nil, nil, err
	}
	if item != nil {
		if strings.TrimSpace(req.Title) == "" {
			req.Title = item.Title
		}
		if strings.TrimSpace(req.Summary) == "" {
			req.Summary = item.Description
		}
	}

	referer := "https://www.douyin.com/"
	if req.Platform == "xiaohongshu" {
		referer = "https://www.xiaohongshu.com/"
	} else if req.Platform == "tiktok" {
		referer = "https://www.tiktok.com/"
	}

	var rangeLabels []string
	if req.Mode == "photo" {
		imageURLs := []string{}
		if item != nil {
			if item.ContentType == "video" {
				return media, nil, nil, errors.New("这个原帖是视频，请切换到视频复刻")
			}
			imageURLs = collectionImageURLs(item.RawJSON, item.CoverURL)
			if len(imageURLs) == 0 && strings.TrimSpace(item.CoverURL) != "" {
				imageURLs = []string{item.CoverURL}
			}
		}
		for index, imageURL := range imageURLs {
			if len(media.SourceImageKeys) >= 4 {
				break
			}
			imageCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			data, mimeType, err := s.downloadCloneResource(imageCtx, imageURL, referer, cloneReferenceMax)
			cancel()
			if err != nil || len(data) == 0 {
				continue
			}
			if !strings.HasPrefix(mimeType, "image/") {
				continue
			}
			key, err := s.storeCloneSourceImage(ctx, job.ID, job.OwnerUserID, index+1, data, mimeType)
			if err != nil {
				return media, nil, nil, err
			}
			if browserUnsafeImage(mimeType, "") {
				if converted, convErr := transcodeImageToJPEG(ctx, data); convErr == nil && len(converted) > 0 {
					data, mimeType = converted, "image/jpeg"
				}
			}
			media.SourceImageKeys = append(media.SourceImageKeys, key)
			media.SourceImageURLs = append(media.SourceImageURLs, s.objectURL(key))
			references = append(references, ai.Reference{
				Name: fmt.Sprintf("原帖图片%d", index+1), Kind: "image",
				Role: "composition_reference", MIME: mimeType, Data: data,
			})
		}
		media.SourceRefCount = len(media.SourceImageKeys)
		media.PhotoPageCount = clonePhotoPageCount(max(len(imageURLs), productCount))
		if req.ImageCount > 0 {
			media.PhotoPageCount = req.ImageCount
		}
		if strings.TrimSpace(req.SourceURL) != "" && media.SourceRefCount == 0 {
			return media, nil, nil, clonePhotoSourceError(len(imageURLs))
		}
		if media.SourceRefCount == 0 && productCount == 0 && !hasCloneReferenceText(req.Title, req.Summary, req.ReferenceText) {
			return media, nil, nil, errors.New("未取得原帖图片、有效文案或目标参考图，请补充参考文案或图片素材")
		}
		references = append(references, productRefs...)
		switch {
		case media.SourceRefCount > 0 && productCount > 0:
			media.Note = fmt.Sprintf(
				"已读取原帖 %d 张图片作为构图、光影和页面节奏参考，并读取目标商品 %d 张图片作为商品身份参考。",
				media.SourceRefCount, productCount,
			)
		case media.SourceRefCount > 0:
			media.Note = fmt.Sprintf("已读取原帖 %d 张图片；未提供目标商品图片，按商品资料规划主体。", media.SourceRefCount)
		case productCount > 0:
			media.Note = "未提供原帖链接；已读取目标商品图片，按补充文案和商品资料规划，不代表任何原帖结构。"
		default:
			media.Note = "未提供原帖链接或原图；本次仅按补充文案与商品资料规划，不代表任何原帖结构。"
		}
		return media, references, rangeLabels, nil
	}

	tempDir, err := cloneJobTempDir(job.ID)
	if err != nil {
		return media, nil, nil, err
	}
	defer os.RemoveAll(tempDir)
	sourcePath := filepath.Join(tempDir, "source.mp4")
	probe, mimeType, err := s.obtainCloneVideo(ctx, job.OwnerUserID, req, item, referer, sourcePath)
	if err != nil {
		return media, nil, nil, err
	}
	if probe.Duration > cloneMaxSeconds {
		if err := trimCloneVideo(ctx, sourcePath, filepath.Join(tempDir, "trimmed.mp4"), cloneMaxSeconds-0.5); err != nil {
			return media, nil, nil, err
		}
		sourcePath = filepath.Join(tempDir, "trimmed.mp4")
		mimeType = "video/mp4"
		probe, err = probeCloneVideo(ctx, sourcePath)
		if err != nil {
			return media, nil, nil, err
		}
	}
	shots, err := detectCloneShots(ctx, sourcePath, probe.Duration)
	if err != nil {
		return media, nil, nil, err
	}
	limitedByShots := len(shots) > cloneMaxShots
	shots = shots[:min(len(shots), cloneMaxShots)]
	media.Ranges = splitCloneStoryboardRanges(shots)
	media.SourceDuration = media.Ranges[len(media.Ranges)-1].End
	media.SourceRatio = nearestCloneVideoRatio(probe.Width, probe.Height)
	frameKeys, evidenceKeys, rangeRefs, evidenceReferences, labels, err := s.extractCloneEvidenceFrames(
		ctx, job, sourcePath, tempDir, media.Ranges, len(references)+1,
	)
	if err != nil {
		return media, nil, nil, err
	}
	media.FrameKeys = frameKeys
	media.EvidenceKeys = evidenceKeys
	media.RangeFrameRefs = rangeRefs
	references = append(references, evidenceReferences...)
	rangeLabels = labels
	videoData, err := os.ReadFile(sourcePath)
	if err != nil {
		return media, nil, nil, err
	}
	media.VideoKey, err = s.storeCloneSourceVideo(ctx, job.ID, job.OwnerUserID, videoData, mimeType, cloneExtensionForMIME(mimeType))
	if err != nil {
		return media, nil, nil, err
	}
	media.HasVideo = true
	media.SampledFrames = len(references)
	media.Note = fmt.Sprintf("已分析原片前 %.2f 秒，检测到 %d 个镜头，拆为 %d 段分镜，提取 %d 张动作证据帧。",
		media.SourceDuration, len(shots), len(media.Ranges), media.SampledFrames)
	if limitedByShots {
		media.Note += "原片超过 36 镜，本次分析保留开头 36 镜。"
	}
	return media, references, rangeLabels, nil
}

func (s *Server) obtainCloneVideo(ctx context.Context, ownerID uint, req *cloneAnalyzeReq, item *models.CollectionItem, referer, destination string) (cloneVideoProbe, string, error) {
	if req.AssetID > 0 {
		var asset models.Asset
		if err := s.DB.Where("id = ? AND owner_user_id = ? AND kind = ?", req.AssetID, ownerID, "video").First(&asset).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return cloneVideoProbe{}, "", errors.New("原视频资产不存在，请重新上传")
			}
			return cloneVideoProbe{}, "", fmt.Errorf("读取原视频资产失败：%w", err)
		}
		if asset.ObjectKey == "" {
			return cloneVideoProbe{}, "", errors.New("原视频资产不存在，请重新上传")
		}
		if err := s.copyObjectToFile(ctx, asset.ObjectKey, destination); err != nil {
			return cloneVideoProbe{}, "", fmt.Errorf("读取已上传原视频失败：%w", err)
		}
		probe, err := probeCloneVideo(ctx, destination)
		return probe, firstNonEmptyText(asset.MimeType, "video/mp4"), err
	}
	pageURL := req.SourceURL
	var attempts []string
	if item != nil {
		if item.ContentType == "image" {
			return cloneVideoProbe{}, "", errors.New("这个原帖是图文，请切换到图文复刻")
		}
		pageURL = firstNonEmptyText(item.URL, pageURL)
		if item.MediaURL != "" {
			downloadCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
			data, mimeType, err := s.downloadCloneResource(downloadCtx, item.MediaURL, referer, cloneSourceMaxBytes)
			cancel()
			switch {
			case err != nil:
				attempts = append(attempts, "采集直链："+err.Error())
			case !cloneVideoContentType(mimeType):
				attempts = append(attempts, "采集直链未返回视频文件")
			default:
				if err := os.WriteFile(destination, data, 0o600); err != nil {
					return cloneVideoProbe{}, "", err
				}
				if probe, probeErr := probeCloneVideo(ctx, destination); probeErr == nil {
					return probe, firstNonEmptyText(mimeType, "video/mp4"), nil
				}
				_ = os.Remove(destination)
				attempts = append(attempts, "采集直链视频无法解析")
			}
		}
	}
	for _, candidate := range cloneDownloaderCandidates(pageURL) {
		err := downloadCloneWithYtDlp(ctx, candidate, destination)
		if err == nil {
			if probe, probeErr := probeCloneVideo(ctx, destination); probeErr == nil {
				return probe, "video/mp4", nil
			}
			_ = os.Remove(destination)
			attempts = append(attempts, "yt-dlp 未生成有效视频")
			continue
		}
		attempts = append(attempts, err.Error())
	}
	platform := ""
	if item != nil {
		platform = item.Platform
	}
	if platform == "" {
		platform = req.Platform
	}
	if platform == "douyin" {
		probe, mimeType, refreshErr := s.refreshCloneDouyinVideo(ctx, pageURL, destination)
		if refreshErr == nil {
			return probe, mimeType, nil
		}
		attempts = append(attempts, refreshErr.Error())
	}
	return cloneVideoProbe{}, "", fmt.Errorf("无法取得真实原视频，请刷新采集记录或上传原片：%s", strings.Join(attempts, "；"))
}

func (s *Server) refreshCloneDouyinVideo(ctx context.Context, pageURL, destination string) (cloneVideoProbe, string, error) {
	var tk models.TikhubConfig
	if err := s.DB.First(&tk).Error; err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return cloneVideoProbe{}, "", fmt.Errorf("读取 TikHub 配置失败：%w", err)
		}
		return cloneVideoProbe{}, "", errors.New("TikHub 直链刷新未启用")
	}
	if !tk.Enabled {
		return cloneVideoProbe{}, "", errors.New("TikHub 直链刷新未启用")
	}
	client, err := tikhub.New(tikhub.Config{
		BaseURL: tk.BaseURL, APIKey: decryptSecret(tk.APIKey), ProxyURL: tk.ProxyURL,
	})
	if err != nil {
		return cloneVideoProbe{}, "", err
	}
	refreshCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	video, err := client.DouyinVideo(refreshCtx, tikhub.DouyinVideoID(pageURL), pageURL)
	if err != nil {
		return cloneVideoProbe{}, "", fmt.Errorf("TikHub 直链刷新失败：%w", err)
	}
	downloadCtx, downloadCancel := context.WithTimeout(ctx, 90*time.Second)
	defer downloadCancel()
	data, mimeType, err := s.downloadCloneResource(downloadCtx, video.MediaURL, "https://www.douyin.com/", cloneSourceMaxBytes)
	if err != nil {
		return cloneVideoProbe{}, "", fmt.Errorf("刷新直链下载失败：%w", err)
	}
	if !cloneVideoContentType(mimeType) {
		return cloneVideoProbe{}, "", errors.New("刷新直链未返回视频文件")
	}
	if err := os.WriteFile(destination, data, 0o600); err != nil {
		return cloneVideoProbe{}, "", err
	}
	probe, err := probeCloneVideo(ctx, destination)
	if err != nil {
		_ = os.Remove(destination)
		return cloneVideoProbe{}, "", err
	}
	return probe, firstNonEmptyText(mimeType, "video/mp4"), nil
}

func mapCloneResultToRanges(result cloneAnalyzeResult, media cloneAnalysisMedia) cloneAnalyzeResult {
	if !media.HasVideo || len(media.Ranges) == 0 {
		return result
	}
	for index, clipped := range media.Ranges {
		scene := &result.Scenes[index]
		scene.Start = clipped.Start
		scene.End = clipped.End
		scene.Time = cloneRangeTimeLabel(clipped.Start, clipped.End)
		scene.ContinuesShot = clipped.ContinuesShot
		if index < len(media.FrameKeys) {
			scene.SourceFrameKey = media.FrameKeys[index]
		}
	}
	return result
}

const (
	cloneAnalysisBatchSize    = 6
	cloneAnalysisBatchWorkers = 2
	cloneAnalysisMaxTokens    = 6144
)

func cloneAnalysisBatches(total, size int) [][2]int {
	if total <= 0 || size <= 0 {
		return nil
	}
	batches := make([][2]int, 0, (total+size-1)/size)
	for start := 0; start < total; start += size {
		batches = append(batches, [2]int{start, min(start+size, total)})
	}
	return batches
}

func mergeCloneBatchResults(results []cloneAnalyzeResult) cloneAnalyzeResult {
	if len(results) == 0 {
		return cloneAnalyzeResult{}
	}
	merged := cloneAnalyzeResult{Platform: results[0].Platform, Mode: results[0].Mode}
	summaries := make([]string, 0, len(results))
	seenSummary := map[string]bool{}
	for _, result := range results {
		if strings.TrimSpace(merged.Title) == "" {
			merged.Title = strings.TrimSpace(result.Title)
		}
		if summary := strings.TrimSpace(result.Summary); summary != "" && !seenSummary[summary] {
			seenSummary[summary] = true
			summaries = append(summaries, summary)
		}
		merged.Scenes = append(merged.Scenes, result.Scenes...)
		merged.Copywriting = appendUniqueStrings(merged.Copywriting, result.Copywriting)
	}
	if merged.Title == "" {
		merged.Title = "复刻方案"
	}
	for index := range merged.Scenes {
		merged.Scenes[index].Index = index + 1
	}
	merged.Summary = truncateRunes(strings.Join(summaries, "；"), 600)
	if merged.Copywriting == nil {
		merged.Copywriting = []string{}
	}
	return merged
}

func (s *Server) analyzeCloneVideoInBatches(
	ctx context.Context, provider ai.Provider, req *cloneAnalyzeReq, media cloneAnalysisMedia,
) (cloneAnalyzeResult, error) {
	batches := cloneAnalysisBatches(len(media.Ranges), cloneAnalysisBatchSize)
	if len(batches) == 0 {
		return cloneAnalyzeResult{}, errors.New("原视频没有可分析的分镜")
	}
	batchCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	sem := make(chan struct{}, cloneAnalysisBatchWorkers)
	results := make([]cloneAnalyzeResult, len(batches))
	var wait sync.WaitGroup
	var errOnce sync.Once
	var firstErr error
	for batchIndex, batch := range batches {
		start, end := batch[0], batch[1]
		wait.Add(1)
		go func(batchIndex, start, end int) {
			defer wait.Done()
			select {
			case sem <- struct{}{}:
			case <-batchCtx.Done():
				return
			}
			defer func() { <-sem }()

			references := make([]ai.Reference, 0, (end-start)*2)
			labels := make([]string, 0, end-start)
			cursor := 1
			for index := start; index < end; index++ {
				frames := media.RangeFrameRefs[index]
				references = append(references, frames...)
				switch len(frames) {
				case 1:
					labels = append(labels, fmt.Sprintf("参考图 %d", cursor))
				case 0:
					labels = append(labels, "")
				default:
					labels = append(labels, fmt.Sprintf("参考图 %d–%d（段内按时间顺序排列）", cursor, cursor+len(frames)-1))
				}
				cursor += len(frames)
			}
			system, prompt := buildCloneSourceVideoBatchPrompt(media, labels, start, end-start)
			text, err := ai.GenerateTextWithOptions(batchCtx, provider, system, prompt, references, ai.TextOptions{
				MaxTokens:       cloneAnalysisMaxTokens,
				DisableThinking: true,
			})
			if err != nil {
				errOnce.Do(func() {
					firstErr = fmt.Errorf("第 %d 批分镜解析失败：%w", batchIndex+1, err)
					cancel()
				})
				return
			}
			parsed, err := parseCloneAnalyzeResult(text, req.Platform, req.Mode, end-start)
			if err != nil {
				errOnce.Do(func() {
					firstErr = fmt.Errorf("第 %d 批分镜结果无法使用：%w", batchIndex+1, err)
					cancel()
				})
				return
			}
			for index := range parsed.Scenes {
				parsed.Scenes[index].Index = start + index + 1
			}
			results[batchIndex] = parsed
		}(batchIndex, start, end)
	}
	wait.Wait()
	if firstErr != nil {
		return cloneAnalyzeResult{}, firstErr
	}
	merged := mergeCloneBatchResults(results)
	if len(merged.Scenes) != len(media.Ranges) {
		return cloneAnalyzeResult{}, fmt.Errorf("分批解析返回 %d 段，原方案要求 %d 段，无法保持一一对应", len(merged.Scenes), len(media.Ranges))
	}
	return merged, nil
}

func (s *Server) runCloneAnalysis(
	ctx context.Context, job models.StudioJob, provider ai.Provider, req *cloneAnalyzeReq,
) (cloneAnalyzeResult, error) {
	media, references, _, err := s.resolveCloneAnalysis(ctx, job, req)
	if err != nil {
		return cloneAnalyzeResult{}, err
	}
	expected := len(media.Ranges)
	if req.Mode == "photo" {
		expected = media.PhotoPageCount
	}
	var result cloneAnalyzeResult
	if req.Mode == "video" {
		result, err = s.analyzeCloneVideoInBatches(ctx, provider, req, media)
		if err != nil {
			return cloneAnalyzeResult{}, err
		}
	} else {
		system, prompt := buildClonePhotoPlanPrompt(*req, media)
		text, err := ai.GenerateText(ctx, provider, system, prompt, references)
		if err != nil {
			return cloneAnalyzeResult{}, err
		}
		result, err = parseCloneAnalyzeResult(text, req.Platform, req.Mode, expected)
		if err != nil {
			return cloneAnalyzeResult{}, err
		}
	}
	result = mapCloneResultToRanges(result, media)
	if req.Mode == "photo" {
		if strings.TrimSpace(req.SourceURL) != "" && media.SourceRefCount == 0 {
			return cloneAnalyzeResult{}, errors.New("原帖图片未进入解析，方案无法对应原帖，请重新采集原帖后再复刻")
		}
		var pending []string
		if media.SourceRefCount == 0 && media.ProductRefCount == 0 {
			pending = append(pending, "未提供原帖或参考图，请补充原图后核对构图和光影。")
		}
		if !hasCloneReferenceText(req.ReferenceText) && req.ReferenceText != "" {
			pending = append(pending, "手动粘贴的参考链接未解析，请补充正文或图片。")
		}
		if strings.TrimSpace(req.TargetBrief) == "" && strings.TrimSpace(req.Product) == "" {
			pending = append(pending, "请补充主题、目标受众、账号口吻和可核实的卖点。")
		}
		pending = appendUniqueStrings(pending, result.PhotoStrategy.PendingItems)
		result.PhotoStrategy.PendingItems = pending[:min(12, len(pending))]
	}
	for index := range result.Scenes {
		if key := result.Scenes[index].SourceFrameKey; key != "" {
			result.Scenes[index].SourceFrameURL = s.objectURL(key)
		}
	}
	result.AnalyzedWithVideo = media.HasVideo
	result.SourceVideoKey = media.VideoKey
	result.SourceVideoName = ""
	result.SourceDuration = media.SourceDuration
	result.SourceRatio = media.SourceRatio
	result.SourceTitle = req.Title
	result.SourceText = req.Summary
	result.ReferenceText = req.ReferenceText
	result.TargetBrief = req.TargetBrief
	result.ProductText = req.Product
	result.ProductImageKeys = media.ProductKeys
	result.EvidenceKeys = media.EvidenceKeys
	result.Version = cloneParityVersion
	if req.Mode == "photo" {
		result.TargetPlatform = clonePhotoPlatform(req.TargetPlatform)
	}
	result.SampledFrameCount = media.SampledFrames
	result.SourceImageKeys = media.SourceImageKeys
	result.SourceImageURLs = media.SourceImageURLs
	result.SourceImageCount = len(media.SourceImageKeys)
	result.ProductRefCount = media.ProductRefCount
	result.ModelNote = media.Note
	return result, nil
}
