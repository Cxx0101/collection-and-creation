package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"sparkstudio/backend/internal/ai"
	"sparkstudio/backend/internal/models"
)

var toolDisplayNames = map[string]string{
	"image": "图片生成", "video": "视频生成", "product": "产品图生视频", "article": "公众号文章",
	"clone_analyze":   "爆款结构解析",
	"image_variation": "相似图裂变", "similar": "相似图裂变",
	"scene_variation": "场景裂变", "pose_variation": "姿势裂变",
	"print_extract": "印花提取", "virtual_try_on": "AI 穿衣", "apparel_set": "服装套图",
	"product_retouch": "商品精修", "image_inpaint": "涂抹局部重绘", "image_erase": "涂抹局部消除",
}

type studioJobReq struct {
	Tool        string                 `json:"tool"`
	ToolName    string                 `json:"toolName"`
	ModelSource string                 `json:"modelSource"`
	ModelID     string                 `json:"modelId"`
	ModelLabel  string                 `json:"modelLabel"`
	Prompt      string                 `json:"prompt"`
	Params      map[string]interface{} `json:"params"`
	Count       int                    `json:"count"`
	Duration    int                    `json:"duration"`
	SkillID     uint                   `json:"skillId"`
}

func (s *Server) CreateStudioJob(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8<<20)
	var req studioJobReq
	if err := c.ShouldBindJSON(&req); err != nil {
		FailBind(c, err, "创作任务请求参数格式错误")
		return
	}
	if err := validateStudioMaskRequest(c, &req); err != nil {
		Fail(c, 400, err.Error())
		return
	}
	req.Tool = strings.TrimSpace(req.Tool)
	if _, ok := toolDisplayNames[req.Tool]; !ok {
		Fail(c, 400, "不支持的创作能力")
		return
	}
	if req.Tool == "clone_analyze" {
		Fail(c, 400, "请从爆款复刻工作台发起结构解析")
		return
	}
	if toolRequiresPrompt(req.Tool) && strings.TrimSpace(req.Prompt) == "" {
		Fail(c, 400, "请填写创作提示词或需求描述")
		return
	}
	if req.Count < 1 {
		req.Count = 1
	}
	if req.Count > 20 {
		req.Count = 20
	}
	if req.Duration < 1 {
		req.Duration = 15
	}
	if req.Duration > 60 {
		req.Duration = 60
	}
	u := CurrentUser(c)
	if req.Tool == "image_inpaint" || req.Tool == "image_erase" {
		req.Count = 1
		if req.Params == nil {
			req.Params = map[string]interface{}{}
		}
		req.Params["count"] = 1
	}
	modelSource := req.ModelSource
	if modelSource == "" {
		modelSource = "platform"
	}
	model, custom, protocol, err := s.resolveStudioModel(u.ID, modelSource, req.ModelID, req.Tool)
	if err != nil {
		Fail(c, 400, err.Error())
		return
	}
	modelLabel := req.ModelLabel
	if modelLabel == "" {
		modelLabel = model.DisplayName
	}
	if custom != nil {
		modelSource = "custom"
	}
	estimated := studioGenerationCredits(model, req.Tool, studioResolution(req.Params), req.Count, req.Duration)
	if u.Credits < estimated {
		Fail(c, 400, fmt.Sprintf("可用积分不足，本次预计需要 %d 积分", estimated))
		return
	}

	paramsCopy := req.Params
	if paramsCopy == nil {
		paramsCopy = map[string]interface{}{}
	}
	paramsCopy["count"] = req.Count
	paramsCopy["duration"] = req.Duration
	paramsCopy["skillId"] = req.SkillID
	if req.Tool == "image_inpaint" || req.Tool == "image_erase" {
		req.Count = 1
		paramsCopy["count"] = 1
		rawReferences, _ := paramsCopy["references"].([]interface{})
		if len(rawReferences) != 1 {
			Fail(c, 400, "局部处理只能选择一张原图")
			return
		}
		mapping, _ := rawReferences[0].(map[string]interface{})
		assetID, _ := strconv.ParseUint(firstText(mapping["id"], mapping["assetId"]), 10, 64)
		var source models.Asset
		if assetID == 0 {
			Fail(c, 400, "请先从个人资产库选择一张原图")
			return
		}
		if err := s.DB.Where("id = ? AND owner_user_id = ? AND kind = ?", assetID, u.ID, "image").First(&source).Error; errors.Is(err, gorm.ErrRecordNotFound) {
			Fail(c, 400, "请先从个人资产库选择一张原图")
			return
		} else if err != nil {
			FailWithError(c, http.StatusServiceUnavailable, "读取原图资产失败", err)
			return
		}
		if !ai.ProtocolSupportsMask(protocol) {
			Fail(c, 400, "当前模型接口不支持遮罩局部编辑，请改用 OpenAI 图片编辑协议的模型")
			return
		}
		reader, err := s.openObject(c.Request.Context(), source.ObjectKey)
		if err != nil {
			FailWithError(c, 400, "原图不可读取，请重新上传", err)
			return
		}
		data, err := io.ReadAll(io.LimitReader(reader, 20<<20+1))
		_ = reader.Close()
		if err != nil || len(data) == 0 || len(data) > 20<<20 {
			FailWithError(c, 400, "原图不可用或超过 20 MB", err)
			return
		}
		sourceImage, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			FailWithError(c, 400, "局部处理暂支持 JPG 或 PNG 原图", err)
			return
		}
		if _, err := s.prepareStudioMask(c.Request.Context(), u.ID, paramsCopy, sourceImage); err != nil {
			Fail(c, 400, err.Error())
			return
		}
		paramsCopy["sourceWidth"] = sourceImage.Bounds().Dx()
		paramsCopy["sourceHeight"] = sourceImage.Bounds().Dy()
	}
	paramsJSON, err := json.Marshal(paramsCopy)
	if err != nil {
		FailWithError(c, 500, "创作参数序列化失败", err)
		return
	}
	toolName := req.ToolName
	if toolName == "" {
		toolName = toolDisplayNames[req.Tool]
	}
	job := models.StudioJob{
		OwnerUserID: u.ID, Tool: req.Tool, ToolName: toolName,
		ModelSource: modelSource, ModelID: req.ModelID, ModelLabel: modelLabel,
		Prompt: req.Prompt, ParamsJSON: string(paramsJSON), Status: "queued",
		CreditsCharged: estimated, ResultCount: 0,
	}
	if modelSource == "platform" && model != nil {
		job.ModelID = model.ModelID
		job.ProviderID = model.ProviderID
	}
	if custom != nil {
		job.ModelID = model.ModelID
		job.UserProviderID = custom.ID
		job.ModelSource = "custom"
	}

	err = s.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&job).Error; err != nil {
			return err
		}
		if estimated > 0 {
			if err := s.reserveCredits(tx, u.ID, estimated, jobBizType(req.Tool), fmt.Sprint(job.ID), fmt.Sprintf("%s任务预冻结", toolName)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, errInsufficientCredits) {
			Fail(c, 400, "可用积分不足")
		} else {
			FailWithError(c, 500, "创作任务创建失败", err)
		}
		return
	}

	if err := s.DB.First(&job, job.ID).Error; err != nil {
		FailWithError(c, 500, "任务已创建，但读取任务详情失败", err)
		return
	}
	var user models.User
	if err := s.DB.First(&user, u.ID).Error; err != nil {
		FailWithError(c, 500, "任务已创建，但读取积分余额失败", err)
		return
	}
	OK(c, gin.H{"job": job, "user": user})
}

func toolRequiresPrompt(tool string) bool {
	switch tool {
	case "image", "video", "product", "article", "image_inpaint":
		return true
	default:
		return false
	}
}

func (s *Server) ListStudioJobs(c *gin.Context) {
	u := CurrentUser(c)
	q := s.DB.Where("owner_user_id = ?", u.ID)
	if v := c.Query("status"); v != "" && v != "all" {
		q = q.Where("status = ?", v)
	}
	var list []models.StudioJob
	if err := q.Order("id desc").Limit(80).Find(&list).Error; err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "创作任务列表加载失败", err)
		return
	}
	OK(c, list)
}

func canDeleteStudioJob(status string) bool {
	switch status {
	case "succeeded", "failed", "cancelled":
		return true
	default:
		return false
	}
}

func (s *Server) GetStudioJob(c *gin.Context) {
	u := CurrentUser(c)
	var job models.StudioJob
	if err := s.DB.Where("id = ? AND owner_user_id = ?", IDParam(c, "id"), u.ID).First(&job).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		Fail(c, 404, "任务不存在")
		return
	} else if err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "读取创作任务失败", err)
		return
	}
	var assets []models.Asset
	if err := s.DB.Where("job_id = ? AND owner_user_id = ?", job.ID, u.ID).Order("id asc").Find(&assets).Error; err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "读取创作产物失败", err)
		return
	}
	s.resolveAssetURLs(assets)
	var params map[string]interface{}
	if job.ParamsJSON != "" {
		if err := json.Unmarshal([]byte(job.ParamsJSON), &params); err != nil {
			FailWithError(c, http.StatusInternalServerError, "创作任务参数数据损坏", err)
			return
		}
	}
	result := gin.H{"job": job, "assets": assets, "params": params}
	if c.Query("includeReferences") == "1" {
		references, err := s.studioJobReuseReferences(u.ID, params)
		if err != nil {
			FailWithError(c, 500, "读取原任务参考素材失败", err)
			return
		}
		result["references"] = references
	}
	OK(c, result)
}

func (s *Server) studioJobReuseReferences(ownerID uint, params map[string]interface{}) ([]*models.Asset, error) {
	raw, _ := params["references"].([]interface{})
	raw = raw[:min(len(raw), 20)]
	references := make([]*models.Asset, len(raw))
	if len(raw) == 0 {
		return references, nil
	}
	orderedIDs := make([]uint64, len(raw))
	queryIDs := make([]uint64, 0, len(raw))
	for index, entry := range raw {
		slot, _ := entry.(map[string]interface{})
		id, _ := strconv.ParseUint(firstText(slot["id"], slot["assetId"]), 10, 64)
		orderedIDs[index] = id
		if id > 0 {
			queryIDs = append(queryIDs, id)
		}
	}
	if len(queryIDs) == 0 {
		return references, nil
	}
	var rows []models.Asset
	if err := s.DB.Where("owner_user_id = ? AND id IN ?", ownerID, queryIDs).Find(&rows).Error; err != nil {
		return nil, err
	}
	s.resolveAssetURLs(rows)
	byID := make(map[uint64]*models.Asset, len(rows))
	for index := range rows {
		asset := &rows[index]
		if asset.URL != "" && (asset.Kind == "image" || asset.Kind == "video") {
			byID[uint64(asset.ID)] = asset
		}
	}
	for index, id := range orderedIDs {
		references[index] = byID[id]
	}
	return references, nil
}

func (s *Server) DeleteStudioJob(c *gin.Context) {
	u := CurrentUser(c)
	var job models.StudioJob
	if err := s.DB.Where("id = ? AND owner_user_id = ?", IDParam(c, "id"), u.ID).First(&job).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		Fail(c, 404, "任务不存在")
		return
	} else if err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "读取创作任务失败", err)
		return
	}
	if !canDeleteStudioJob(job.Status) {
		Fail(c, 409, "任务仍在运行中，无法删除")
		return
	}
	var activeWorkflows int64
	if err := s.DB.Model(&models.WorkflowRun{}).
		Where("owner_user_id = ? AND status IN ? AND (studio_job_id = ? OR analysis_job_id = ?)",
			u.ID, []string{"queued", "running"}, job.ID, job.ID).Count(&activeWorkflows).Error; err != nil {
		FailWithError(c, 500, "核对流水线状态失败", err)
		return
	}
	if activeWorkflows > 0 {
		Fail(c, 409, "此任务所属的流水线仍在运行，请等待本轮结束")
		return
	}
	result := s.DB.Where(
		"id = ? AND owner_user_id = ? AND status IN ?",
		job.ID, u.ID, []string{"succeeded", "failed", "cancelled"},
	).Delete(&models.StudioJob{})
	if result.Error != nil {
		FailWithError(c, 500, "任务删除失败", result.Error)
		return
	}
	if result.RowsAffected == 0 {
		Fail(c, 409, "任务状态已变化，请刷新后重试")
		return
	}
	OK(c, gin.H{"deleted": true})
}

func studioToolCapability(tool string) string {
	switch tool {
	case "video", "product", "clone_video":
		return "video"
	case "article":
		return "understanding"
	default:
		return "image"
	}
}

func (s *Server) resolveStudioModel(userID uint, source, modelID, tool string) (*models.ProviderModel, *models.UserProviderConfig, string, error) {
	capability := studioToolCapability(tool)
	if source == "custom" || strings.HasPrefix(modelID, "custom:") {
		return s.resolveUserProviderModel(userID, modelID, capability)
	}
	var providers []models.ProviderConfig
	if err := s.DB.Preload("Models").Where("enabled = ?", true).Order("sort_order asc, id asc").Find(&providers).Error; err != nil {
		return nil, nil, "", fmt.Errorf("读取平台模型配置失败：%w", err)
	}
	var fallback *models.ProviderModel
	var fallbackProtocol string
	preferredModelID := ""
	switch capability {
	case "image":
		preferredModelID = s.Setting("models.defaultImage", "")
	case "understanding":
		preferredModelID = s.Setting("models.defaultUnderstanding", "")
	}
	var preferred *models.ProviderModel
	preferredProtocol := ""
	explicitMismatch := false
	for i := range providers {
		for j := range providers[i].Models {
			m := &providers[i].Models[j]
			if !m.Enabled {
				continue
			}
			if fallback == nil && m.Capability == capability {
				fallback = m
				fallbackProtocol = providers[i].Provider
			}
			if preferred == nil && preferredModelID != "" && m.ModelID == preferredModelID && m.Capability == capability {
				preferred = m
				preferredProtocol = providers[i].Provider
			}
			if modelID != "" && m.ModelID == modelID {
				if m.Capability == capability {
					return m, nil, providers[i].Provider, nil
				}
				explicitMismatch = true
			}
		}
	}
	if modelID != "" && source != "custom" {
		if explicitMismatch {
			return nil, nil, "", errors.New("所选模型能力与当前创作区不匹配")
		}
		return nil, nil, "", errors.New("所选模型已下架或不可用，请重新选择")
	}
	if preferred != nil {
		return preferred, nil, preferredProtocol, nil
	}
	if fallback != nil {
		return fallback, nil, fallbackProtocol, nil
	}
	return nil, nil, "", errors.New("后台尚未配置适用于该能力的平台模型")
}

func jobBizType(tool string) string {
	switch tool {
	case "video", "product", "clone_video":
		return "video_generate"
	case "article", "clone_analyze":
		return "understanding"
	case "clone_photo":
		return "image_generate"
	default:
		return "image_generate"
	}
}

func resultCount(tool string, count int) int {
	if tool == "article" {
		return 1
	}
	if tool == "video" || tool == "product" {
		return 1
	}
	if count < 1 {
		count = 1
	}
	return count
}

func buildGeneratedAssets(userID uint, job models.StudioJob, req studioJobReq) []models.Asset {
	n := resultCount(req.Tool, req.Count)
	base := strings.TrimSpace(req.Prompt)
	if base == "" {
		base = toolDisplayNames[req.Tool]
	}
	base = truncateRunes(base, 36)
	kind := "image"
	if req.Tool == "video" || req.Tool == "product" {
		kind = "video"
	}
	if req.Tool == "article" {
		kind = "markdown"
	}
	nowSeed := int(job.ID % 6)
	assets := make([]models.Asset, 0, n)
	for i := 0; i < n; i++ {
		ext := ".png"
		source := toolDisplayNames[req.Tool]
		if kind == "video" {
			ext = ".mp4"
		} else if kind == "markdown" {
			ext = ".md"
		}
		name := fmt.Sprintf("%s_%s%02d%s", base, strings.ReplaceAll(job.ToolName, " ", ""), i+1, ext)
		if n == 1 {
			name = base + "_" + strings.ReplaceAll(job.ToolName, " ", "") + ext
		}
		assets = append(assets, models.Asset{
			OwnerUserID: userID, JobID: job.ID, Name: name, Kind: kind, Source: source,
			Size: map[string]string{"image": "2.4 MB", "video": "12.6 MB", "markdown": "18 KB"}[kind],
			Seed: (nowSeed + i) % 6,
		})
	}
	return assets
}

func truncateRunes(v string, max int) string {
	r := []rune(strings.TrimSpace(v))
	if len(r) <= max {
		return string(r)
	}
	return string(r[:max])
}
