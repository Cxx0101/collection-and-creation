package httpapi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"sparkstudio/backend/internal/ai"
	"sparkstudio/backend/internal/models"
)

type cloneSceneInput struct {
	Index          int
	Time           string
	Start          float64
	End            float64
	ContinuesShot  bool
	Title          string
	Description    string
	Prompt         string
	Camera         string
	Layout         string
	ShootingSetup  string
	OnscreenText   string
	Production     string
	Lighting       string
	TextLayout     string
	AIKeywords     string
	Voice          string
	Seconds        float64
	SourceFrameKey string
}

type cloneVideoWindow struct {
	Start float64
	End   float64
	Shots []cloneSceneInput
}

func numberAsFloat(value interface{}) float64 {
	switch typed := value.(type) {
	case float64:
		return typed
	case float32:
		return float64(typed)
	case int:
		return float64(typed)
	case int64:
		return float64(typed)
	case string:
		parsed, _ := strconv.ParseFloat(strings.TrimSpace(typed), 64)
		return parsed
	default:
		return 0
	}
}

func firstSceneText(mapping map[string]interface{}, keys ...string) string {
	for _, key := range keys {
		if value, ok := mapping[key]; ok {
			if text, ok := value.(string); ok && strings.TrimSpace(text) != "" {
				return strings.TrimSpace(text)
			}
		}
	}
	return ""
}

func parseCloneSceneInputs(params map[string]interface{}) []cloneSceneInput {
	raw, _ := params["scenes"].([]interface{})
	if len(raw) == 0 {
		return nil
	}
	scenes := make([]cloneSceneInput, 0, len(raw))
	cursor := 0.0
	for index, entry := range raw {
		mapping, _ := entry.(map[string]interface{})
		if mapping == nil {
			continue
		}
		start := numberAsFloat(mapping["start"])
		end := numberAsFloat(mapping["end"])
		seconds := numberAsFloat(mapping["seconds"])
		if seconds <= 0 {
			seconds = 3
		}
		if end <= start {
			if start <= 0 {
				start = cursor
			}
			end = start + seconds
		}
		cursor = end
		scenes = append(scenes, cloneSceneInput{
			Index:          index + 1,
			Time:           firstSceneText(mapping, "time"),
			Start:          start,
			End:            end,
			ContinuesShot:  boolAsBool(mapping["continuesShot"]),
			Title:          firstSceneText(mapping, "title"),
			Description:    firstSceneText(mapping, "description"),
			Prompt:         firstSceneText(mapping, "prompt"),
			Camera:         firstSceneText(mapping, "camera"),
			Layout:         firstSceneText(mapping, "layout"),
			ShootingSetup:  firstSceneText(mapping, "shootingSetup"),
			OnscreenText:   firstSceneText(mapping, "onscreenText"),
			Production:     firstSceneText(mapping, "production"),
			Lighting:       firstSceneText(mapping, "lighting"),
			TextLayout:     firstSceneText(mapping, "textLayout"),
			AIKeywords:     firstSceneText(mapping, "aiKeywords"),
			Voice:          firstSceneText(mapping, "voice"),
			Seconds:        seconds,
			SourceFrameKey: firstSceneText(mapping, "sourceFrameKey"),
		})
	}
	sort.SliceStable(scenes, func(i, j int) bool {
		if scenes[i].Start == scenes[j].Start {
			return scenes[i].Index < scenes[j].Index
		}
		return scenes[i].Start < scenes[j].Start
	})
	for index := range scenes {
		scenes[index].Index = index + 1
	}
	return scenes
}

func cloneSceneTotalDuration(scenes []cloneSceneInput, fallback int) float64 {
	if len(scenes) == 0 {
		if fallback <= 0 {
			return 15
		}
		return float64(fallback)
	}
	total := scenes[len(scenes)-1].End
	if total <= 0 {
		for _, scene := range scenes {
			total += scene.Seconds
		}
	}
	if total < 4 {
		total = 4
	}
	if total > cloneMaxSeconds {
		total = cloneMaxSeconds
	}
	return total
}

func planCloneVideoWindows(scenes []cloneSceneInput, total float64) []cloneVideoWindow {
	if len(scenes) == 0 {
		return nil
	}
	if total <= 0 {
		total = cloneSceneTotalDuration(scenes, 15)
	}
	duration := max(4, min(int(cloneMaxSeconds), int(mathRound(total))))
	count := (duration + 14) / 15
	cuts := []float64{0}
	for index := 1; index < count; index++ {
		remaining := count - index
		previous := int(cuts[len(cuts)-1])
		low := max(previous+4, duration-remaining*15)
		high := min(previous+15, duration-remaining*4)
		ideal := int(mathRound(float64(duration*index) / float64(count)))
		best, bestDistance := max(low, min(high, ideal)), 3
		for _, scene := range scenes {
			boundary := int(mathRound(scene.End))
			distance := max(boundary-ideal, ideal-boundary)
			if boundary >= low && boundary <= high && (distance < bestDistance || distance == bestDistance && distance <= 2 && boundary < best) {
				best, bestDistance = boundary, distance
			}
		}
		cuts = append(cuts, float64(best))
	}
	cuts = append(cuts, float64(duration))
	windows := make([]cloneVideoWindow, 0, len(cuts)-1)
	for index := 0; index < len(cuts)-1; index++ {
		start, end := cuts[index], cuts[index+1]
		if end-start < 0.5 {
			continue
		}
		selected := make([]cloneSceneInput, 0, 4)
		for _, scene := range scenes {
			if scene.End <= start || scene.Start >= end {
				continue
			}
			clipped := scene
			clipped.Start = mathMax(scene.Start, start) - start
			clipped.End = mathMin(scene.End, end) - start
			if clipped.End <= clipped.Start {
				continue
			}
			selected = append(selected, clipped)
		}
		if len(selected) == 0 {
			selected = append(selected, cloneSceneInput{
				Index: 1, Start: 0, End: end - start,
				Description: "围绕目标商品完成本段的叙事动作，并与相邻片段保持场景、光线和动作连续。",
			})
		}
		windows = append(windows, cloneVideoWindow{Start: start, End: end, Shots: selected})
	}
	return windows
}

func mathCeil(value float64) float64 {
	integer := float64(int(value))
	if value > integer {
		return integer + 1
	}
	return integer
}

func mathMax(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

func cloneProductSummary(s *Server, ownerID uint, productID uint) (string, string) {
	if productID == 0 {
		return "原爆款主体", "未绑定商品，沿用原爆款主体的可见特征，但不得复用未授权人物身份或品牌标识"
	}
	var product models.Product
	if err := s.DB.Where("id = ? AND owner_user_id = ?", productID, ownerID).First(&product).Error; err != nil {
		return "目标商品（资料读取失败）", ""
	}
	description := strings.TrimSpace(product.Description)
	if description == "" {
		description = "以已提供的商品参考图为准"
	}
	return product.Name, description
}

func composeCloneVideoPrompt(
	productName, productDescription, globalPrompt string,
	window cloneVideoWindow, index, total int, productRefs, sourceRefs int,
) string {
	var builder strings.Builder
	builder.WriteString("产品短视频复刻，按原片镜头结构逐段重拍，用目标商品替换原商品。\n")
	builder.WriteString("目标商品：" + productName + "。" + productDescription + "。\n")
	if globalPrompt != "" {
		builder.WriteString("全片共用方向：" + truncateRunes(globalPrompt, 1800) + "。\n")
	}
	if productRefs > 0 {
		builder.WriteString(fmt.Sprintf("%s是目标商品，用于确认商品形状、颜色、材质、结构和标识，不得改变商品身份。\n", cloneReferenceRange(1, productRefs)))
	}
	if sourceRefs > 0 {
		builder.WriteString(fmt.Sprintf(
			"%s是原片对应镜头的关键帧，只参考构图、机位、景别、背景布置、光线和动作路径，不复制原片人物身份、商品外观或品牌标识。\n",
			cloneReferenceRange(productRefs+1, productRefs+sourceRefs),
		))
	}
	builder.WriteString("保持镜头之间的场景、光线、色调和动作连续；不生成字幕、花字、贴纸或水印。\n")
	builder.WriteString(fmt.Sprintf("第 %d/%d 段，时长 %.1f 秒，按以下镜头顺序完成：\n", index, total, window.End-window.Start))
	for shotIndex, shot := range window.Shots {
		builder.WriteString(fmt.Sprintf(
			"镜头%d（%.1f–%.1fs）：%s",
			shotIndex+1, shot.Start, shot.End, firstNonEmptyText(shot.Description, shot.Prompt, shot.Title, "围绕目标商品完成本镜动作"),
		))
		if shot.Camera != "" {
			builder.WriteString("；机位与运镜：" + shot.Camera)
		}
		builder.WriteString("。\n")
	}
	builder.WriteString("结尾自然衔接下一段；若为最后一段，完成收尾并留出稳定画面。")
	return builder.String()
}

func composeClonePhotoPrompt(
	productName, productDescription, globalPrompt string,
	scene cloneSceneInput, index, count int, sourceRefs, productRefs int,
) string {
	var builder strings.Builder
	builder.WriteString("图文复刻逐页生图。参考原帖的构图、机位、景别、背景、光影和页面节奏，用目标商品重做原创画面。\n")
	builder.WriteString("目标商品：" + productName + "。" + productDescription + "。\n")
	if sourceRefs > 0 {
		builder.WriteString(fmt.Sprintf(
			"%s是原帖图片，只参考构图、光影、页面节奏和视觉机制；不得复制原帖商品、人物身份、品牌标识或宣传文字。\n",
			cloneReferenceRange(1, sourceRefs),
		))
	}
	if productRefs > 0 {
		builder.WriteString(fmt.Sprintf(
			"%s是目标商品，用于确认形状、材质、颜色、包装和标识，不得虚构未展示的部件。\n",
			cloneReferenceRange(sourceRefs+1, sourceRefs+productRefs),
		))
	}
	if globalPrompt != "" {
		builder.WriteString("全组视觉策略：" + truncateRunes(globalPrompt, 1200) + "。\n")
	}
	builder.WriteString(fmt.Sprintf("本张为第 %d/%d 页，页面作用：%s。\n", index, count, firstNonEmptyText(scene.Title, "内页信息点")))
	builder.WriteString("本张画面：" + firstNonEmptyText(scene.Prompt, scene.Description, "围绕目标商品完成本页卖点展示") + "。\n")
	if scene.Description != "" && scene.Description != scene.Prompt {
		builder.WriteString("构图与页面说明：" + scene.Description + "。\n")
	}
	if scene.Layout != "" {
		builder.WriteString("页面布局与主体构图：" + scene.Layout + "。\n")
	}
	if scene.ShootingSetup != "" {
		builder.WriteString("场景与道具摆位：" + scene.ShootingSetup + "。\n")
	}
	if scene.Lighting != "" {
		builder.WriteString("光线与色调：" + scene.Lighting + "。\n")
	}
	if scene.TextLayout != "" {
		builder.WriteString("文字留白与字体层级：" + scene.TextLayout + "。\n")
	}
	if scene.AIKeywords != "" {
		builder.WriteString("英文生图关键词：" + scene.AIKeywords + "。\n")
	}
	builder.WriteString("保留花字和标题的文字留白，不渲染新增文字；不照搬原帖宣传语。")
	return builder.String()
}

func cloneReferenceRange(start, end int) string {
	if end <= start {
		return fmt.Sprintf("参考图%d", start)
	}
	return fmt.Sprintf("参考图 %d–%d ", start, end)
}

func (s *Server) loadCloneReferenceData(ctx context.Context, key string, name, role string) (ai.Reference, bool) {
	key = strings.TrimSpace(key)
	if key == "" {
		return ai.Reference{}, false
	}
	reader, err := s.openObject(ctx, key)
	if err != nil {
		return ai.Reference{}, false
	}
	defer reader.Close()
	data, err := io.ReadAll(io.LimitReader(reader, cloneReferenceMax+1))
	if err != nil || len(data) == 0 || int64(len(data)) > cloneReferenceMax {
		return ai.Reference{}, false
	}
	mimeType := http.DetectContentType(data)
	if !strings.HasPrefix(mimeType, "image/") {
		return ai.Reference{}, false
	}
	return ai.Reference{
		Name: name, Kind: "image", Role: role, MIME: mimeType,
		URL: s.objectURL(key), Data: data, StorageKey: key,
	}, true
}

func (s *Server) loadCloneSnapshotRefs(ctx context.Context, keys []string, role string) ([]ai.Reference, error) {
	refs := make([]ai.Reference, 0, len(keys))
	for index, key := range keys {
		ref, ok := s.loadCloneReferenceData(ctx, key, fmt.Sprintf("%s %d", role, index+1), role)
		if !ok {
			return nil, fmt.Errorf("第 %d 张复刻参考图已不可用，请重新解析确认素材", index+1)
		}
		refs = append(refs, ref)
	}
	return refs, nil
}

func (s *Server) cloneSourceReferences(
	ctx context.Context, scenes []cloneSceneInput, sourceImageKeys []string, maxImages int,
) []ai.Reference {
	references := make([]ai.Reference, 0, maxImages)
	seen := map[string]bool{}
	for _, scene := range scenes {
		if len(references) >= maxImages {
			break
		}
		key := strings.TrimSpace(scene.SourceFrameKey)
		if key == "" || seen[key] {
			continue
		}
		reference, ok := s.loadCloneReferenceData(ctx, key, fmt.Sprintf("镜头%d关键帧", scene.Index), "composition_reference")
		if !ok {
			continue
		}
		seen[key] = true
		references = append(references, reference)
	}
	if len(references) == 0 {
		for index, key := range sourceImageKeys {
			if len(references) >= maxImages {
				break
			}
			if strings.TrimSpace(key) == "" || seen[key] {
				continue
			}
			reference, ok := s.loadCloneReferenceData(ctx, key, fmt.Sprintf("原帖参考图%d", index+1), "composition_reference")
			if !ok {
				continue
			}
			seen[key] = true
			references = append(references, reference)
		}
	}
	return references
}

func cloneStringSlice(value interface{}) []string {
	raw, _ := value.([]interface{})
	items := make([]string, 0, len(raw))
	for _, entry := range raw {
		if text, ok := entry.(string); ok && strings.TrimSpace(text) != "" {
			items = append(items, strings.TrimSpace(text))
		}
	}
	return items
}

func mergeCloneReferences(primary, secondary []ai.Reference, maximum int) []ai.Reference {
	if maximum < 1 {
		maximum = 4
	}
	if len(primary) == 0 {
		return append([]ai.Reference(nil), secondary[:minInt(len(secondary), maximum)]...)
	}
	if len(secondary) == 0 {
		return append([]ai.Reference(nil), primary[:minInt(len(primary), maximum)]...)
	}
	primaryQuota := (maximum + 1) / 2
	if primaryQuota > len(primary) {
		primaryQuota = len(primary)
	}
	secondaryQuota := maximum - primaryQuota
	if secondaryQuota > len(secondary) {
		secondaryQuota = len(secondary)
		primaryQuota = minInt(len(primary), maximum-secondaryQuota)
	}
	result := make([]ai.Reference, 0, primaryQuota+secondaryQuota)
	result = append(result, primary[:primaryQuota]...)
	result = append(result, secondary[:secondaryQuota]...)
	return result
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func countCloneReferences(references []ai.Reference, role string) int {
	count := 0
	for _, reference := range references {
		if reference.Role == role {
			count++
		}
	}
	return count
}

func (s *Server) submitCloneVideoSegment(
	ctx context.Context, job models.StudioJob, provider ai.Provider, model models.ProviderModel,
	prompt string, duration int, params map[string]interface{}, references []ai.Reference,
) ([]byte, string, error) {
	task, err := ai.SubmitVideo(ctx, provider, ai.VideoRequest{
		Prompt: prompt, Duration: duration,
		Ratio:      firstText(params["ratio"], "9:16"),
		Resolution: firstText(params["resolution"], "720p"),
		Audio:      false,
		References: references,
	})
	if err != nil {
		return nil, "", err
	}
	s.DB.Model(&models.StudioJob{}).Where("id = ? AND status = ?", job.ID, "running").
		Update("remote_task_id", task.ID)
	deadline := time.Now().Add(25 * time.Minute)
	for time.Now().Before(deadline) {
		if err := s.ensureJobRunning(job.ID); err != nil {
			return nil, "", err
		}
		status, err := ai.PollVideo(ctx, provider, task)
		if err != nil {
			return nil, "", err
		}
		switch status.State {
		case "succeeded":
			if status.URL == "" {
				return nil, "", errors.New("视频任务已完成但没有下载地址")
			}
			return ai.Download(ctx, status.URL)
		case "failed", "cancelled", "expired":
			return nil, "", fmt.Errorf("视频供应商任务结束：%s", status.State)
		}
		select {
		case <-ctx.Done():
			return nil, "", ctx.Err()
		case <-time.After(10 * time.Second):
		}
	}
	return nil, "", errors.New("视频生成等待超时")
}

func (s *Server) generateCloneVideoAssets(
	ctx context.Context, job models.StudioJob, provider ai.Provider, model models.ProviderModel,
	prompt string, params map[string]interface{}, _ []ai.Reference,
) ([]models.Asset, error) {
	if numberAsInt(params["version"]) == cloneParityVersion {
		return s.generateDirectCloneVideo(ctx, job, provider, model, params)
	}
	scenes := parseCloneSceneInputs(params)
	if len(scenes) == 0 {
		return s.generateVideoAssets(ctx, job, provider, model, prompt, params, nil)
	}
	total := cloneSceneTotalDuration(scenes, numberAsInt(params["duration"]))
	windows := planCloneVideoWindows(scenes, total)
	if len(windows) == 0 {
		return nil, errors.New("分镜时间轴无法拆分为有效生成片段")
	}
	productName, productDescription := cloneProductSummary(s, job.OwnerUserID, uint(numberAsInt(params["productId"])))
	productRefs, _, err := s.cloneProductReferences(ctx, job.OwnerUserID, uint(numberAsInt(params["productId"])), 4)
	if err != nil {
		return nil, err
	}
	sourceKeys := cloneStringSlice(params["sourceImageKeys"])
	if key := firstText(params["sourceImageKey"]); key != "" {
		sourceKeys = append(sourceKeys, key)
	}

	tempDir, err := cloneJobTempDir(job.ID)
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tempDir)
	clipPaths := make([]string, 0, len(windows))
	for index, window := range windows {
		if err := s.ensureJobRunning(job.ID); err != nil {
			return nil, err
		}
		sourceRefs := s.cloneSourceReferences(ctx, window.Shots, sourceKeys, 3)
		limit := model.MaxRefImages
		if limit < 1 {
			limit = 4
		}
		if limit > 9 {
			limit = 9
		}
		references := mergeCloneReferences(productRefs, sourceRefs, limit)
		productCount := countCloneReferences(references, "product_reference")
		sourceCount := countCloneReferences(references, "composition_reference")
		segmentPrompt := composeCloneVideoPrompt(
			productName, productDescription, prompt, window,
			index+1, len(windows), productCount, sourceCount,
		)
		duration := int(mathCeil(window.End - window.Start))
		if duration < 4 {
			duration = 4
		}
		if duration > 15 {
			duration = 15
		}
		data, mimeType, err := s.submitCloneVideoSegment(
			ctx, job, provider, model, segmentPrompt, duration, params, references,
		)
		if err != nil {
			return nil, fmt.Errorf("第 %d/%d 段生成失败：%w", index+1, len(windows), err)
		}
		extension := ".mp4"
		if strings.Contains(mimeType, "quicktime") {
			extension = ".mov"
		}
		clipPath := filepath.Join(tempDir, fmt.Sprintf("segment-%02d%s", index+1, extension))
		if err := os.WriteFile(clipPath, data, 0o644); err != nil {
			return nil, err
		}
		clipPaths = append(clipPaths, clipPath)
	}
	finalPath := filepath.Join(tempDir, "final.mp4")
	if err := concatCloneVideos(ctx, clipPaths, finalPath); err != nil {
		return nil, err
	}
	if boolAsBool(params["preserveSourceAudio"]) {
		if sourceKey := firstText(params["sourceVideoKey"]); sourceKey != "" {
			sourcePath := filepath.Join(tempDir, "source-video.mp4")
			if err := s.copyObjectToFile(ctx, sourceKey, sourcePath); err != nil {
				log.Printf("clone video %d copy source audio failed: %v", job.ID, err)
				params["audioWarning"] = "未能读取原片音频，已输出无原片伴音的成片"
			} else {
				muxedPath := filepath.Join(tempDir, "final-with-audio.mp4")
				if ok, muxErr := muxCloneSourceAudio(ctx, finalPath, sourcePath, muxedPath); muxErr != nil {
					log.Printf("clone video %d mux source audio failed: %v", job.ID, muxErr)
					params["audioWarning"] = "合成原片音频失败，已保留无原片伴音的成片"
				} else if ok {
					finalPath = muxedPath
				}
			}
		}
	}
	finalFile, err := os.Open(finalPath)
	if err != nil {
		return nil, err
	}
	defer finalFile.Close()
	info, err := finalFile.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() == 0 {
		return nil, errors.New("复刻视频合成为空")
	}
	key := newObjectKey(fmt.Sprintf("generated/%d/%d", job.OwnerUserID, job.ID), ".mp4")
	if err := s.putObject(ctx, key, finalFile, info.Size(), "video/mp4"); err != nil {
		return nil, err
	}
	return []models.Asset{{
		OwnerUserID: job.OwnerUserID, JobID: job.ID,
		Name: generatedName(job, job.Prompt, 1, 1, ".mp4"), Kind: "video",
		Source: job.ToolName, Size: humanSize(info.Size()),
		URL: s.objectURL(key), ObjectKey: key, MimeType: "video/mp4", Seed: 0,
	}}, nil
}

func (s *Server) generateClonePhotoAssets(
	ctx context.Context, job models.StudioJob, provider ai.Provider, model models.ProviderModel,
	prompt string, params map[string]interface{}, _ []ai.Reference,
) ([]models.Asset, error) {
	scenes := parseCloneSceneInputs(params)
	count := len(scenes)
	if count == 0 {
		count = numberAsInt(params["count"])
	}
	if count < 1 {
		count = 4
	}
	if count > 8 {
		count = 8
	}
	productID := uint(numberAsInt(params["productId"]))
	productName, productDescription := cloneProductSummary(s, job.OwnerUserID, productID)
	newPlan := numberAsInt(params["version"]) == cloneParityVersion
	var productRefs, sourceRefs []ai.Reference
	var err error
	if newPlan {
		productName = firstText(params["productName"], "原帖或素材中的主体")
		productDescription = firstText(params["productText"])
		if brief := firstText(params["targetBrief"]); brief != "" {
			productDescription = strings.TrimSpace(productDescription + "\n目标内容要求：" + brief)
		}
		productRefs, err = s.loadCloneSnapshotRefs(ctx, cloneStringSlice(params["productImageKeys"]), "product_reference")
	} else {
		productRefs, _, err = s.cloneProductReferences(ctx, job.OwnerUserID, productID, 4)
	}
	if err != nil {
		return nil, err
	}
	sourceKeys := cloneStringSlice(params["sourceImageKeys"])
	if newPlan {
		sourceRefs, err = s.loadCloneSnapshotRefs(ctx, sourceKeys, "composition_reference")
		if err != nil {
			return nil, err
		}
	} else {
		sourceRefs = s.cloneSourceReferences(ctx, nil, sourceKeys, 6)
	}
	size := firstText(params["canvasSize"], params["ratio"], "1:1")
	if newPlan && (provider.Protocol == "google" || provider.Protocol == "gemini") {
		size = firstText(params["ratio"], "1:1")
	}
	var copyProvider ai.Provider
	if newPlan {
		copyProvider, err = s.cloneUnderstandingProvider(job, params)
		if err != nil {
			return nil, err
		}
	}
	assets := make([]models.Asset, 0, count)
	generatedRefs := make([]ai.Reference, 0, count)
	for index := 0; index < count; index++ {
		if err := s.ensureJobRunning(job.ID); err != nil {
			return assets, err
		}
		if newPlan {
			params["completedPages"] = index
			if err := s.checkpointCloneRender(job.ID, params, "photo_images", ""); err != nil {
				return assets, err
			}
		}
		scene := cloneSceneInput{Index: index + 1}
		if index < len(scenes) {
			scene = scenes[index]
		}
		limit := model.MaxRefImages
		if limit < 1 {
			limit = 4
		}
		references := mergeCloneReferences(sourceRefs, productRefs, limit)
		sourceCount := countCloneReferences(references, "composition_reference")
		productCount := countCloneReferences(references, "product_reference")
		requestPrompt := composeClonePhotoPrompt(
			productName, productDescription, prompt, scene,
			index+1, count, sourceCount, productCount,
		)
		result, err := ai.GenerateImage(ctx, provider, ai.ImageRequest{
			Prompt: requestPrompt, Size: size, References: references,
		})
		if err != nil {
			return assets, fmt.Errorf("第 %d/%d 页生成失败：%w", index+1, count, err)
		}
		if newPlan && index == 0 {
			if dimensions, _, err := image.DecodeConfig(bytes.NewReader(result.Data)); err == nil {
				params["canvasSize"] = fmt.Sprintf("%dx%d", dimensions.Width, dimensions.Height)
			}
		}
		ext := extensionForMIME(result.MIME, "")
		key := newObjectKey(fmt.Sprintf("generated/%d/%d", job.OwnerUserID, job.ID), ext)
		if err := s.putObject(ctx, key, bytes.NewReader(result.Data), int64(len(result.Data)), result.MIME); err != nil {
			return assets, fmt.Errorf("第 %d 页产物转存失败：%w", index+1, err)
		}
		assets = append(assets, models.Asset{
			OwnerUserID: job.OwnerUserID, JobID: job.ID,
			Name: generatedName(job, job.Prompt, index+1, count, ext), Kind: "image",
			Source: job.ToolName, Size: humanSize(int64(len(result.Data))),
			URL: s.objectURL(key), ObjectKey: key, MimeType: result.MIME, Seed: index % 6,
		})
		if newPlan {
			generatedRefs = append(generatedRefs, ai.Reference{
				Name: fmt.Sprintf("第%d页", index+1), Kind: "image", Role: "generated_page",
				MIME: result.MIME, Data: result.Data,
			})
		}
	}
	if newPlan {
		params["completedPages"] = len(assets)
		if err := s.checkpointCloneRender(job.ID, params, "photo_caption", ""); err != nil {
			return assets, err
		}
		s.completeClonePhotoCopyWithRefs(ctx, copyProvider, params, generatedRefs)
		params["stage"] = "completed"
	}
	return assets, nil
}

func (s *Server) completeClonePhotoCopy(ctx context.Context, provider ai.Provider, params map[string]interface{}, assets []models.Asset) {
	keys := make([]string, 0, len(assets))
	for _, asset := range assets {
		keys = append(keys, asset.ObjectKey)
	}
	images, err := s.loadCloneSnapshotRefs(ctx, keys, "generated_page")
	if err != nil {
		params["photoCaptionError"] = truncateRunes(err.Error(), 500)
		return
	}
	s.completeClonePhotoCopyWithRefs(ctx, provider, params, images)
}

func (s *Server) completeClonePhotoCopyWithRefs(ctx context.Context, provider ai.Provider, params map[string]interface{}, images []ai.Reference) {
	copy, err := generateClonePhotoCopy(ctx, provider, firstText(params["platform"]), map[string]interface{}{
		"sourceTitle": params["sourceTitle"], "sourceText": params["sourceText"], "referenceText": params["referenceText"],
		"target": params["productText"], "targetBrief": params["targetBrief"], "visualStrategy": params["photoStrategy"],
	}, images)
	if err != nil {
		params["photoCaptionError"] = truncateRunes(err.Error(), 500)
		return
	}
	delete(params, "photoCaptionError")
	params["photoCopy"] = copy
	params["captionTitle"] = copy.TitleVariants[0].Title
	params["captionBody"] = copy.Caption
	params["tags"], params["keywords"], params["interaction"] = copy.Tags, copy.Keywords, copy.Interaction
}

func (s *Server) copyObjectToFile(ctx context.Context, key, destination string) error {
	reader, err := s.openObject(ctx, key)
	if err != nil {
		return err
	}
	defer reader.Close()
	output, err := os.Create(destination)
	if err != nil {
		return err
	}
	defer output.Close()
	if _, err := io.Copy(output, reader); err != nil {
		return err
	}
	return output.Sync()
}
