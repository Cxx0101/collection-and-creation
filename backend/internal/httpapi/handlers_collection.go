package httpapi

import (
	"context"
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
	"gorm.io/gorm/clause"

	"sparkstudio/backend/internal/models"
)

var collectionPlatformNames = map[string]string{
	"douyin": "抖音", "xiaohongshu": "小红书", "tiktok": "TikTok",
}

func (s *Server) ListBatches(c *gin.Context) {
	u := CurrentUser(c)
	var list []models.CollectionBatch
	if err := s.DB.Where("owner_user_id = ?", u.ID).Order("id desc").Limit(50).Find(&list).Error; err != nil {
		FailWithError(c, http.StatusInternalServerError, "读取采集批次失败", err)
		return
	}
	OK(c, list)
}

type createBatchReq struct {
	Platform    string `json:"platform"`
	Keyword     string `json:"keyword"`
	Pages       int    `json:"pages"`
	Limit       int    `json:"limit"`
	ContentType string `json:"contentType"`
	Days        int    `json:"days"`
	Mode        string `json:"mode"`
}

func (s *Server) CreateBatch(c *gin.Context) {
	var req createBatchReq
	if err := c.ShouldBindJSON(&req); err != nil {
		FailBind(c, err, "采集任务请求参数格式错误")
		return
	}
	req.Platform = strings.TrimSpace(req.Platform)
	req.Keyword = strings.TrimSpace(req.Keyword)
	if _, ok := collectionPlatformNames[req.Platform]; !ok {
		Fail(c, 400, "请选择支持的采集平台")
		return
	}
	if req.Keyword == "" || utf8.RuneCountInString(req.Keyword) > 128 {
		Fail(c, 400, "采集关键词应为 1–128 字")
		return
	}
	if req.Pages < 1 {
		req.Pages = 1
	}
	if req.Pages > 30 {
		req.Pages = 30
	}
	if req.Limit < 1 {
		req.Limit = 40
	}
	maxLimit := req.Pages * 40
	if maxLimit > 500 {
		maxLimit = 500
	}
	if req.Limit > maxLimit {
		req.Limit = maxLimit
	}
	if req.ContentType == "" {
		req.ContentType = "video"
	}
	if req.ContentType != "video" && req.ContentType != "image" {
		Fail(c, 400, "作品形态仅支持短视频或图文笔记")
		return
	}
	if req.Days < 0 || req.Days > 365 {
		Fail(c, 400, "发布时间范围应为 0–365 天")
		return
	}
	req.Mode = ""

	var tk models.TikhubConfig
	if err := s.DB.First(&tk).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		FailWithError(c, http.StatusServiceUnavailable, "采集配置暂不可用", err)
		return
	}
	isDev := env("APP_ENV", "development") != "production"
	if !tk.Enabled && !isDev {
		Fail(c, 400, "后台尚未启用 TikHub 采集通道")
		return
	}
	if tk.Enabled && decryptSecret(tk.APIKey) == "" {
		Fail(c, 400, "TikHub API Token 尚未配置")
		return
	}
	unit := creditsPerPage(tk, req.Platform)
	reserved := int64(req.Pages) * unit
	u := CurrentUser(c)

	batch := models.CollectionBatch{
		OwnerUserID: u.ID, Platform: req.Platform, Keyword: req.Keyword,
		Pages: req.Pages, Limit: req.Limit, Status: "queued", Mode: req.Mode, ContentType: req.ContentType,
		PublishedDays: req.Days, CreditsCharged: reserved,
	}

	err := s.DB.Transaction(func(tx *gorm.DB) error {
		return s.insertCollectionBatch(tx, &batch, unit)
	})
	if err != nil {
		if err == errInsufficientCredits {
			Fail(c, 400, "可用积分不足")
		} else {
			FailWithError(c, 500, "采集任务提交失败", err)
		}
		return
	}
	if err := s.DB.First(&batch, batch.ID).Error; err != nil {
		FailWithError(c, 500, "采集任务已提交，但读取任务详情失败", err)
		return
	}
	var balance models.User
	if err := s.DB.First(&balance, u.ID).Error; err != nil {
		FailWithError(c, 500, "采集任务已提交，但读取积分余额失败", err)
		return
	}
	OK(c, gin.H{"batch": batch, "user": balance})
}

func (s *Server) insertCollectionBatch(tx *gorm.DB, batch *models.CollectionBatch, unit int64) error {
	if err := tx.Create(batch).Error; err != nil {
		return err
	}
	return s.reserveCredits(tx, batch.OwnerUserID, batch.CreditsCharged, "tikhub_collect", fmt.Sprint(batch.ID), fmt.Sprintf("TikHub 采集最多 %d 页 · 单价 %d 积分", batch.Pages, unit))
}

func (s *Server) ListBatchItems(c *gin.Context) {
	u := CurrentUser(c)
	var batch models.CollectionBatch
	if err := s.DB.Where("id = ? AND owner_user_id = ?", IDParam(c, "id"), u.ID).First(&batch).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			Fail(c, http.StatusNotFound, "采集批次不存在")
		} else {
			FailWithError(c, http.StatusInternalServerError, "读取采集批次失败", err)
		}
		return
	}
	var items []models.CollectionItem
	if err := s.DB.Where("batch_id = ? AND owner_user_id = ?", batch.ID, u.ID).Order("heat desc, id desc").Find(&items).Error; err != nil {
		FailWithError(c, http.StatusInternalServerError, "读取批次作品失败", err)
		return
	}
	OK(c, gin.H{"batch": batch, "items": items})
}

func (s *Server) DeleteBatch(c *gin.Context) {
	u := CurrentUser(c)
	batchID := IDParam(c, "id")
	var coverKeys []string
	err := s.DB.Transaction(func(tx *gorm.DB) error {
		var current models.CollectionBatch
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND owner_user_id = ?", batchID, u.ID).First(&current).Error; err != nil {
			return err
		}
		if !current.CreditsSettled && current.CreditsCharged > 0 {
			if err := s.refundReserved(tx, u.ID, current.CreditsCharged, "tikhub_collect", fmt.Sprint(current.ID), "删除采集批次，退回预冻结积分"); err != nil {
				return err
			}
		}
		_ = tx.Model(&models.CollectionItem{}).
			Where("batch_id = ? AND owner_user_id = ? AND cover_object_key <> ''", current.ID, u.ID).
			Pluck("cover_object_key", &coverKeys).Error
		if err := tx.Where("batch_id = ? AND owner_user_id = ?", current.ID, u.ID).Delete(&models.CollectionItem{}).Error; err != nil {
			return err
		}
		return tx.Delete(&current).Error
	})
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			Fail(c, http.StatusNotFound, "采集批次不存在")
			return
		}
		FailWithError(c, 500, "删除采集批次失败", err)
		return
	}
	s.cancelRunningCollectionBatch(batchID)
	if len(coverKeys) > 0 {
		go func(keys []string) {
			cleanCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			for _, key := range keys {
				_ = s.deleteObject(cleanCtx, key)
			}
		}(coverKeys)
	}
	OK(c, gin.H{"deleted": true})
}

func (s *Server) ListAllItems(c *gin.Context) {
	u := CurrentUser(c)
	q := s.DB.Model(&models.CollectionItem{}).Where("owner_user_id = ?", u.ID)
	if v := strings.TrimSpace(c.Query("platform")); v != "" && v != "all" {
		q = q.Where("platform = ?", v)
	}
	if v := strings.TrimSpace(c.Query("batchId")); v != "" && v != "all" {
		q = q.Where("batch_id = ?", v)
	}
	if v := strings.TrimSpace(c.Query("q")); v != "" {
		q = q.Where("title LIKE ? OR author LIKE ?", "%"+v+"%", "%"+v+"%")
	}
	sort := "heat desc, id desc"
	if c.Query("sort") == "newest" {
		sort = "id desc"
	}
	limit := 500
	if rawLimit, err := strconv.Atoi(strings.TrimSpace(c.Query("limit"))); err == nil && rawLimit > 0 {
		if rawLimit > 500 {
			rawLimit = 500
		}
		limit = rawLimit
	}
	offset := 0
	if rawOffset, err := strconv.Atoi(strings.TrimSpace(c.Query("offset"))); err == nil && rawOffset > 0 {
		offset = rawOffset
	}
	var list []models.CollectionItem
	if err := q.Order(sort).Offset(offset).Limit(limit).Find(&list).Error; err != nil {
		FailWithError(c, http.StatusInternalServerError, "读取采集作品失败", err)
		return
	}
	OK(c, list)
}

func (s *Server) DeleteItem(c *gin.Context) {
	u := CurrentUser(c)
	var coverKey string
	err := s.DB.Transaction(func(tx *gorm.DB) error {
		var item models.CollectionItem
		if err := tx.Select("id", "batch_id", "cover_object_key").Where("id = ? AND owner_user_id = ?", IDParam(c, "id"), u.ID).First(&item).Error; err != nil {
			return err
		}
		coverKey = item.CoverObjectKey
		if err := tx.Model(&models.CollectionBatch{}).
			Where("id = ? AND owner_user_id = ? AND item_count > 0", item.BatchID, u.ID).
			UpdateColumn("item_count", gorm.Expr("item_count - 1")).Error; err != nil {
			return err
		}
		result := tx.Where("owner_user_id = ?", u.ID).Delete(&item)
		if result.Error == nil && result.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		return result.Error
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		Fail(c, http.StatusNotFound, "采集内容不存在")
		return
	}
	if err != nil {
		FailWithError(c, http.StatusInternalServerError, "删除采集内容失败", err)
		return
	}
	if coverKey != "" {
		go func(key string) {
			cleanCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			_ = s.deleteObject(cleanCtx, key)
		}(coverKey)
	}
	OK(c, gin.H{"deleted": true})
}

func (s *Server) ListCollectionKeywords(c *gin.Context) {
	u := CurrentUser(c)
	var list []models.CollectionKeyword
	if err := s.DB.Where("owner_user_id = ?", u.ID).Order("id desc").Limit(100).Find(&list).Error; err != nil {
		FailWithError(c, 500, "常用关键词加载失败", err)
		return
	}
	if len(list) == 0 {
		defaults := []string{"防晒衣显瘦穿搭", "法式冷萃咖啡", "夏日香薰蜡烛", "户外露营机能夹克"}
		for _, keyword := range defaults {
			row := models.CollectionKeyword{OwnerUserID: u.ID, Keyword: keyword}
			if err := s.DB.Create(&row).Error; err != nil {
				FailWithError(c, 500, "默认关键词初始化失败", err)
				return
			}
			list = append(list, row)
		}
	}
	OK(c, list)
}

func (s *Server) CreateCollectionKeyword(c *gin.Context) {
	var req struct {
		Keyword string `json:"keyword"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		FailBind(c, err, "关键词保存请求参数格式错误")
		return
	}
	if strings.TrimSpace(req.Keyword) == "" {
		Fail(c, 400, "关键词不能为空")
		return
	}
	u := CurrentUser(c)
	keyword := strings.TrimSpace(req.Keyword)
	var exists int64
	if err := s.DB.Model(&models.CollectionKeyword{}).Where("owner_user_id = ? AND keyword = ?", u.ID, keyword).Count(&exists).Error; err != nil {
		FailWithError(c, 500, "关键词重复检查失败", err)
		return
	}
	if exists > 0 {
		Fail(c, 409, "关键词已存在")
		return
	}
	row := models.CollectionKeyword{OwnerUserID: u.ID, Keyword: keyword}
	if err := s.DB.Create(&row).Error; err != nil {
		FailWithError(c, 500, "关键词保存失败", err)
		return
	}
	OK(c, row)
}

func (s *Server) DeleteCollectionKeyword(c *gin.Context) {
	u := CurrentUser(c)
	res := s.DB.Where("id = ? AND owner_user_id = ?", IDParam(c, "id"), u.ID).Delete(&models.CollectionKeyword{})
	if res.Error != nil {
		FailWithError(c, 500, "关键词删除失败", res.Error)
		return
	}
	if res.RowsAffected == 0 {
		Fail(c, 404, "关键词不存在")
		return
	}
	OK(c, gin.H{"deleted": true})
}

func (s *Server) AIKeywords(c *gin.Context) {
	var req struct {
		Product     string `json:"product"`
		Topic       string `json:"topic"`
		ModelSource string `json:"modelSource"`
		ModelID     string `json:"modelId"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		FailBind(c, err, "关键词提炼请求参数格式错误")
		return
	}
	topic := strings.TrimSpace(req.Topic)
	product := strings.TrimSpace(req.Product)
	if topic == "" && product == "" {
		Fail(c, 400, "请填写商品或主题后再提炼关键词")
		return
	}
	u := CurrentUser(c)
	prompt := fmt.Sprintf("商品：%s\n主题方向：%s\n平台语境：抖音 / 小红书 / TikTok 的中文内容创作。", defaultStr(product, "未限定商品"), defaultStr(topic, "通用内容"))
	system := "你是短视频与图文平台的关键词策略师。只输出 JSON 对象，不要 Markdown、解释或代码围栏。格式必须为 {\"keywords\":[\"关键词1\",\"关键词2\"]}，生成 8 到 12 个中文长尾检索词，兼顾商品、场景、痛点、内容形式，不得照抄输入。"
	var parsed struct {
		Keywords []string `json:"keywords"`
	}
	_, charged, source, err := s.runUnderstanding(
		c.Request.Context(), u.ID, req.ModelSource, req.ModelID,
		"ai_keywords", "AI 关键词提炼", system, prompt,
		func(value string) error {
			if err := decodeModelJSON(value, &parsed); err != nil {
				return err
			}
			if len(parsed.Keywords) == 0 {
				return errors.New("模型没有返回可用关键词，请重试")
			}
			return nil
		},
	)
	if err != nil {
		Fail(c, 400, err.Error())
		return
	}
	seen := make(map[string]bool, len(parsed.Keywords))
	out := make([]string, 0, 12)
	for _, keyword := range parsed.Keywords {
		keyword = strings.TrimSpace(keyword)
		if keyword == "" || seen[keyword] {
			continue
		}
		seen[keyword] = true
		out = append(out, keyword)
		if len(out) == 12 {
			break
		}
	}
	if len(out) == 0 {
		Fail(c, 502, "模型没有返回可用关键词")
		return
	}
	var user models.User
	if err := s.DB.First(&user, u.ID).Error; err != nil {
		FailWithError(c, 500, "关键词已提炼，但读取最新积分余额失败", err)
		return
	}
	OK(c, gin.H{"keywords": out, "source": source, "creditsCharged": charged, "user": user})
}

func creditsPerPage(tk models.TikhubConfig, platform string) int64 {
	if tk.PlatformPricingJSON != "" {
		var prices map[string]int64
		if json.Unmarshal([]byte(tk.PlatformPricingJSON), &prices) == nil {
			if v := prices[platform]; v > 0 {
				return v
			}
		}
	}
	if tk.CreditsPerPage > 0 {
		return tk.CreditsPerPage
	}
	return 10
}

func buildCollectionItems(userID, batchID uint, req createBatchReq) []models.CollectionItem {
	limit := req.Limit
	if limit > req.Pages*10 {
		limit = req.Pages * 10
	}
	if limit > 80 {
		limit = 80
	}
	if limit < 1 {
		limit = 1
	}
	topics := []string{
		"%s 爆款实拍分镜", "%s 全场景套图", "%s 种草笔记复刻", "%s 开箱与细节特写",
		"%s 通勤场景搭配", "%s 15 秒商品质感视频", "%s 户外氛围展示", "%s 高级感棚拍",
	}
	authors := []string{"灵感研究所", "爆款观察室", "山野内容社", "品牌视觉志", "轻生活手记", "短视频拆解组"}
	now := time.Now().UnixNano()
	items := make([]models.CollectionItem, 0, limit)
	for i := 0; i < limit; i++ {
		heat := 98 - (i*7)%36
		title := fmt.Sprintf(topics[i%len(topics)], req.Keyword)
		items = append(items, models.CollectionItem{
			BatchID: batchID, OwnerUserID: userID, Platform: req.Platform,
			ExternalID: fmt.Sprintf("%s-%d-%02d", req.Platform, now, i+1),
			Title:      title, Author: authors[i%len(authors)], Heat: heat,
			ContentType: req.ContentType, Seed: i % 6, Saved: true,
			Description: title,
		})
	}
	return items
}

func parseUintParam(c *gin.Context, key string, def uint) uint {
	v, err := strconv.ParseUint(c.Query(key), 10, 64)
	if err != nil {
		return def
	}
	return uint(v)
}

func appIsDev() bool {
	return env("APP_ENV", "development") != "production"
}
