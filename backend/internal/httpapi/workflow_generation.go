package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"gorm.io/gorm"

	"sparkstudio/backend/internal/models"
)

type workflowGeneration struct {
	Tool            string `json:"tool,omitempty"`
	ModelID         string `json:"modelId"`
	Prompt          string `json:"prompt"`
	Count           int    `json:"count"`
	Duration        int    `json:"duration,omitempty"`
	ReferenceIDs    []uint `json:"referenceIds,omitempty"`
	Ratio           string `json:"ratio,omitempty"`
	Resolution      string `json:"resolution,omitempty"`
	PrintBackground string `json:"printBackground,omitempty"`
	SourceURL       string `json:"sourceUrl,omitempty"`
	ProductID       uint   `json:"productId,omitempty"`
	TargetPlatform  string `json:"targetPlatform,omitempty"`
}

func (settings workflowGeneration) cloneMode() string {
	switch settings.Tool {
	case "clone_photo":
		return "photo"
	case "clone_video":
		return "video"
	default:
		return ""
	}
}

func workflowReferenceLimits(tool string) (int, int) {
	switch tool {
	case "image", "article":
		return 0, 4
	case "video":
		return 0, 1
	case "virtual_try_on":
		return 2, 2
	case "apparel_set":
		return 1, 3
	case "product", "image_variation", "scene_variation", "pose_variation", "print_extract", "product_retouch":
		return 1, 1
	default:
		return 0, 0
	}
}

func (settings *workflowGeneration) validate() error {
	settings.Tool = strings.TrimSpace(settings.Tool)
	if settings.Tool == "" {
		settings.Tool = "image"
	}
	switch settings.Tool {
	case "image", "video", "product", "article", "image_variation", "scene_variation", "pose_variation",
		"print_extract", "virtual_try_on", "apparel_set", "product_retouch", "clone_photo", "clone_video":
	default:
		return errors.New("请选择支持自动运行的创作类型")
	}
	settings.ModelID = strings.TrimSpace(settings.ModelID)
	settings.Prompt = strings.TrimSpace(settings.Prompt)
	if settings.ModelID == "" || strings.HasPrefix(settings.ModelID, "custom:") || utf8.RuneCountInString(settings.ModelID) > 120 {
		return errors.New("请选择可用的平台模型")
	}
	if (toolRequiresPrompt(settings.Tool) && settings.Prompt == "") || utf8.RuneCountInString(settings.Prompt) > 4000 {
		return errors.New("请填写该工具所需的提示词，最多 4000 字")
	}
	if settings.cloneMode() == "" {
		settings.SourceURL, settings.ProductID, settings.TargetPlatform = "", 0, ""
	} else {
		settings.SourceURL = strings.TrimSpace(settings.SourceURL)
		if _, err := workflowSourcePlatform(settings.SourceURL); err != nil {
			return err
		}
		if settings.Tool == "clone_video" && settings.ProductID == 0 {
			return errors.New("视频复刻需要选择带参考图的目标商品")
		}
		if utf8.RuneCountInString(settings.Prompt) > 2000 {
			return errors.New("复刻补充要求最多 2000 字")
		}
		if settings.Tool == "clone_photo" {
			settings.TargetPlatform = defaultStr(settings.TargetPlatform, "xiaohongshu")
			if !containsString([]string{"xiaohongshu", "douyin", "general"}, settings.TargetPlatform) {
				return errors.New("请选择支持的图文目标平台")
			}
		}
	}
	least, most := workflowReferenceLimits(settings.Tool)
	if len(settings.ReferenceIDs) < least || len(settings.ReferenceIDs) > most {
		return fmt.Errorf("当前创作类型需要选择 %d–%d 张参考图", least, most)
	}
	references := map[uint]bool{}
	for _, id := range settings.ReferenceIDs {
		if id == 0 || references[id] {
			return errors.New("请选择有效且互不重复的参考图")
		}
		references[id] = true
	}
	switch settings.Tool {
	case "video", "product", "clone_video":
		if settings.Duration < 4 || settings.Duration > 15 {
			return errors.New("视频时长应为 4–15 秒")
		}
		settings.Count = 1
		settings.Resolution = defaultStr(settings.Resolution, "720p")
		settings.Ratio = defaultStr(settings.Ratio, "9:16")
		if !containsString([]string{"480p", "720p", "1080p"}, settings.Resolution) {
			return errors.New("请选择支持的视频分辨率")
		}
	case "article", "print_extract", "virtual_try_on":
		settings.Count, settings.Duration, settings.Resolution = 1, 1, ""
	case "apparel_set":
		if settings.Count < 6 || settings.Count > 9 {
			return errors.New("服装套图应生成 6–9 张")
		}
		settings.Duration, settings.Resolution = 1, ""
	default:
		maximum := 4
		if settings.Tool == "clone_photo" {
			maximum = cloneMaxPhotoPages
		}
		if settings.Count < 1 || settings.Count > maximum {
			return fmt.Errorf("生成数量应为 1–%d 张", maximum)
		}
		settings.Duration, settings.Resolution = 1, ""
	}
	if settings.Ratio != "" && !containsString([]string{"1:1", "3:4", "4:3", "9:16", "16:9"}, settings.Ratio) {
		return errors.New("请选择支持的画幅")
	}
	if settings.Tool == "print_extract" {
		settings.PrintBackground = defaultStr(settings.PrintBackground, "transparent")
		if settings.PrintBackground != "transparent" && settings.PrintBackground != "white" {
			return errors.New("请选择透明或纯白印花背景")
		}
	}
	return nil
}

func workflowSourcePlatform(value string) (string, error) {
	parsed, err := url.Parse(value)
	if err == nil && len(value) <= 512 && parsed.Scheme == "https" && parsed.User == nil &&
		parsed.Port() == "" && strings.Trim(parsed.Path, "/") != "" {
		host := strings.ToLower(parsed.Hostname())
		for _, domain := range []struct{ name, platform string }{
			{"douyin.com", "douyin"}, {"xiaohongshu.com", "xiaohongshu"}, {"xhslink.com", "xiaohongshu"}, {"tiktok.com", "tiktok"},
		} {
			if host == domain.name || strings.HasSuffix(host, "."+domain.name) {
				return domain.platform, nil
			}
		}
	}
	return "", errors.New("请填写抖音、小红书或 TikTok 的 HTTPS 作品链接")
}

func (s *Server) workflowModel(userID uint, tool, modelID string, checkChannel bool) (*models.ProviderModel, string, error) {
	selectionTool := tool
	if tool == "clone_analyze" {
		selectionTool = "article"
	}
	model, _, _, err := s.resolveStudioModel(userID, "platform", modelID, selectionTool)
	if err != nil {
		return nil, "", err
	}
	if model == nil || (modelID != "" && model.ModelID != modelID) {
		return nil, "", errors.New("所选平台模型已不可用，请重新选择")
	}
	provider, _, err := s.jobProvider(models.StudioJob{
		OwnerUserID: userID, ProviderID: model.ProviderID, ModelID: model.ModelID, ModelSource: "platform", Tool: tool,
	})
	if err != nil {
		return nil, "", err
	}
	if checkChannel && strings.TrimSpace(provider.APIKey) == "" {
		return nil, "", errors.New("所选模型的供应商配置不可用")
	}
	if tool == "clone_video" && (!cloneArkProtocol(provider.Protocol) || !strings.Contains(strings.ToLower(model.ModelID), "seedance")) {
		return nil, "", errors.New("视频复刻需要使用火山方舟 Seedance 模型")
	}
	if tool == "video" || tool == "product" {
		protocol := strings.ToLower(strings.TrimSpace(provider.Protocol))
		if !cloneArkProtocol(protocol) && !containsString([]string{"minimax", "kling", "qwen", "aliyun", "dashscope"}, protocol) {
			return nil, "", errors.New("所选供应商尚未接入视频执行器")
		}
		if checkChannel && protocol == "kling" && strings.TrimSpace(provider.SecretKey) == "" {
			return nil, "", errors.New("可灵模型需配置完整的 API 凭据")
		}
	}
	return model, provider.Protocol, nil
}

func (s *Server) validateWorkflowMedia(db *gorm.DB, ownerID uint, settings *workflowGeneration, model *models.ProviderModel) error {
	if len(settings.ReferenceIDs) > 0 {
		limit := model.MaxRefImages
		if limit < 1 {
			limit = 4
		}
		if len(settings.ReferenceIDs) > limit {
			return fmt.Errorf("所选模型最多支持 %d 张参考图", limit)
		}
		var count int64
		if err := db.Model(&models.Asset{}).Where("owner_user_id = ? AND kind = ? AND object_key <> '' AND id IN ?",
			ownerID, "image", settings.ReferenceIDs).Count(&count).Error; err != nil {
			return err
		}
		if count != int64(len(settings.ReferenceIDs)) {
			return errors.New("参考图缺失，请重新选择个人资产库中的图片")
		}
	}
	if settings.ProductID != 0 {
		var product models.Product
		if err := db.Preload("Images", "url <> ''").Where("owner_user_id = ?", ownerID).First(&product, settings.ProductID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return errors.New("目标商品已不存在，请重新选择")
			}
			return err
		}
		if len(product.Images) == 0 {
			return errors.New("目标商品需要至少一张参考图")
		}
	}
	return nil
}

func (s *Server) workflowGenerationCost(ownerID uint, settings *workflowGeneration, checkChannel bool) (int64, error) {
	model, protocol, err := s.workflowModel(ownerID, settings.Tool, settings.ModelID, checkChannel)
	if err != nil {
		return 0, err
	}
	if err := s.validateWorkflowMedia(s.DB, ownerID, settings, model); err != nil {
		return 0, err
	}
	if capabilityForTool(settings.Tool) == "video" {
		if err := validateWorkflowVideoModel(settings, model.ModelID, protocol); err != nil {
			return 0, err
		}
	}
	if settings.cloneMode() == "" {
		return studioGenerationCredits(model, settings.Tool, settings.Resolution, settings.Count, settings.Duration), nil
	}
	analysis, _, err := s.workflowModel(ownerID, "clone_analyze", "", checkChannel)
	if err != nil {
		return 0, fmt.Errorf("复刻需要平台理解模型：%w", err)
	}
	return modelUnitCredits(analysis, "") + workflowCloneCredits(model, settings.Resolution, settings.Count, settings.Duration), nil
}

func validateWorkflowVideoModel(settings *workflowGeneration, modelID, protocol string) error {
	modelID = strings.ReplaceAll(strings.ToLower(modelID), ".", "-")
	durations := []int{5, 10}
	resolutions := []string{"480p", "720p", "1080p"}
	switch {
	case strings.Contains(modelID, "seedance-2-5"):
		durations = []int{4, 5, 6, 8, 10, 12, 15}
		if strings.Contains(modelID, "flash") {
			resolutions = resolutions[:2]
		}
	case strings.Contains(modelID, "seedance-2-0"):
		durations = []int{4, 5, 8, 10, 15}
		if strings.Contains(modelID, "fast") || strings.Contains(modelID, "mini") {
			resolutions = resolutions[:2]
		}
	case settings.Tool == "clone_video":
		durations = []int{5, 10, 15}
		resolutions = []string{"720p"}
	case protocol == "minimax" || strings.Contains(modelID, "hailuo"):
		durations = []int{6, 10}
		resolutions = resolutions[1:]
	case protocol == "kling" || strings.Contains(modelID, "kling"):
		resolutions = resolutions[1:]
	}
	if !containsString(resolutions, settings.Resolution) {
		return fmt.Errorf("所选模型不支持 %s，请调整分辨率", settings.Resolution)
	}
	for _, duration := range durations {
		if settings.Duration == duration {
			return nil
		}
	}
	return fmt.Errorf("所选模型不支持 %d 秒，请调整视频时长", settings.Duration)
}

func (settings workflowGeneration) studioParams() map[string]interface{} {
	params := map[string]interface{}{"count": settings.Count, "duration": settings.Duration, "resolution": settings.Resolution}
	if settings.Ratio != "" {
		params["ratio"] = settings.Ratio
	}
	if settings.Tool == "print_extract" {
		params["printBackground"] = settings.PrintBackground
	}
	references := make([]map[string]interface{}, 0, len(settings.ReferenceIDs))
	for index, id := range settings.ReferenceIDs {
		role := "source"
		switch settings.Tool {
		case "video", "product":
			role = "first_frame"
		case "virtual_try_on":
			role = []string{"try_on_person", "try_on_garment"}[index]
		case "apparel_set":
			role = []string{"apparel_front", "apparel_back", "apparel_model"}[index]
		}
		references = append(references, map[string]interface{}{"id": strconv.FormatUint(uint64(id), 10), "kind": "image", "role": role})
	}
	params["references"] = references
	return params
}

func (s *Server) queueWorkflowJob(tx *gorm.DB, run *models.WorkflowRun, model *models.ProviderModel, tool, name, prompt string,
	params map[string]interface{}, credits int64, jobColumn string) error {
	params["workflowRunId"] = run.ID
	encoded, err := json.Marshal(params)
	if err != nil {
		return err
	}
	job := models.StudioJob{
		OwnerUserID: run.OwnerUserID, Tool: tool, ToolName: name, ModelSource: "platform",
		ModelID: model.ModelID, ModelLabel: model.DisplayName, ProviderID: model.ProviderID, Prompt: prompt,
		ParamsJSON: string(encoded), Status: "queued", CreditsCharged: credits,
	}
	err = tx.Transaction(func(childTx *gorm.DB) error {
		if err := childTx.Create(&job).Error; err != nil {
			return err
		}
		return s.reserveCredits(childTx, run.OwnerUserID, credits, jobBizType(tool), fmt.Sprint(job.ID), "流水线任务预冻结")
	})
	if errors.Is(err, errInsufficientCredits) {
		return finishWorkflowRun(tx, run, "可用积分不足，当前步骤未提交")
	}
	if err != nil {
		return err
	}
	return tx.Model(run).Updates(map[string]interface{}{"status": "running", jobColumn: job.ID}).Error
}

func workflowCloneCredits(model *models.ProviderModel, resolution string, count, duration int) int64 {
	unit := modelUnitCredits(model, resolution)
	if model.Unit == "秒" {
		return unit * int64(duration)
	}
	return unit * int64(count)
}

func (s *Server) advanceWorkflowAnalysis(tx *gorm.DB, run *models.WorkflowRun, settings *workflowGeneration) error {
	if settings == nil || settings.cloneMode() == "" {
		return finishWorkflowRun(tx, run, "缺少复刻解析配置")
	}
	if run.AnalysisJobID == 0 {
		model, _, err := s.workflowModel(run.OwnerUserID, "clone_analyze", "", true)
		if err != nil {
			return finishWorkflowRun(tx, run, err.Error())
		}
		platform, err := workflowSourcePlatform(settings.SourceURL)
		if err != nil {
			return finishWorkflowRun(tx, run, err.Error())
		}
		params := map[string]interface{}{
			"sourceUrl": settings.SourceURL, "platform": platform, "mode": settings.cloneMode(), "targetBrief": settings.Prompt,
			"productId": settings.ProductID, "imageCount": settings.Count, "targetPlatform": settings.TargetPlatform,
		}
		return s.queueWorkflowJob(tx, run, model, "clone_analyze", "流水线 · 爆款结构解析", truncateRunes(settings.SourceURL, 80),
			params, modelUnitCredits(model, ""), "analysis_job_id")
	}
	var analysis models.StudioJob
	if err := tx.Where("owner_user_id = ? AND tool = ?", run.OwnerUserID, "clone_analyze").First(&analysis, run.AnalysisJobID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return finishWorkflowRun(tx, run, "复刻解析任务已被删除")
		}
		return err
	}
	switch analysis.Status {
	case "succeeded":
		return tx.Model(run).Updates(map[string]interface{}{"stage": "generate", "credits_used": analysis.CreditsCharged}).Error
	case "failed", "cancelled":
		return finishWorkflowRun(tx, run, firstNonEmptyText(analysis.ErrorMessage, "复刻解析未完成"))
	default:
		return nil
	}
}

func (s *Server) workflowCloneRender(tx *gorm.DB, run *models.WorkflowRun, settings *workflowGeneration,
	model *models.ProviderModel, protocol string) (string, map[string]interface{}, int64, error) {
	var analysis models.StudioJob
	if err := tx.Where("owner_user_id = ? AND tool = ? AND status = ?", run.OwnerUserID, "clone_analyze", "succeeded").
		First(&analysis, run.AnalysisJobID).Error; err != nil {
		return "", nil, 0, errors.New("找不到已完成的复刻解析")
	}
	var result struct {
		Result struct {
			Title       string        `json:"title"`
			Scenes      []interface{} `json:"scenes"`
			SourceTitle string        `json:"sourceTitle"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(analysis.ParamsJSON), &result); err != nil {
		return "", nil, 0, errors.New("复刻解析结果无法读取")
	}
	request := cloneRenderReq{Duration: settings.Duration, Params: map[string]interface{}{
		"analysisJobId": int(run.AnalysisJobID), "productId": int(settings.ProductID), "scenes": result.Result.Scenes,
		"resolution": settings.Resolution,
	}}
	if err := s.prepareCloneRender(run.OwnerUserID, &request, settings.cloneMode(), protocol, model.ModelID); err != nil {
		return "", nil, 0, err
	}
	productName := ""
	if settings.ProductID != 0 {
		productName, _ = cloneProductSummary(s, run.OwnerUserID, settings.ProductID)
	}
	request.Params["count"], request.Params["duration"] = request.Count, request.Duration
	request.Params["title"] = firstNonEmptyText(result.Result.Title, result.Result.SourceTitle)
	request.Params["platform"], request.Params["productName"] = request.Platform, productName
	return request.Prompt, request.Params, workflowCloneCredits(model, settings.Resolution, request.Count, request.Duration), nil
}
