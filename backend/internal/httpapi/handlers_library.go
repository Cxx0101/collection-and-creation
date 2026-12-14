package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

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
	if err := s.DB.Where("builtin = ? OR owner_user_id = ?", true, u.ID).Order("builtin desc, id asc").Find(&list).Error; err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "技能列表加载失败", err)
		return
	}
	OK(c, list)
}

func (s *Server) CreateSkill(c *gin.Context) {
	var req skillReq
	if err := c.ShouldBindJSON(&req); err != nil {
		FailBind(c, err, "技能创建请求参数格式错误")
		return
	}
	if strings.TrimSpace(req.Name) == "" {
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
		FailWithError(c, 500, "技能创建失败", err)
		return
	}
	OK(c, row)
}

func (s *Server) UpdateSkill(c *gin.Context) {
	var req skillReq
	if err := c.ShouldBindJSON(&req); err != nil {
		FailBind(c, err, "技能保存请求参数格式错误")
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		Fail(c, 400, "技能名称不能为空")
		return
	}
	u := CurrentUser(c)
	var row models.Skill
	if err := s.DB.Where("id = ? AND owner_user_id = ? AND builtin = ?", IDParam(c, "id"), u.ID, false).First(&row).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		Fail(c, 404, "个人技能不存在或不可编辑")
		return
	} else if err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "读取技能失败", err)
		return
	}
	row.Name, row.Description, row.Content = strings.TrimSpace(req.Name), req.Description, req.Content
	if err := s.DB.Save(&row).Error; err != nil {
		FailWithError(c, 500, "技能保存失败", err)
		return
	}
	OK(c, row)
}

func (s *Server) DeleteSkill(c *gin.Context) {
	u := CurrentUser(c)
	res := s.DB.Where("id = ? AND owner_user_id = ? AND builtin = ?", IDParam(c, "id"), u.ID, false).Delete(&models.Skill{})
	if res.Error != nil {
		FailWithError(c, 500, "技能删除失败", res.Error)
		return
	}
	if res.RowsAffected == 0 {
		Fail(c, 404, "个人技能不存在或不可删除")
		return
	}
	OK(c, gin.H{"deleted": true})
}

type workflowReq struct {
	Name           string           `json:"name"`
	Schedule       string           `json:"schedule"`
	ScheduleConfig workflowSchedule `json:"scheduleConfig"`
	Enabled        bool             `json:"enabled"`
	Settings       workflowSettings `json:"settings"`
}

type workflowView struct {
	models.Workflow
	Configured     bool                `json:"configured"`
	Config         *workflowSettings   `json:"config,omitempty"`
	LatestRun      *models.WorkflowRun `json:"latestRun,omitempty"`
	ScheduleConfig workflowSchedule    `json:"scheduleConfig"`
	NextRunAt      *time.Time          `json:"nextRunAt,omitempty"`
}

func (s *Server) ListWorkflows(c *gin.Context) {
	u := CurrentUser(c)
	var list []models.Workflow
	if err := s.DB.Where("owner_user_id = ?", u.ID).Order("id desc").Find(&list).Error; err != nil {
		FailWithError(c, 500, "流水线加载失败", err)
		return
	}
	latestIDs := s.DB.Model(&models.WorkflowRun{}).Select("MAX(id)").Where("owner_user_id = ?", u.ID).Group("workflow_id")
	var runs []models.WorkflowRun
	if err := s.DB.Where("id IN (?)", latestIDs).Find(&runs).Error; err != nil {
		FailWithError(c, 500, "流水线状态加载失败", err)
		return
	}
	runByWorkflow := make(map[uint]*models.WorkflowRun, len(runs))
	for index := range runs {
		runByWorkflow[runs[index].WorkflowID] = &runs[index]
	}
	response := make([]workflowView, 0, len(list))
	for _, row := range list {
		view := newWorkflowView(row)
		view.LatestRun = runByWorkflow[row.ID]
		response = append(response, view)
	}
	OK(c, response)
}

func newWorkflowView(row models.Workflow) workflowView {
	view := workflowView{Workflow: row}
	if settings, err := decodeWorkflowSettings(row.SettingsJSON); err == nil {
		view.Configured, view.Config = true, &settings
		if _, next := workflowScheduleTimes(row, time.Now()); !next.IsZero() {
			view.NextRunAt = &next
		}
	}
	view.ScheduleConfig, _ = readWorkflowSchedule(row)
	return view
}

func (s *Server) workflowFromRequest(u uint, req workflowReq) (models.Workflow, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" || utf8.RuneCountInString(name) > 64 {
		return models.Workflow{}, errors.New("流水线名称应为 1–64 字")
	}
	schedule, err := normalizeWorkflowSchedule(req.Schedule, req.ScheduleConfig)
	if err != nil {
		return models.Workflow{}, err
	}
	if err := validateWorkflowSettings(&req.Settings); err != nil {
		return models.Workflow{}, err
	}
	estimate, err := s.workflowCredits(u, req.Settings, false)
	if err != nil {
		return models.Workflow{}, err
	}
	nodes := []string{"trigger"}
	if req.Settings.Collection != nil {
		nodes = append(nodes, "collect")
	}
	if req.Settings.Generation != nil {
		if req.Settings.Generation.cloneMode() != "" {
			nodes = append(nodes, "analyze")
		}
		nodes = append(nodes, "generate")
	}
	nodes = append(nodes, "archive")
	nodeJSON, _ := json.Marshal(nodes)
	settingsJSON, _ := json.Marshal(req.Settings)
	scheduleJSON, _ := json.Marshal(schedule)
	now := time.Now()
	return models.Workflow{
		OwnerUserID: u, Name: name, Schedule: req.Schedule, ScheduleJSON: string(scheduleJSON), Enabled: req.Enabled, ScheduleSince: &now,
		NodesJSON: string(nodeJSON), SettingsJSON: string(settingsJSON), EstimatedCredits: int(estimate),
	}, nil
}

func (s *Server) CreateWorkflow(c *gin.Context) {
	var req workflowReq
	if err := c.ShouldBindJSON(&req); err != nil {
		FailBind(c, err, "流水线配置格式无效")
		return
	}
	u := CurrentUser(c)
	row, err := s.workflowFromRequest(u.ID, req)
	if err != nil {
		Fail(c, 400, err.Error())
		return
	}
	if !workflowOnceIsFuture(row, time.Now()) {
		Fail(c, 400, errWorkflowPastOnce.Error())
		return
	}
	err = s.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		if !req.Enabled {
			row.Enabled = false
			return tx.Model(&row).UpdateColumn("enabled", false).Error
		}
		return nil
	})
	if err != nil {
		FailWithError(c, 500, "流水线创建失败", err)
		return
	}
	OK(c, newWorkflowView(row))
}

func (s *Server) UpdateWorkflow(c *gin.Context) {
	var req workflowReq
	if err := c.ShouldBindJSON(&req); err != nil {
		FailBind(c, err, "流水线配置格式无效")
		return
	}
	u := CurrentUser(c)
	updated, err := s.workflowFromRequest(u.ID, req)
	if err != nil {
		Fail(c, 400, err.Error())
		return
	}
	var row models.Workflow
	err = s.DB.Transaction(func(tx *gorm.DB) error {
		current, err := lockWorkflow(tx, u.ID, IDParam(c, "id"))
		if err != nil {
			return err
		}
		running, err := workflowActive(tx, current.ID)
		if err != nil {
			return err
		}
		if running {
			return errWorkflowRunning
		}
		updates := map[string]interface{}{
			"name": updated.Name, "schedule": updated.Schedule, "schedule_json": updated.ScheduleJSON, "enabled": updated.Enabled,
			"nodes_json": updated.NodesJSON, "settings_json": updated.SettingsJSON, "estimated_credits": updated.EstimatedCredits,
		}
		currentSchedule, _ := readWorkflowSchedule(current)
		currentScheduleJSON, _ := json.Marshal(currentSchedule)
		scheduleChanged := current.Schedule != updated.Schedule || string(currentScheduleJSON) != updated.ScheduleJSON
		restarting := !current.Enabled && updated.Enabled && (current.Schedule != "once" || current.LastScheduleAt == nil)
		reset := current.ScheduleSince == nil || restarting || scheduleChanged
		if reset && !workflowOnceIsFuture(updated, time.Now()) {
			return errWorkflowPastOnce
		}
		if reset {
			updates["schedule_since"] = updated.ScheduleSince
			updates["last_schedule_at"] = nil
		}
		if err := tx.Model(&current).Updates(updates).Error; err != nil {
			return err
		}
		row = current
		return nil
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		Fail(c, 404, "流水线不存在")
		return
	}
	if errors.Is(err, errWorkflowRunning) {
		Fail(c, 409, "流水线正在运行，请等待本轮结束后再修改或启停")
		return
	}
	if errors.Is(err, errWorkflowPastOnce) {
		Fail(c, 400, err.Error())
		return
	}
	if err != nil {
		FailWithError(c, 500, "流水线保存失败", err)
		return
	}
	OK(c, newWorkflowView(row))
}

func (s *Server) UpdateWorkflowEnabled(c *gin.Context) {
	var req struct {
		Enabled *bool `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		FailBind(c, err, "流水线启停请求参数格式错误")
		return
	}
	if req.Enabled == nil {
		Fail(c, 400, "请指定流水线启停状态")
		return
	}
	var row models.Workflow
	var configurationError error
	err := s.DB.Transaction(func(tx *gorm.DB) error {
		current, err := lockWorkflow(tx, CurrentUser(c).ID, IDParam(c, "id"))
		if err != nil {
			return err
		}
		running, err := workflowActive(tx, current.ID)
		if err != nil {
			return err
		}
		if running {
			return errWorkflowRunning
		}
		row = current
		if *req.Enabled {
			if _, configurationError = decodeWorkflowSettings(row.SettingsJSON); configurationError != nil {
				return configurationError
			}
		}
		if row.Enabled == *req.Enabled {
			return nil
		}
		updates := map[string]interface{}{"enabled": *req.Enabled}
		if *req.Enabled {
			now := time.Now()
			if !workflowOnceIsFuture(row, now) && row.LastScheduleAt == nil {
				return errWorkflowPastOnce
			}
			if row.Schedule != "once" || row.LastScheduleAt == nil {
				updates["schedule_since"], updates["last_schedule_at"] = now, nil
			}
		}
		return tx.Model(&row).Updates(updates).Error
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		Fail(c, 404, "流水线不存在")
		return
	}
	if errors.Is(err, errWorkflowRunning) {
		Fail(c, 409, "流水线正在运行，请等待本轮结束后再修改或启停")
		return
	}
	if configurationError != nil {
		Fail(c, 400, configurationError.Error())
		return
	}
	if errors.Is(err, errWorkflowPastOnce) {
		Fail(c, 400, err.Error())
		return
	}
	if err != nil {
		FailWithError(c, 500, "流水线状态保存失败", err)
		return
	}
	OK(c, newWorkflowView(row))
}

func (s *Server) DeleteWorkflow(c *gin.Context) {
	u := CurrentUser(c)
	err := s.DB.Transaction(func(tx *gorm.DB) error {
		row, err := lockWorkflow(tx, u.ID, IDParam(c, "id"))
		if err != nil {
			return err
		}
		running, err := workflowActive(tx, row.ID)
		if err != nil {
			return err
		}
		if running {
			return errWorkflowRunning
		}
		if err := tx.Where("workflow_id = ? AND owner_user_id = ?", row.ID, u.ID).Delete(&models.WorkflowRun{}).Error; err != nil {
			return err
		}
		return tx.Delete(&row).Error
	})
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			Fail(c, 404, "流水线不存在")
		} else if errors.Is(err, errWorkflowRunning) {
			Fail(c, 409, "流水线正在运行，请等待本轮结束后再删除")
		} else {
			FailWithError(c, 500, "删除流水线失败", err)
		}
		return
	}
	OK(c, gin.H{"deleted": true})
}

func (s *Server) RunWorkflow(c *gin.Context) {
	u := CurrentUser(c)
	run, err := s.enqueueWorkflowRun(u.ID, IDParam(c, "id"), "manual", time.Now())
	if err != nil {
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			Fail(c, 404, "流水线不存在")
		case errors.Is(err, errWorkflowPaused):
			Fail(c, 400, "请先启用该流水线")
		case errors.Is(err, errWorkflowRunning):
			Fail(c, 409, "流水线正在运行，请等待本轮结束")
		default:
			Fail(c, 400, err.Error())
		}
		return
	}
	OK(c, run)
}

func (s *Server) ListWorkflowRuns(c *gin.Context) {
	u := CurrentUser(c)
	var workflow models.Workflow
	if err := s.DB.Where("id = ? AND owner_user_id = ?", IDParam(c, "id"), u.ID).First(&workflow).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		Fail(c, 404, "流水线不存在")
		return
	} else if err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "读取流水线失败", err)
		return
	}
	runs := []models.WorkflowRun{}
	if err := s.DB.Where("workflow_id = ? AND owner_user_id = ?", workflow.ID, u.ID).Order("id desc").Limit(20).Find(&runs).Error; err != nil {
		FailWithError(c, 500, "运行记录加载失败", err)
		return
	}
	assetsByRun := map[uint][]models.Asset{}
	runByJob := map[uint]uint{}
	jobIDs := make([]uint, 0, len(runs))
	for _, run := range runs {
		if run.StudioJobID > 0 {
			runByJob[run.StudioJobID] = run.ID
			jobIDs = append(jobIDs, run.StudioJobID)
		}
	}
	if len(runByJob) > 0 {
		var assets []models.Asset
		if err := s.DB.Where("owner_user_id = ? AND job_id IN ?", u.ID, jobIDs).Order("id desc").Find(&assets).Error; err != nil {
			FailWithError(c, 500, "流水线产物加载失败", err)
			return
		}
		s.resolveAssetURLs(assets)
		for _, asset := range assets {
			runID := runByJob[asset.JobID]
			assetsByRun[runID] = append(assetsByRun[runID], asset)
		}
	}
	OK(c, gin.H{"runs": runs, "assets": assetsByRun})
}

func (s *Server) ListCloneDrafts(c *gin.Context) {
	u := CurrentUser(c)
	var list []models.CloneDraft
	if err := s.DB.Where("owner_user_id = ?", u.ID).Order("id desc").Find(&list).Error; err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "复刻草稿列表加载失败", err)
		return
	}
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
	if err := c.ShouldBindJSON(&req); err != nil {
		FailBind(c, err, "复刻草稿创建请求参数格式错误")
		return
	}
	if strings.TrimSpace(req.Title) == "" && strings.TrimSpace(req.SourceURL) == "" {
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
		FailWithError(c, 500, "复刻草稿保存失败", err)
		return
	}
	OK(c, row)
}

func (s *Server) UpdateCloneDraft(c *gin.Context) {
	var req cloneDraftReq
	if err := c.ShouldBindJSON(&req); err != nil {
		FailBind(c, err, "复刻草稿保存请求参数格式错误")
		return
	}
	u := CurrentUser(c)
	var row models.CloneDraft
	if err := s.DB.Where("id = ? AND owner_user_id = ?", IDParam(c, "id"), u.ID).First(&row).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		Fail(c, 404, "复刻草稿不存在")
		return
	} else if err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "读取复刻草稿失败", err)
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
	if err := s.DB.Save(&row).Error; err != nil {
		FailWithError(c, 500, "复刻草稿保存失败", err)
		return
	}
	OK(c, row)
}

func (s *Server) DeleteCloneDraft(c *gin.Context) {
	u := CurrentUser(c)
	res := s.DB.Where("id = ? AND owner_user_id = ?", IDParam(c, "id"), u.ID).Delete(&models.CloneDraft{})
	if res.Error != nil {
		FailWithError(c, 500, "复刻草稿删除失败", res.Error)
		return
	}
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
	ContinuesShot  bool    `json:"continuesShot,omitempty"`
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
		FailBind(c, err, "结构解析请求参数格式错误")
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
			if err != nil {
				FailWithError(c, http.StatusServiceUnavailable, "校验图片素材失败", err)
				return
			}
			if available != int64(len(req.PhotoAssetIDs)) {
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
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			FailWithError(c, http.StatusServiceUnavailable, "读取采集作品失败", err)
			return
		}
	}
	model, custom, _, err := s.resolveStudioModel(u.ID, "platform", "", "article")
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
	paramsJSON, err := json.Marshal(params)
	if err != nil {
		FailWithError(c, 500, "解析参数序列化失败", err)
		return
	}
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
			FailWithError(c, 500, "解析任务创建失败", err)
		}
		return
	}
	if err := s.DB.First(&job, job.ID).Error; err != nil {
		FailWithError(c, 500, "解析任务已创建，但读取任务详情失败", err)
		return
	}
	var user models.User
	if err := s.DB.First(&user, u.ID).Error; err != nil {
		FailWithError(c, 500, "解析任务已创建，但读取积分余额失败", err)
		return
	}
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
		FailWithError(c, 500, "读取复刻记录失败", err)
		return
	}
	page = max(1, min(page, int((total+pageSize-1)/pageSize)))
	var jobs []models.StudioJob
	if err := query.Order("id desc").Offset((page - 1) * pageSize).Limit(pageSize).Find(&jobs).Error; err != nil {
		FailWithError(c, 500, "读取复刻记录失败", err)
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
			FailWithError(c, 500, "读取复刻产物失败", err)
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
		FailBind(c, err, "复刻任务请求参数格式错误")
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
	model, custom, protocol, err := s.resolveStudioModel(u.ID, req.ModelSource, req.ModelID, tool)
	if err != nil {
		Fail(c, 400, err.Error())
		return
	}
	if err := s.prepareCloneRender(u.ID, &req, mode, protocol, model.ModelID); err != nil {
		Fail(c, 400, err.Error())
		return
	}
	analysisJobID := uint(numberAsInt(req.Params["analysisJobId"]))
	submitted, err := s.submittedCloneRender(u.ID, analysisJobID, mode)
	if err != nil {
		FailWithError(c, 500, "核对已有复刻任务失败，请刷新后重试", err)
		return
	}
	if submitted != nil {
		OK(c, gin.H{
			"job": submitted, "duplicate": true,
			"message": fmt.Sprintf("复刻任务 #%d 已提交，无需重复提交，可在复刻记录查看结果", submitted.ID),
		})
		return
	}
	var workflowAnalyses int64
	if err := s.DB.Model(&models.WorkflowRun{}).
		Where("owner_user_id = ? AND analysis_job_id = ?", u.ID, numberAsInt(req.Params["analysisJobId"])).
		Count(&workflowAnalyses).Error; err != nil {
		FailWithError(c, 500, "核对复刻流水线失败，请稍后重试", err)
		return
	}
	if workflowAnalyses > 0 {
		Fail(c, 409, "此解析由自动化流水线提交，请在流水线运行记录中查看")
		return
	}
	unit := modelUnitCredits(model, firstText(req.Params["resolution"]))
	label := req.ModelLabel
	if label == "" {
		label = model.DisplayName
	}
	estimated := unit
	if model.Unit == "秒" {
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
	if paramsCopy == nil {
		paramsCopy = map[string]interface{}{}
	}
	paramsCopy["count"] = req.Count
	paramsCopy["duration"] = req.Duration
	paramsCopy["title"] = strings.TrimSpace(req.Title)
	paramsCopy["platform"] = strings.TrimSpace(req.Platform)
	paramsCopy["productName"] = ""
	if productID := numberAsInt(paramsCopy["productId"]); productID > 0 {
		var product models.Product
		if err := s.DB.Select("name").Where("id = ? AND owner_user_id = ?", productID, u.ID).First(&product).Error; err == nil {
			paramsCopy["productName"] = product.Name
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			FailWithError(c, http.StatusServiceUnavailable, "读取商品资料失败", err)
			return
		}
	}
	paramsJSON, err := json.Marshal(paramsCopy)
	if err != nil {
		FailWithError(c, 500, "复刻参数序列化失败", err)
		return
	}
	job := models.StudioJob{
		OwnerUserID: u.ID, AnalysisJobID: analysisJobID, Tool: "clone_" + mode, ToolName: "爆款复刻",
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
		job.ModelID = model.ModelID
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
			FailWithError(c, 500, "复刻任务创建失败", err)
		}
		return
	}
	if req.DraftID > 0 {
		if err := s.DB.Model(&models.CloneDraft{}).Where("id = ? AND owner_user_id = ?", req.DraftID, u.ID).Update("status", "queued").Error; err != nil {
			FailWithError(c, 500, "复刻任务已提交，但草稿状态更新失败", err)
			return
		}
	}
	var user models.User
	if err := s.DB.First(&user, u.ID).Error; err != nil {
		FailWithError(c, 500, "复刻任务已提交，但读取积分余额失败", err)
		return
	}
	OK(c, gin.H{"job": job, "user": user})
}
