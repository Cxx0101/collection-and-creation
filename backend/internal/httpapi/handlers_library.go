package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"sparkstudio/backend/internal/models"
)

type skillReq struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Content     string `json:"content"`
}

func (s *Server) ListSkills(c *gin.Context) {
	u := CurrentUser(c)
	var list []models.Skill
	s.DB.Where("builtin = ? OR owner_user_id = ?", true, u.ID).Order("builtin desc, id asc").Find(&list)
	OK(c, list)
}

func (s *Server) CreateSkill(c *gin.Context) {
	var req skillReq
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Name) == "" {
		Fail(c, 400, "技能名称不能为空")
		return
	}
	if strings.TrimSpace(req.Content) == "" {
		Fail(c, 400, "技能内容不能为空")
		return
	}
	u := CurrentUser(c)
	row := models.Skill{OwnerUserID: u.ID, Name: strings.TrimSpace(req.Name), Description: req.Description, Content: req.Content}
	if err := s.DB.Create(&row).Error; err != nil {
		Fail(c, 500, "技能创建失败")
		return
	}
	OK(c, row)
}

func (s *Server) UpdateSkill(c *gin.Context) {
	var req skillReq
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Name) == "" {
		Fail(c, 400, "技能名称不能为空")
		return
	}
	u := CurrentUser(c)
	var row models.Skill
	if err := s.DB.Where("id = ? AND owner_user_id = ? AND builtin = ?", IDParam(c, "id"), u.ID, false).First(&row).Error; err != nil {
		Fail(c, 404, "个人技能不存在或不可编辑")
		return
	}
	row.Name, row.Description, row.Content = strings.TrimSpace(req.Name), req.Description, req.Content
	if err := s.DB.Save(&row).Error; err != nil {
		Fail(c, 500, "技能保存失败")
		return
	}
	OK(c, row)
}

func (s *Server) DeleteSkill(c *gin.Context) {
	u := CurrentUser(c)
	res := s.DB.Where("id = ? AND owner_user_id = ? AND builtin = ?", IDParam(c, "id"), u.ID, false).Delete(&models.Skill{})
	if res.RowsAffected == 0 {
		Fail(c, 404, "个人技能不存在或不可删除")
		return
	}
	OK(c, gin.H{"deleted": true})
}

type workflowReq struct {
	Name             string          `json:"name"`
	Schedule         string          `json:"schedule"`
	Enabled          bool            `json:"enabled"`
	Nodes            json.RawMessage `json:"nodes"`
	EstimatedCredits int             `json:"estimatedCredits"`
}

func (s *Server) ListWorkflows(c *gin.Context) {
	u := CurrentUser(c)
	var list []models.Workflow
	s.DB.Where("owner_user_id = ?", u.ID).Order("id desc").Find(&list)
	OK(c, list)
}

func (s *Server) CreateWorkflow(c *gin.Context) {
	var req workflowReq
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Name) == "" {
		Fail(c, 400, "流水线名称不能为空")
		return
	}
	if req.EstimatedCredits < 0 {
		req.EstimatedCredits = 0
	}
	u := CurrentUser(c)
	nodes := string(req.Nodes)
	if nodes == "" || nodes == "null" {
		nodes = `["trigger","collect","archive"]`
	}
	row := models.Workflow{
		OwnerUserID: u.ID, Name: strings.TrimSpace(req.Name), Schedule: req.Schedule,
		Enabled: req.Enabled, NodesJSON: nodes, EstimatedCredits: req.EstimatedCredits,
	}
	if err := s.DB.Create(&row).Error; err != nil {
		Fail(c, 500, "流水线创建失败")
		return
	}
	OK(c, row)
}

func (s *Server) UpdateWorkflow(c *gin.Context) {
	var req workflowReq
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Name) == "" {
		Fail(c, 400, "流水线名称不能为空")
		return
	}
	u := CurrentUser(c)
	var row models.Workflow
	if err := s.DB.Where("id = ? AND owner_user_id = ?", IDParam(c, "id"), u.ID).First(&row).Error; err != nil {
		Fail(c, 404, "流水线不存在")
		return
	}
	row.Name, row.Schedule, row.Enabled = strings.TrimSpace(req.Name), req.Schedule, req.Enabled
	row.EstimatedCredits = req.EstimatedCredits
	if len(req.Nodes) > 0 && string(req.Nodes) != "null" {
		row.NodesJSON = string(req.Nodes)
	}
	if err := s.DB.Save(&row).Error; err != nil {
		Fail(c, 500, "流水线保存失败")
		return
	}
	OK(c, row)
}

func (s *Server) DeleteWorkflow(c *gin.Context) {
	u := CurrentUser(c)
	res := s.DB.Where("id = ? AND owner_user_id = ?", IDParam(c, "id"), u.ID).Delete(&models.Workflow{})
	if res.RowsAffected == 0 {
		Fail(c, 404, "流水线不存在")
		return
	}
	OK(c, gin.H{"deleted": true})
}

func (s *Server) RunWorkflow(c *gin.Context) {
	u := CurrentUser(c)
	var row models.Workflow
	if err := s.DB.Where("id = ? AND owner_user_id = ?", IDParam(c, "id"), u.ID).First(&row).Error; err != nil {
		Fail(c, 404, "流水线不存在")
		return
	}
	if !row.Enabled {
		Fail(c, 400, "请先启用该流水线")
		return
	}
	job, user, err := s.enqueueWorkflow(u.ID, row, "manual")
	if err != nil {
		if errors.Is(err, errInsufficientCredits) {
			Fail(c, 400, "可用积分不足")
		} else {
			Fail(c, 400, err.Error())
		}
		return
	}
	OK(c, gin.H{"job": job, "user": user})
}

func (s *Server) ListCloneDrafts(c *gin.Context) {
	u := CurrentUser(c)
	var list []models.CloneDraft
	s.DB.Where("owner_user_id = ?", u.ID).Order("id desc").Find(&list)
	OK(c, list)
}

type cloneDraftReq struct {
	Title     string `json:"title"`
	SourceURL string `json:"sourceUrl"`
	Platform  string `json:"platform"`
	Status    string `json:"status"`
	Seed      int    `json:"seed"`
}

func (s *Server) CreateCloneDraft(c *gin.Context) {
	var req cloneDraftReq
	if err := c.ShouldBindJSON(&req); err != nil || (strings.TrimSpace(req.Title) == "" && strings.TrimSpace(req.SourceURL) == "") {
		Fail(c, 400, "请填写草稿标题或来源链接")
		return
	}
	if req.Title == "" {
		req.Title = "未命名复刻草稿"
	}
	if req.Status == "" {
		req.Status = "draft"
	}
	u := CurrentUser(c)
	row := models.CloneDraft{OwnerUserID: u.ID, Title: req.Title, SourceURL: req.SourceURL, Platform: req.Platform, Status: req.Status, Seed: req.Seed}
	if err := s.DB.Create(&row).Error; err != nil {
		Fail(c, 500, "复刻草稿保存失败")
		return
	}
	OK(c, row)
}

func (s *Server) UpdateCloneDraft(c *gin.Context) {
	var req cloneDraftReq
	if err := c.ShouldBindJSON(&req); err != nil {
		Fail(c, 400, "请求参数有误")
		return
	}
	u := CurrentUser(c)
	var row models.CloneDraft
	if err := s.DB.Where("id = ? AND owner_user_id = ?", IDParam(c, "id"), u.ID).First(&row).Error; err != nil {
		Fail(c, 404, "复刻草稿不存在")
		return
	}
	if req.Title != "" {
		row.Title = req.Title
	}
	if req.SourceURL != "" {
		row.SourceURL = req.SourceURL
	}
	if req.Platform != "" {
		row.Platform = req.Platform
	}
	if req.Status != "" {
		row.Status = req.Status
	}
	if req.Seed != 0 {
		row.Seed = req.Seed
	}
	s.DB.Save(&row)
	OK(c, row)
}

func (s *Server) DeleteCloneDraft(c *gin.Context) {
	u := CurrentUser(c)
	res := s.DB.Where("id = ? AND owner_user_id = ?", IDParam(c, "id"), u.ID).Delete(&models.CloneDraft{})
	if res.RowsAffected == 0 {
		Fail(c, 404, "复刻草稿不存在")
		return
	}
	OK(c, gin.H{"deleted": true})
}

type cloneAnalyzeReq struct {
	SourceURL      string `json:"sourceUrl"`
	Platform       string `json:"platform"`
	Mode           string `json:"mode"`
	Title          string `json:"title"`
	Summary        string `json:"summary"`
	ReferenceText  string `json:"referenceText,omitempty"`
	Product        string `json:"product"`
	ProductID      uint   `json:"productId"`
	AssetID        uint   `json:"assetId"`
	PhotoAssetIDs  []uint `json:"photoAssetIds,omitempty"`
	TargetBrief    string `json:"targetBrief,omitempty"`
	TargetPlatform string `json:"targetPlatform"`
	ImageCount     int    `json:"imageCount"`
}

type cloneAnalyzeScene struct {
	Index          int     `json:"index"`
	Time           string  `json:"time"`
	Start          float64 `json:"start,omitempty"`
	End            float64 `json:"end,omitempty"`
	Title          string  `json:"title"`
	Description    string  `json:"description"`
	Prompt         string  `json:"prompt"`
	Camera         string  `json:"camera,omitempty"`
	Layout         string  `json:"layout,omitempty"`
	ShootingSetup  string  `json:"shootingSetup,omitempty"`
	Lighting       string  `json:"lighting,omitempty"`
	TextLayout     string  `json:"textLayout,omitempty"`
	AIKeywords     string  `json:"aiKeywords,omitempty"`
	Production     string  `json:"production,omitempty"`
	OnscreenText   string  `json:"onscreenText,omitempty"`
	SourceFrameKey string  `json:"sourceFrameKey,omitempty"`
	SourceFrameURL string  `json:"sourceFrameUrl,omitempty"`
}

type cloneAnalyzeResult struct {
	Version           int                 `json:"version,omitempty"`
	SourceTitle       string              `json:"sourceTitle,omitempty"`
	SourceText        string              `json:"sourceText,omitempty"`
	ReferenceText     string              `json:"referenceText,omitempty"`
	TargetBrief       string              `json:"targetBrief,omitempty"`
	ProductText       string              `json:"productText,omitempty"`
	ProductImageKeys  []string            `json:"productImageKeys,omitempty"`
	EvidenceKeys      [][]string          `json:"evidenceKeys,omitempty"`
	PhotoStrategy     *clonePhotoStrategy `json:"photoStrategy,omitempty"`
	Title             string              `json:"title"`
	Platform          string              `json:"platform"`
	Mode              string              `json:"mode"`
	Summary           string              `json:"summary,omitempty"`
	Scenes            []cloneAnalyzeScene `json:"scenes"`
	Copywriting       []string            `json:"copywriting"`
	CaptionTitle      string              `json:"captionTitle,omitempty"`
	CaptionBody       string              `json:"captionBody,omitempty"`
	ModelNote         string              `json:"modelNote"`
	AnalyzedWithVideo bool                `json:"analyzedWithVideo"`
	SourceVideoKey    string              `json:"sourceVideoKey,omitempty"`
	SourceVideoName   string              `json:"sourceVideoName,omitempty"`
	SourceDuration    float64             `json:"sourceDuration,omitempty"`
	SourceRatio       string              `json:"sourceRatio,omitempty"`
	TargetPlatform    string              `json:"targetPlatform,omitempty"`
	SampledFrameCount int                 `json:"sampledFrameCount,omitempty"`
	SourceImageKeys   []string            `json:"sourceImageKeys,omitempty"`
	SourceImageURLs   []string            `json:"sourceImageUrls,omitempty"`
	SourceImageCount  int                 `json:"sourceImageCount,omitempty"`
	ProductRefCount   int                 `json:"productRefCount,omitempty"`
	TitleVariants     []string            `json:"titleVariants,omitempty"`
	Tags              []string            `json:"tags,omitempty"`
	Keywords          []string            `json:"keywords,omitempty"`
	Interaction       string              `json:"interaction,omitempty"`
}

func parseCloneAnalyzeResult(value, platform, mode string, expectedCount int) (cloneAnalyzeResult, error) {
	var parsed struct {
		cloneAnalyzeResult
		Shots []cloneAnalyzeScene `json:"shots"`
	}
	if err := decodeModelJSON(value, &parsed); err != nil {
		return cloneAnalyzeResult{}, err
	}
	result := parsed.cloneAnalyzeResult
	if len(result.Scenes) == 0 {
		result.Scenes = parsed.Shots
	}
	limit := cloneMaxShots
	if mode == "photo" {
		limit = cloneMaxPhotoPages
	}
	if expectedCount > 0 && len(result.Scenes) != expectedCount {
		return cloneAnalyzeResult{}, fmt.Errorf("模型返回 %d 项，原方案要求 %d 项，无法保持一一对应", len(result.Scenes), expectedCount)
	}
	if len(result.Scenes) == 0 || len(result.Scenes) > limit || (expectedCount == 0 && len(result.Scenes) < 3) {
		return cloneAnalyzeResult{}, errors.New("模型返回的方案项数无效")
	}
	for index := range result.Scenes {
		scene := &result.Scenes[index]
		if expectedCount > 0 && scene.Index != index+1 {
			return cloneAnalyzeResult{}, errors.New("模型返回的镜头或页面顺序与原方案不一致")
		}
		if strings.TrimSpace(scene.Description) == "" {
			return cloneAnalyzeResult{}, fmt.Errorf("第 %d 项缺少画面描述", index+1)
		}
		scene.Index = index + 1
		if mode == "photo" {
			scene.Time = fmt.Sprintf("第 %d 页", index+1)
			if expectedCount > 0 {
				for _, field := range []string{scene.Title, scene.Layout, scene.ShootingSetup, scene.Lighting, scene.TextLayout, scene.AIKeywords, scene.Prompt} {
					if strings.TrimSpace(field) == "" {
						return cloneAnalyzeResult{}, fmt.Errorf("第 %d 页缺少布局、布景、光影、排版或生图描述", index+1)
					}
				}
			}
		} else {
			scene.Title = defaultStr(scene.Title, fmt.Sprintf("镜头 %d", index+1))
			scene.Time = defaultStr(scene.Time, fmt.Sprintf("%d-%ds", index*3, (index+1)*3))
			scene.Production = cloneShotProduction(scene)
		}
	}
	if mode == "photo" && expectedCount > 0 {
		strategy := result.PhotoStrategy
		if strategy == nil || strings.TrimSpace(strategy.Cover.Headline) == "" || strategy.Cover.Layout == "" ||
			strategy.Hook == "" || strategy.StoryStructure == "" || strategy.Emotion == "" || strategy.VisualMechanism == "" || result.Summary == "" {
			return cloneAnalyzeResult{}, errors.New("图文方案缺少封面、原帖拆解或视觉策略")
		}
		strategy.Cover.Headline = truncateRunes(strings.TrimSpace(strategy.Cover.Headline), 15)
	}
	result.Title = defaultStr(result.Title, "复刻方案")
	result.Platform = platform
	result.Mode = mode
	if result.Copywriting == nil {
		result.Copywriting = []string{}
	}
	return result, nil
}

func cloneShotProduction(scene *cloneAnalyzeScene) string {
	if scene.Production == "live_action" || scene.Production == "ai_video" {
		return scene.Production
	}
	text := strings.ToLower(scene.Description + " " + scene.Camera)
	for _, cue := range []string{"生成", "动画", "3d", "数字人", "录屏", "ai"} {
		if strings.Contains(text, cue) {
			return "ai_video"
		}
	}
	for _, cue := range []string{"实拍", "口播", "开箱", "桌拍", "手持", "支架", "布光", "live action"} {
		if strings.Contains(text, cue) {
			return "live_action"
		}
	}
	return "ai_video"
}

func appendUniqueStrings(groups ...[]string) []string {
	result := make([]string, 0, 8)
	seen := map[string]bool{}
	for _, group := range groups {
		for _, value := range group {
			value = strings.TrimSpace(value)
			if value == "" || seen[value] {
				continue
			}
			seen[value] = true
			result = append(result, value)
		}
	}
	return result
}

func (s *Server) AnalyzeClone(c *gin.Context) {
	var req cloneAnalyzeReq
	if err := c.ShouldBindJSON(&req); err != nil {
		Fail(c, 400, "请求参数有误")
		return
	}
	if strings.TrimSpace(req.SourceURL) == "" && req.AssetID == 0 &&
		!(req.Mode == "photo" && (req.ProductID > 0 || len(req.PhotoAssetIDs) > 0 || hasCloneReferenceText(req.Summary, req.ReferenceText))) {
		Fail(c, 400, "请粘贴爆款链接或选择个人采集作品")
		return
	}
	if req.Platform == "" {
		req.Platform = "douyin"
	}
	mode := req.Mode
	if mode == "" {
		mode = "video"
	}
	if mode != "video" && mode != "photo" {
		Fail(c, 400, "请选择图文或视频复刻")
		return
	}
	if mode == "photo" && (req.ImageCount < 0 || req.ImageCount > cloneMaxPhotoPages) {
		Fail(c, 400, "图文页数需要为自动或 1–5 页")
		return
	}
	req.Mode = mode
	u := CurrentUser(c)
	if mode == "photo" {
		req.TargetBrief = truncateRunes(strings.TrimSpace(req.TargetBrief), 2000)
		req.ReferenceText = truncateRunes(strings.TrimSpace(req.ReferenceText), 5000)
		if len(req.PhotoAssetIDs) > 4 {
			Fail(c, 400, "最多选择 4 张素材图片")
			return
		}
		if len(req.PhotoAssetIDs) > 0 {
			var available int64
			err := s.DB.Model(&models.Asset{}).Where(
				"owner_user_id = ? AND kind = ? AND id IN ? AND object_key <> ''", u.ID, "image", req.PhotoAssetIDs,
			).Count(&available).Error
			if err != nil || available != int64(len(req.PhotoAssetIDs)) {
				Fail(c, 400, "请选择自己的图片素材，每张图片只能选一次")
				return
			}
		}
	}
	if req.Title == "" || req.Summary == "" {
		var item models.CollectionItem
		if err := s.DB.Where("owner_user_id = ? AND url = ?", u.ID, req.SourceURL).Order("id desc").First(&item).Error; err == nil {
			req.Title = firstNonEmptyText(req.Title, item.Title)
			req.Summary = firstNonEmptyText(req.Summary, item.Description)
		}
	}
	model, custom, err := s.resolveStudioModel(u.ID, "platform", "", "article")
	if err != nil {
		Fail(c, 400, err.Error())
		return
	}
	if custom != nil || model == nil {
		Fail(c, 400, "爆款结构解析暂只支持平台理解模型")
		return
	}
	credits := model.Credits
	if credits < 0 {
		credits = 0
	}
	if u.Credits < credits {
		Fail(c, 400, fmt.Sprintf("可用积分不足，本次解析需要 %d 积分", credits))
		return
	}
	params := map[string]interface{}{
		"sourceUrl":      req.SourceURL,
		"platform":       req.Platform,
		"mode":           req.Mode,
		"title":          req.Title,
		"summary":        req.Summary,
		"referenceText":  req.ReferenceText,
		"product":        req.Product,
		"productId":      req.ProductID,
		"assetId":        req.AssetID,
		"photoAssetIds":  req.PhotoAssetIDs,
		"targetBrief":    req.TargetBrief,
		"targetPlatform": req.TargetPlatform,
		"imageCount":     req.ImageCount,
	}
	paramsJSON, _ := json.Marshal(params)
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = req.SourceURL
	}
	job := models.StudioJob{
		OwnerUserID: u.ID, ProviderID: model.ProviderID, Tool: "clone_analyze",
		ToolName: "爆款结构解析", ModelSource: "platform", ModelID: model.ModelID,
		ModelLabel: model.DisplayName, Prompt: truncateRunes(title, 80),
		ParamsJSON: string(paramsJSON), Status: "queued", CreditsCharged: credits,
	}
	err = s.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&job).Error; err != nil {
			return err
		}
		if credits > 0 {
			if err := s.reserveCredits(tx, u.ID, credits, jobBizType(job.Tool), fmt.Sprint(job.ID), "爆款结构解析预冻结"); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, errInsufficientCredits) {
			Fail(c, 400, "可用积分不足")
		} else {
			Fail(c, 500, "解析任务创建失败："+err.Error())
		}
		return
	}
	s.DB.First(&job, job.ID)
	var user models.User
	s.DB.First(&user, u.ID)
	OK(c, gin.H{"job": job, "user": user, "creditsCharged": credits})
}

func (s *Server) ListCloneRecords(c *gin.Context) {
	ownerID := CurrentUser(c).ID
	mode := c.Query("mode")
	if mode != "photo" && mode != "video" {
		Fail(c, 400, "请选择图文或视频复刻记录")
		return
	}
	const pageSize = 10
	page, _ := strconv.Atoi(c.Query("page"))
	query := s.DB.Model(&models.StudioJob{}).Where("owner_user_id = ? AND tool = ?", ownerID, "clone_"+mode)
	var total int64
	if err := query.Count(&total).Error; err != nil {
		Fail(c, 500, "读取复刻记录失败")
		return
	}
	page = max(1, min(page, int((total+pageSize-1)/pageSize)))
	var jobs []models.StudioJob
	if err := query.Order("id desc").Offset((page - 1) * pageSize).Limit(pageSize).Find(&jobs).Error; err != nil {
		Fail(c, 500, "读取复刻记录失败")
		return
	}
	var completedIDs []uint
	for _, job := range jobs {
		if job.Status == "succeeded" {
			completedIDs = append(completedIDs, job.ID)
		}
	}
	assetsByJob := make(map[uint][]models.Asset)
	if len(completedIDs) > 0 {
		var assets []models.Asset
		if err := s.DB.Where("owner_user_id = ? AND job_id IN ?", ownerID, completedIDs).
			Order("id asc").Find(&assets).Error; err != nil {
			Fail(c, 500, "读取复刻产物失败")
			return
		}
		s.resolveAssetURLs(assets)
		for _, asset := range assets {
			assetsByJob[asset.JobID] = append(assetsByJob[asset.JobID], asset)
		}
	}
	type record struct {
		Job          models.StudioJob `json:"job"`
		Assets       []models.Asset   `json:"assets"`
		SourceImages []string         `json:"sourceImages"`
	}
	items := make([]record, 0, len(jobs))
	for _, job := range jobs {
		var params map[string]interface{}
		_ = json.Unmarshal([]byte(job.ParamsJSON), &params)
		sourceImages := make([]string, 0, 4)
		for _, key := range cloneStringSlice(params["sourceImageKeys"]) {
			if url := s.objectURL(key); url != "" {
				sourceImages = append(sourceImages, url)
			}
		}
		items = append(items, record{Job: job, Assets: assetsByJob[job.ID], SourceImages: sourceImages})
	}
	OK(c, gin.H{"items": items, "page": page, "pageSize": pageSize, "total": total})
}

type cloneRenderReq struct {
	DraftID     uint                   `json:"draftId"`
	Title       string                 `json:"title"`
	Platform    string                 `json:"platform"`
	Mode        string                 `json:"mode"`
	ModelSource string                 `json:"modelSource"`
	ModelID     string                 `json:"modelId"`
	ModelLabel  string                 `json:"modelLabel"`
	Prompt      string                 `json:"prompt"`
	Duration    int                    `json:"duration"`
	Count       int                    `json:"count"`
	Params      map[string]interface{} `json:"params"`
}

func (s *Server) RenderClone(c *gin.Context) {
	var req cloneRenderReq
	if err := c.ShouldBindJSON(&req); err != nil {
		Fail(c, 400, "请求参数有误")
		return
	}
	u := CurrentUser(c)
	mode := req.Mode
	if mode == "" {
		mode = "video"
	}
	if mode != "video" && mode != "photo" {
		Fail(c, 400, "请选择图文或视频复刻")
		return
	}
	tool := "image"
	if mode == "video" {
		tool = "video"
	}
	model, custom, err := s.resolveStudioModel(u.ID, req.ModelSource, req.ModelID, tool)
	if err != nil {
		Fail(c, 400, err.Error())
		return
	}
	var protocol string
	if model != nil {
		var provider models.ProviderConfig
		if err := s.DB.Select("provider").First(&provider, model.ProviderID).Error; err != nil {
			Fail(c, 400, "生成模型供应商不可用")
			return
		}
		protocol = provider.Provider
	} else if custom != nil {
		protocol = custom.Provider
	}
	resolvedModelID := req.ModelID
	if model != nil {
		resolvedModelID = model.ModelID
	} else if custom != nil {
		resolvedModelID = customModelName(req.ModelID, custom.Models)
	}
	if err := s.prepareCloneRender(u.ID, &req, mode, protocol, resolvedModelID); err != nil {
		Fail(c, 400, err.Error())
		return
	}
	submitted, err := s.submittedCloneRender(u.ID, uint(numberAsInt(req.Params["analysisJobId"])), mode)
	if err != nil {
		Fail(c, 500, "核对已有复刻任务失败，请刷新后重试")
		return
	}
	if submitted != nil {
		OK(c, gin.H{
			"job": submitted, "duplicate": true,
			"message": fmt.Sprintf("复刻任务 #%d 已提交，无需重复提交，可在复刻记录查看结果", submitted.ID),
		})
		return
	}
	unit := int64(0)
	label := req.ModelLabel
	if model != nil {
		unit = modelUnitCredits(model, firstText(req.Params["resolution"]))
		if label == "" {
			label = model.DisplayName
		}
	} else if custom != nil && label == "" {
		label = custom.DisplayName + " · " + custom.Models
	}
	estimated := unit
	if model != nil && model.Unit == "秒" {
		estimated = unit * int64(req.Duration)
	} else {
		estimated = unit * int64(req.Count)
	}
	if u.Credits < estimated {
		Fail(c, 400, fmt.Sprintf("可用积分不足，本次复刻预计需要 %d 积分", estimated))
		return
	}
	modelSource := req.ModelSource
	if modelSource == "" {
		modelSource = "platform"
	}
	paramsCopy := req.Params
	paramsCopy["count"] = req.Count
	paramsCopy["duration"] = req.Duration
	paramsCopy["title"] = strings.TrimSpace(req.Title)
	paramsCopy["platform"] = strings.TrimSpace(req.Platform)
	paramsCopy["productName"] = ""
	if productID := numberAsInt(paramsCopy["productId"]); productID > 0 {
		var product models.Product
		if err := s.DB.Select("name").Where("id = ? AND owner_user_id = ?", productID, u.ID).First(&product).Error; err == nil {
			paramsCopy["productName"] = product.Name
		}
	}
	paramsJSON, _ := json.Marshal(paramsCopy)
	job := models.StudioJob{
		OwnerUserID: u.ID, Tool: "clone_" + mode, ToolName: "爆款复刻",
		ModelSource: modelSource, ModelID: req.ModelID, ModelLabel: label,
		Prompt: req.Prompt, ParamsJSON: string(paramsJSON), Status: "queued",
		CreditsCharged: estimated, ResultCount: 0,
	}
	if modelSource == "platform" && model != nil {
		job.ModelID = model.ModelID
		job.ProviderID = model.ProviderID
	}
	if custom != nil {
		job.ModelSource = "custom"
		job.UserProviderID = custom.ID
		job.ModelID = customModelName(req.ModelID, custom.Models)
	}
	err = s.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&job).Error; err != nil {
			return err
		}
		if estimated > 0 {
			if err := s.reserveCredits(tx, u.ID, estimated, "clone", fmt.Sprint(job.ID), "爆款复刻预冻结"); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, errInsufficientCredits) {
			Fail(c, 400, "可用积分不足")
		} else {
			Fail(c, 500, "复刻任务创建失败")
		}
		return
	}
	if req.DraftID > 0 {
		s.DB.Model(&models.CloneDraft{}).Where("id = ? AND owner_user_id = ?", req.DraftID, u.ID).Update("status", "queued")
	}
	var user models.User
	s.DB.First(&user, u.ID)
	OK(c, gin.H{"job": job, "user": user})
}
