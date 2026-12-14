package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"sparkstudio/backend/internal/models"
)

const (
	inspirationUploadTitleDefault  = "灵感作品上传协议"
	inspirationUploadContentMax    = 8000
	inspirationUploadPendingLimit  = 6
	inspirationUploadSubmissionMax = 100
)

const inspirationAgreementDefault = `欢迎分享你的原创作品。提交前请阅读并同意以下条款：

1. 你确认对上传的图片、视频及文字拥有合法权利，或已取得权利人授权；不得上传侵犯他人著作权、商标权、肖像权、隐私权等权益的内容。
2. 请勿上传违法、暴力、色情、歧视、虚假宣传或违反平台规范的内容。
3. 你同意平台在作品展示、推荐和「做同款」等产品功能范围内使用该作品，并可为适配页面进行裁剪、压缩等必要处理。
4. 作品提交后进入人工审核，审核通过后展示在灵感广场；平台在收到投诉或发现违规时有权下架作品。
5. 作品展示不改变作品权利归属，因作品引发的纠纷由上传者自行承担。
6. 如需撤回作品或更正信息，请联系平台管理员处理。`

func inspirationUploadPolicyFrom(server *Server) (bool, string, string, string) {
	enabled := server.SettingBool("inspiration.upload.enabled", true)
	title := strings.TrimSpace(server.Setting("inspiration.upload.title", inspirationUploadTitleDefault))
	if title == "" {
		title = inspirationUploadTitleDefault
	}
	content := strings.TrimSpace(server.Setting("inspiration.upload.content", inspirationAgreementDefault))
	return enabled, title, content, inspirationAgreementVersion(title, content)
}

func inspirationAgreementVersion(title, content string) string {
	sum := sha256.Sum256([]byte(title + "\n" + content))
	return hex.EncodeToString(sum[:])[:16]
}

func inspirationReviewStatus(row models.Inspiration) string {
	if row.PublishedAt != nil {
		return "approved"
	}
	switch row.ReviewStatus {
	case "approved", "rejected":
		return row.ReviewStatus
	case "pending":
		return "pending"
	default:
		if row.SubmitterID != nil {
			return "pending"
		}
		return ""
	}
}

type inspirationSubmissionView struct {
	inspirationCard
	ReviewStatus string    `json:"reviewStatus"`
	ReviewNote   string    `json:"reviewNote"`
	SubmittedAt  time.Time `json:"submittedAt"`
	Published    bool      `json:"published"`
}

func inspirationSubmissionCard(row models.Inspiration) inspirationSubmissionView {
	return inspirationSubmissionView{
		inspirationCard: inspirationCardView(row, true),
		ReviewStatus:    inspirationReviewStatus(row),
		ReviewNote:      row.ReviewNote,
		SubmittedAt:     row.CreatedAt,
		Published:       row.PublishedAt != nil,
	}
}

func (s *Server) SubmitInspiration(c *gin.Context) {
	user := CurrentUser(c)
	enabled, agreementTitle, _, currentVersion := inspirationUploadPolicyFrom(s)
	if !enabled {
		Fail(c, http.StatusForbidden, "灵感作品投稿暂未开放")
		return
	}

	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, inspirationUploadBytes)
	form, err := c.MultipartForm()
	if err != nil {
		FailWithError(c, http.StatusBadRequest, "无法读取投稿内容，或文件总大小超出限制", err)
		return
	}
	defer form.RemoveAll()

	title := strings.TrimSpace(c.PostForm("title"))
	category := strings.TrimSpace(c.PostForm("category"))
	prompt := strings.TrimSpace(c.PostForm("prompt"))
	kind := c.PostForm("kind")
	agreementVersion := strings.TrimSpace(c.PostForm("agreementVersion"))
	var order []string
	orderErr := json.Unmarshal([]byte(c.PostForm("mediaOrder")), &order)

	switch {
	case title == "" || utf8.RuneCountInString(title) > 120:
		err = errors.New("请填写作品标题，标题最多 120 字")
	case category == "" || utf8.RuneCountInString(category) > 48:
		err = errors.New("请填写作品分类，分类最多 48 字")
	case kind != "single_image" && kind != "image" && kind != "video":
		err = errors.New("请选择单图、图片组或视频")
	case len(utf16.Encode([]rune(prompt))) > 4000:
		err = errors.New("创作说明最多 4000 字符")
	case orderErr != nil || len(order) == 0:
		err = errors.New("请上传投稿作品")
	case agreementVersion == "":
		err = errors.New("请阅读并同意灵感作品上传协议")
	}
	if err != nil {
		Fail(c, http.StatusBadRequest, err.Error())
		return
	}
	if agreementVersion != currentVersion {
		Fail(c, http.StatusConflict, "上传协议已更新，请重新阅读并同意后再提交")
		return
	}

	var pending int64
	if err := s.DB.WithContext(c.Request.Context()).Model(&models.Inspiration{}).
		Where("submitter_id = ? AND published_at IS NULL AND review_status = ?", user.ID, "pending").
		Count(&pending).Error; err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "投稿状态检查失败", err)
		return
	}
	if pending >= inspirationUploadPendingLimit {
		Fail(c, http.StatusTooManyRequests,
			fmt.Sprintf("你还有 %d 个作品待审核，请等待审核完成后再提交", pending))
		return
	}

	files := form.File["files"]
	media, err := prepareInspirationMedia(kind, nil, order, files)
	if err != nil {
		Fail(c, http.StatusBadRequest, err.Error())
		return
	}

	ctx := c.Request.Context()
	newKeys := make([]string, 0, len(files))
	if err := s.storeInspirationFiles(ctx, media, order, files, &newKeys); err != nil {
		s.cleanInspirationFiles(ctx, newKeys)
		_ = c.Error(err)
		FailWithError(c, http.StatusInternalServerError, "投稿文件存储失败，请稍后重试", err)
		return
	}

	now := time.Now()
	submitterID := user.ID
	name := strings.TrimSpace(user.Nickname)
	if name == "" {
		name = user.Phone
	}
	row := models.Inspiration{
		Title: title, Category: category, Kind: kind, Prompt: prompt,
		Media: media, CoverIndex: 0, Revision: 1,
		SubmitterID: &submitterID, SubmitterName: name, ReviewStatus: "pending",
		AgreementTitle: agreementTitle, AgreementHash: currentVersion, AgreementAcceptedAt: &now,
		CreatedAt: now, UpdatedAt: now,
	}
	var errTooManyPending = errors.New("too many pending uploads")
	var currentPending int64
	err = s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var owner models.User
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").First(&owner, user.ID).Error; err != nil {
			return err
		}
		if err := tx.Model(&models.Inspiration{}).
			Where("submitter_id = ? AND published_at IS NULL AND review_status = ?", user.ID, "pending").
			Count(&currentPending).Error; err != nil {
			return err
		}
		if currentPending >= inspirationUploadPendingLimit {
			return errTooManyPending
		}
		return tx.Create(&row).Error
	})
	if err != nil {
		s.cleanInspirationFiles(ctx, newKeys)
		if errors.Is(err, errTooManyPending) {
			Fail(c, http.StatusTooManyRequests,
				fmt.Sprintf("你还有 %d 个作品待审核，请等待审核完成后再提交", currentPending))
			return
		}
		_ = c.Error(err)
		FailWithError(c, http.StatusInternalServerError, "投稿保存失败，请稍后重试", err)
		return
	}
	OK(c, inspirationSubmissionCard(row))
}

func (s *Server) ListMyInspirationUploads(c *gin.Context) {
	user := CurrentUser(c)
	var rows []models.Inspiration
	err := s.DB.WithContext(c.Request.Context()).
		Where("submitter_id = ?", user.ID).
		Omit("Prompt").
		Order("id desc").
		Limit(inspirationUploadSubmissionMax).
		Find(&rows).Error
	if err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "我的投稿加载失败", err)
		return
	}
	items := make([]inspirationSubmissionView, 0, len(rows))
	for _, row := range rows {
		items = append(items, inspirationSubmissionCard(row))
	}
	c.Header("Cache-Control", "no-store")
	OK(c, items)
}

func (s *Server) AdminReviewInspiration(c *gin.Context) {
	var req struct {
		Action string `json:"action"`
		Note   string `json:"note"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		FailBind(c, err, "审核请求参数格式错误")
		return
	}
	action := strings.TrimSpace(req.Action)
	note := strings.TrimSpace(req.Note)
	if action != "approve" && action != "reject" {
		Fail(c, http.StatusBadRequest, "审核操作仅支持通过或驳回")
		return
	}
	if utf8.RuneCountInString(note) > 255 {
		Fail(c, http.StatusBadRequest, "审核备注最多 255 字")
		return
	}

	row, found := s.inspirationByID(c, IDParam(c, "id"), false)
	if !found {
		return
	}
	if row.SubmitterID == nil {
		Fail(c, http.StatusBadRequest, "该作品不是用户投稿，无需审核")
		return
	}

	now := time.Now()
	updates := map[string]interface{}{
		"review_note": note,
		"updated_at":  now,
		"revision":    row.Revision + 1,
	}
	if action == "approve" {
		if strings.TrimSpace(row.Title) == "" || strings.TrimSpace(row.Category) == "" || len(row.Media) == 0 {
			Fail(c, http.StatusBadRequest, "通过审核前请先补全标题、分类和成片")
			return
		}
		updates["review_status"] = "approved"
		if row.PublishedAt == nil {
			updates["published_at"] = now
			row.PublishedAt = &now
		}
		row.ReviewStatus = "approved"
	} else {
		updates["review_status"] = "rejected"
		updates["published_at"] = nil
		row.ReviewStatus = "rejected"
		row.PublishedAt = nil
		if note == "" {
			note = "作品未通过审核，可修改后重新提交"
			updates["review_note"] = note
		}
	}
	result := s.DB.WithContext(c.Request.Context()).Model(&models.Inspiration{}).
		Where("id = ? AND revision = ?", row.ID, row.Revision).Updates(updates)
	if result.Error != nil {
		FailWithError(c, http.StatusServiceUnavailable, "审核结果保存失败", result.Error)
		return
	}
	if result.RowsAffected == 0 {
		Fail(c, http.StatusConflict, "作品已更新，请刷新后重新审核")
		return
	}
	row.Revision++
	row.ReviewNote = note
	row.UpdatedAt = now
	OK(c, adminInspirationDetail(row))
}

func (s *Server) inspirationUploadPolicyView() gin.H {
	enabled, title, content, version := inspirationUploadPolicyFrom(s)
	return gin.H{
		"enabled": enabled, "title": title, "content": content, "version": version,
		"categories": inspirationCategories(s),
		"maxImages":  inspirationImageLimit, "maxImageMB": inspirationImageBytes / (1024 * 1024),
		"maxVideoMB": inspirationVideoBytes / (1024 * 1024),
	}
}

func inspirationCategories(server *Server) []string {
	raw := strings.TrimSpace(server.Setting("inspiration.categories", "[]"))
	var list []string
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		return []string{}
	}
	seen := make(map[string]bool, len(list))
	out := make([]string, 0, len(list))
	for _, item := range list {
		item = strings.TrimSpace(item)
		if item == "" || seen[item] || utf8.RuneCountInString(item) > 48 {
			continue
		}
		seen[item] = true
		out = append(out, item)
	}
	return out
}
