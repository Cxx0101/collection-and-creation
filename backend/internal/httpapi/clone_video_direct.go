package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"sparkstudio/backend/internal/ai"
	"sparkstudio/backend/internal/models"
)

type cloneMotionPlan struct {
	Route string  `json:"route"`
	End   float64 `json:"referenceEnd"`
}

func directCloneDuration(modelID string) int {
	if strings.Contains(strings.ToLower(modelID), "seedance-2-5") {
		return 30
	}
	return 15
}

func planDirectCloneMotion(scenes []cloneSceneInput, outputSeconds int, sourceSeconds float64) cloneMotionPlan {
	hasLive, hasGenerated := false, false
	for _, scene := range scenes {
		if scene.Start >= float64(outputSeconds) {
			break
		}
		if scene.Production == "live_action" {
			hasLive = true
		} else {
			hasGenerated = true
		}
	}
	plan := cloneMotionPlan{Route: "generate", End: min(float64(outputSeconds), sourceSeconds)}
	switch {
	case hasLive && hasGenerated:
		plan.Route = "mixed"
	case hasLive:
		plan.Route = "reshoot"
	}
	return plan
}

func composeDirectClonePrompt(scenes []cloneSceneInput, params map[string]interface{}, plan cloneMotionPlan, duration, imageCount int) string {
	var prompt strings.Builder
	fmt.Fprintf(&prompt, "制作一条 %d 秒的原创产品视频。使用原片的镜头顺序、布局、景别、运镜、光线和动作节拍。目标主体：%s。已确认资料：%s。\n",
		duration, firstText(params["productName"]), firstText(params["productText"]))
	if plan.Route != "reshoot" {
		prompt.WriteString("@视频1 仅用于镜头数量、景别、机位、运镜、动作和剪辑节奏；不得复制原片人物身份、商品外观、商标、包装文字或水印。\n")
	}
	fmt.Fprintf(&prompt, "@图片1 至 @图片%d 是目标商品的外观依据，保留形状、比例、颜色、包装、部件和标识。未经确认不表现内部、功能或未展示结构。原动作与产品结构冲突时，仅简化动作。\n", imageCount)
	if summary := firstText(params["summary"]); summary != "" {
		prompt.WriteString("原片整体节奏：" + truncateRunes(summary, 1000) + "。\n")
	}
	for _, scene := range scenes {
		if scene.Start >= float64(duration) {
			break
		}
		fmt.Fprintf(&prompt, "第%d段（%.2f–%.2f秒）：%s。机位与运镜：%s。",
			scene.Index, scene.Start, min(scene.End, float64(duration)),
			firstNonEmptyText(scene.Prompt, scene.Description), firstNonEmptyText(scene.Camera, "以原片机位为准"))
		if scene.ContinuesShot {
			prompt.WriteString("本段延续上一段画面，在段落边界保持镜头连续。")
		}
		prompt.WriteByte('\n')
		if scene.ShootingSetup != "" {
			prompt.WriteString("实拍布景：" + scene.ShootingSetup + "。\n")
		}
	}
	prompt.WriteString("保留已确认镜头的叙事和视觉功能。画面中不要生成字幕、花字、贴纸或水印，不添加未经确认的效果和卖点。")
	return prompt.String()
}

func (s *Server) checkpointCloneRender(jobID uint, params map[string]interface{}, stage string, remoteTaskID string) error {
	params["stage"] = stage
	encoded, err := json.Marshal(params)
	if err != nil {
		return err
	}
	updates := map[string]interface{}{"params_json": string(encoded)}
	if remoteTaskID != "" {
		updates["remote_task_id"] = remoteTaskID
	}
	changed := s.DB.Model(&models.StudioJob{}).Where("id = ? AND status = ?", jobID, "running").Updates(updates)
	if changed.Error != nil {
		return changed.Error
	}
	if changed.RowsAffected != 1 {
		return errJobCancelled
	}
	return nil
}

func (s *Server) generateDirectCloneVideo(ctx context.Context, job models.StudioJob, provider ai.Provider, model models.ProviderModel, params map[string]interface{}) ([]models.Asset, error) {
	scenes := parseCloneSceneInputs(params)
	duration := numberAsInt(params["duration"])
	if len(scenes) == 0 || duration < 4 || duration > directCloneDuration(provider.Model) {
		return nil, errors.New("分镜或生成时长无效")
	}
	productKeys := cloneStringSlice(params["productImageKeys"])
	if len(productKeys) == 0 {
		return nil, errors.New("缺少目标产品参考图片，请补充商品图片后重新解析")
	}
	limit := model.MaxRefImages
	if limit < 1 {
		limit = 4
	}
	productRefs, err := s.loadCloneSnapshotRefs(ctx, productKeys[:min(len(productKeys), limit)], "reference_image")
	if err != nil {
		return nil, err
	}
	plan := planDirectCloneMotion(scenes, duration, numberAsFloat(params["sourceDuration"]))
	params["motionPlan"] = plan
	if err := s.checkpointCloneRender(job.ID, params, "preparing_reference", ""); err != nil {
		return nil, err
	}

	tempDir, err := cloneJobTempDir(job.ID)
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tempDir)
	var refs []ai.Reference
	preserveAudio := boolAsBool(params["preserveSourceAudio"])
	generateAudio := boolAsBool(params["generateAudio"])
	sourcePath := filepath.Join(tempDir, "source.mp4")
	if plan.Route != "reshoot" || preserveAudio {
		if err := s.copyObjectToFile(ctx, firstText(params["sourceVideoKey"]), sourcePath); err != nil {
			return nil, fmt.Errorf("读取原视频快照失败：%w", err)
		}
	}
	if plan.Route != "reshoot" {
		key := firstText(params["motionReferenceKey"])
		if key == "" {
			motionPath := filepath.Join(tempDir, "motion.mp4")
			if err := prepareCloneMotionReference(ctx, sourcePath, motionPath, plan.End, directCloneDuration(provider.Model)); err != nil {
				return nil, err
			}
			key, err = s.storeCloneVideoFile(ctx, motionPath, fmt.Sprintf("clone-motion/%d/%d", job.OwnerUserID, job.ID))
			if err != nil {
				return nil, err
			}
			params["motionReferenceKey"] = key
		}
		referenceURL, signErr := s.signedObjectURL(key)
		if signErr != nil || referenceURL == "" {
			referenceURL = s.objectURL(key)
		}
		parsed, err := url.Parse(referenceURL)
		if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" {
			return nil, errors.New("Seedance 需要可访问的 HTTPS 动作参考地址，请配置对象存储或公网媒体地址")
		}
		refs = append(refs, ai.Reference{Name: "原片动作参考", Kind: "video", Role: "reference_video", MIME: "video/mp4", URL: referenceURL})
	}
	refs = append(refs, productRefs...)
	modelPrompt := composeDirectClonePrompt(scenes, params, plan, duration, len(productRefs))
	if len([]rune(modelPrompt)) > 12000 {
		return nil, errors.New("分镜脚本过长，请缩短画面描述后再生成")
	}
	params["renderPrompt"] = modelPrompt
	taskID := firstText(params["providerTaskId"])
	if taskID == "" {
		if boolAsBool(params["submissionStarted"]) {
			return nil, errors.New("供应商提交结果未知，请在供应商控制台核对，系统不会自动重复提交")
		}
		params["submissionStarted"] = true
		if err := s.checkpointCloneRender(job.ID, params, "video_submitting", ""); err != nil {
			return nil, err
		}
		task, err := ai.SubmitVideo(ctx, provider, ai.VideoRequest{
			Prompt: modelPrompt, Duration: duration, Ratio: firstText(params["ratio"], "9:16"),
			Resolution: firstText(params["resolution"], "720p"), Audio: generateAudio,
			References: refs, OmniReference: true,
		})
		if err != nil {
			return nil, err
		}
		taskID = task.ID
		params["providerTaskId"] = taskID
		if err := s.checkpointCloneRender(job.ID, params, "video_running", taskID); err != nil {
			return nil, err
		}
	}
	data, err := s.pollDirectCloneVideo(ctx, job.ID, provider, taskID)
	if err != nil {
		return nil, err
	}

	generatedPath := filepath.Join(tempDir, "generated.mp4")
	if err := os.WriteFile(generatedPath, data, 0o600); err != nil {
		return nil, err
	}
	finalPath := filepath.Join(tempDir, "final.mp4")
	if err := finalizeDirectCloneVideo(ctx, generatedPath, sourcePath, finalPath, preserveAudio, generateAudio, params); err != nil {
		return nil, err
	}
	probe, err := probeCloneVideo(ctx, finalPath)
	if err != nil {
		return nil, err
	}
	params["detectedOutputDuration"] = probe.Duration
	if detected, detectErr := detectCloneShots(ctx, finalPath, probe.Duration); detectErr == nil {
		params["detectedOutputShots"] = len(detected)
		planned := make([]cloneSceneInput, 0, len(scenes))
		for _, scene := range scenes {
			if scene.Start >= float64(duration) {
				break
			}
			scene.End = min(scene.End, float64(duration))
			planned = append(planned, scene)
		}
		if !cloneCutsMatch(planned, detected) {
			params["videoReviewWarning"] = "成片的自动检测切点与原片分镜不完全一致，请回看成片核对动作和剪辑。"
		}
	} else {
		params["videoReviewWarning"] = "未能自动核对成片切点，请对照原片分镜回看。"
	}
	info, err := os.Stat(finalPath)
	if err != nil {
		return nil, err
	}
	key, err := s.storeCloneVideoFile(ctx, finalPath, fmt.Sprintf("generated/%d/%d", job.OwnerUserID, job.ID))
	if err != nil {
		return nil, err
	}
	params["stage"] = "completed"
	return []models.Asset{{
		OwnerUserID: job.OwnerUserID, JobID: job.ID, Kind: "video",
		Name:   generatedName(job, firstText(params["title"], job.Prompt), 1, 1, ".mp4"),
		Source: job.ToolName, Size: humanSize(info.Size()), URL: s.objectURL(key), ObjectKey: key, MimeType: "video/mp4",
	}}, nil
}

func prepareCloneMotionReference(ctx context.Context, source, output string, seconds float64, maximum int) error {
	if seconds < 2 {
		return errors.New("用于动作参考的原视频片段需要至少 2 秒")
	}
	input, err := probeCloneVideo(ctx, source)
	if err != nil {
		return err
	}
	if input.Width <= 0 || input.Height <= 0 {
		return errors.New("无法读取原视频尺寸")
	}
	ratio := float64(input.Width) / float64(input.Height)
	if ratio < 0.4 || ratio > 2.5 {
		return errors.New("原片宽高比超出 Seedance 动作参考范围")
	}
	width := min(1280, max(input.Width, 300, int(math.Ceil(300*ratio)), int(math.Ceil(math.Sqrt(414720*ratio)))))
	width += width % 2
	seconds = min(seconds, float64(maximum))
	cmd := exec.CommandContext(ctx, ffmpegBinary(), "-y", "-hide_banner", "-loglevel", "error",
		"-i", source, "-t", fmt.Sprintf("%.3f", seconds), "-map", "0:v:0", "-an", "-sn",
		"-vf", fmt.Sprintf("scale=%d:-2,setsar=1", width), "-c:v", "libx264", "-pix_fmt", "yuv420p", "-r", "30",
		"-crf", "23", "-movflags", "+faststart", output)
	if logs, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("准备原片动作参考失败：%w %s", err, truncateRunes(string(logs), 220))
	}
	prepared, err := probeCloneVideo(ctx, output)
	if err != nil {
		return err
	}
	info, err := os.Stat(output)
	if err != nil {
		return err
	}
	if prepared.Duration < 2 || prepared.Duration > float64(maximum)+0.001 ||
		prepared.Width < 300 || prepared.Height < 300 || prepared.Width*prepared.Height < 407696 ||
		prepared.Width*prepared.Height > 8295044 || info.Size() > 200<<20 {
		return errors.New("原片动作参考未通过 Seedance 时长、分辨率或文件大小检查")
	}
	return nil
}

func finalizeDirectCloneVideo(ctx context.Context, input, source, output string, preserveAudio, generateAudio bool, params map[string]interface{}) error {
	generated, err := probeCloneVideo(ctx, input)
	if err != nil {
		return err
	}
	hasModelAudio := generateAudio && generated.HasAudio
	hasSourceAudio := false
	if preserveAudio {
		original, err := probeCloneVideo(ctx, source)
		if err != nil {
			return err
		}
		hasSourceAudio = original.HasAudio
		if !hasSourceAudio {
			params["audioWarning"] = "原片没有可用音轨"
		}
	}
	params["sourceAudioApplied"], params["modelAudioApplied"] = hasSourceAudio, hasModelAudio
	if generateAudio && !hasModelAudio {
		params["audioWarning"] = firstText(params["audioWarning"], "模型未返回可用音轨")
	}
	if hasModelAudio && !hasSourceAudio {
		return copyCloneFile(input, output)
	}
	args := []string{"-y", "-hide_banner", "-loglevel", "error", "-i", input}
	if hasSourceAudio {
		args = append(args, "-i", source)
	}
	args = append(args, "-map", "0:v:0", "-c:v", "copy")
	switch {
	case hasSourceAudio && hasModelAudio:
		args = append(args, "-filter_complex", "[0:a:0][1:a:0]amix=inputs=2:duration=longest,apad[a]", "-map", "[a]", "-c:a", "aac", "-shortest")
	case hasSourceAudio:
		args = append(args, "-map", "1:a:0", "-af", "apad", "-c:a", "aac", "-shortest")
	default:
		args = append(args, "-an")
	}
	args = append(args, "-movflags", "+faststart", output)
	cmd := exec.CommandContext(ctx, ffmpegBinary(), args...)
	if logs, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("合成视频音轨失败：%w %s", err, truncateRunes(strings.TrimSpace(string(logs)), 240))
	}
	return nil
}

func cloneCutsMatch(planned []cloneSceneInput, detected []cloneClipRange) bool {
	detectedIndex := 0
	for index, scene := range planned {
		if index+1 < len(planned) && planned[index+1].ContinuesShot {
			continue
		}
		if detectedIndex >= len(detected) || math.Abs(scene.End-detected[detectedIndex].End) > 0.4 {
			return false
		}
		detectedIndex++
	}
	return detectedIndex == len(detected)
}

func (s *Server) pollDirectCloneVideo(ctx context.Context, jobID uint, provider ai.Provider, taskID string) ([]byte, error) {
	pollCtx, cancel := context.WithTimeout(ctx, 25*time.Minute)
	defer cancel()
	for {
		if err := s.ensureJobRunning(jobID); err != nil {
			return nil, err
		}
		status, err := ai.PollVideo(pollCtx, provider, ai.VideoTask{ID: taskID})
		if err != nil {
			return nil, err
		}
		switch status.State {
		case "succeeded":
			data, _, err := ai.Download(pollCtx, status.URL)
			return data, err
		case "failed", "cancelled", "expired":
			return nil, fmt.Errorf("供应商任务结束：%s", status.State)
		}
		select {
		case <-pollCtx.Done():
			return nil, pollCtx.Err()
		case <-time.After(10 * time.Second):
		}
	}
}

func (s *Server) storeCloneVideoFile(ctx context.Context, path, prefix string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	key := newObjectKey(prefix, ".mp4")
	err = s.putObject(ctx, key, file, info.Size(), "video/mp4")
	return key, err
}
