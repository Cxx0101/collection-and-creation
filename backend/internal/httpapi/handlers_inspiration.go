package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"sparkstudio/backend/internal/models"
)

const (
	inspirationPageSize    = 24
	inspirationImageLimit  = 12
	inspirationImageBytes  = 20 * 1024 * 1024
	inspirationVideoBytes  = 200 * 1024 * 1024
	inspirationUploadBytes = inspirationImageLimit*inspirationImageBytes + 1024*1024
)

type inspirationMediaView struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url"`
}

type inspirationCard struct {
	ID         uint   `json:"id"`
	Title      string `json:"title"`
	Category   string `json:"category"`
	Kind       string `json:"kind"`
	MediaCount int    `json:"mediaCount"`
	CoverURL   string `json:"coverUrl"`
}

func inspirationMediaPath(id uint, key string) string {
	return fmt.Sprintf("/api/v1/public/inspirations/%d/media/%s", id, path.Base(key))
}

func inspirationCardView(row models.Inspiration, preview bool) inspirationCard {
	card := inspirationCard{ID: row.ID, Title: row.Title, Category: row.Category, Kind: row.Kind, MediaCount: len(row.Media)}
	if row.CoverIndex >= 0 && row.CoverIndex < len(row.Media) {
		card.CoverURL = inspirationMediaViewFor(row.ID, row.Media[row.CoverIndex], preview).URL
	}
	return card
}

func inspirationMediaViewFor(id uint, media models.InspirationMedia, preview bool) inspirationMediaView {
	url := inspirationMediaPath(id, media.Key)
	if preview {
		expires := strconv.FormatInt(time.Now().Add(30*time.Minute).Unix(), 10)
		url += "?expires=" + expires + "&preview=" + mediaSignature("inspiration-preview:"+media.Key+":"+expires)
	}
	return inspirationMediaView{ID: path.Base(media.Key), Name: media.Name, URL: url}
}

func inspirationMediaViews(row models.Inspiration, preview bool) []inspirationMediaView {
	media := make([]inspirationMediaView, 0, len(row.Media))
	for _, item := range row.Media {
		media = append(media, inspirationMediaViewFor(row.ID, item, preview))
	}
	return media
}

func (s *Server) ListPublicInspirations(c *gin.Context) {
	page, _ := strconv.Atoi(c.Query("page"))
	if page < 1 || page > 10000 {
		page = 1
	}
	published := s.DB.WithContext(c.Request.Context()).Model(&models.Inspiration{}).
		Where("published_at IS NOT NULL").Session(&gorm.Session{})
	query := published
	if category := strings.TrimSpace(c.Query("category")); category != "" {
		if utf8.RuneCountInString(category) > 48 {
			Fail(c, http.StatusBadRequest, "分类最多 48 字")
			return
		}
		query = query.Where("category = ?", category)
	}
	if kind := c.Query("kind"); kind == "image" {
		query = query.Where("kind IN ?", []string{"image", "single_image"})
	} else if kind == "video" {
		query = query.Where("kind = ?", kind)
	}
	if keyword := strings.TrimSpace(c.Query("q")); keyword != "" {
		keyword = strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(keyword)
		pattern := "%" + keyword + "%"
		query = query.Where("(title LIKE ? ESCAPE '!' OR category LIKE ? ESCAPE '!')", pattern, pattern)
	}
	var rows []models.Inspiration
	err := query.Omit("Prompt").Order("published_at desc, id desc").Offset((page - 1) * inspirationPageSize).Limit(inspirationPageSize + 1).Find(&rows).Error
	if err != nil {
		FailWithError(c, http.StatusInternalServerError, "灵感列表加载失败", err)
		return
	}
	hasMore := len(rows) > inspirationPageSize
	if hasMore {
		rows = rows[:inspirationPageSize]
	}
	items := make([]inspirationCard, 0, len(rows))
	for _, row := range rows {
		items = append(items, inspirationCardView(row, false))
	}
	categories := make([]string, 0)
	if err := published.Where("category <> ''").Distinct("category").Order("category").Pluck("category", &categories).Error; err != nil {
		FailWithError(c, http.StatusInternalServerError, "灵感分类加载失败", err)
		return
	}
	c.Header("Cache-Control", "no-store")
	OK(c, gin.H{"items": items, "hasMore": hasMore, "categories": categories})
}

func (s *Server) inspirationByID(c *gin.Context, id uint, publishedOnly bool) (models.Inspiration, bool) {
	var row models.Inspiration
	if id == 0 {
		Fail(c, http.StatusNotFound, "灵感作品不存在或已下架")
		return row, false
	}
	query := s.DB.Where("id = ?", id)
	if publishedOnly {
		query = query.Where("published_at IS NOT NULL")
	}
	if err := query.First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			Fail(c, http.StatusNotFound, "灵感作品不存在或已下架")
		} else {
			FailWithError(c, http.StatusInternalServerError, "灵感作品读取失败", err)
		}
		return row, false
	}
	c.Header("Cache-Control", "no-store")
	return row, true
}

func (s *Server) GetPublicInspiration(c *gin.Context) {
	row, found := s.inspirationByID(c, IDParam(c, "id"), true)
	if found {
		OK(c, struct {
			inspirationCard
			Media         []inspirationMediaView `json:"media"`
			CoverIndex    int                    `json:"coverIndex"`
			SubmittedName string                 `json:"submittedName,omitempty"`
		}{inspirationCardView(row, false), inspirationMediaViews(row, false), row.CoverIndex, publicSubmitterName(row.SubmitterName)})
	}
}

func publicSubmitterName(name string) string {
	name = strings.TrimSpace(name)
	if len(name) == 11 && name[0] == '1' {
		digits := true
		for _, char := range name {
			if char < '0' || char > '9' {
				digits = false
				break
			}
		}
		if digits {
			return name[:3] + "****" + name[7:]
		}
	}
	return name
}

func (s *Server) GetInspirationPrompt(c *gin.Context) {
	row, found := s.inspirationByID(c, IDParam(c, "id"), true)
	if found {
		OK(c, gin.H{"tool": inspirationMediaKind(row.Kind), "prompt": row.Prompt})
	}
}

func inspirationMediaKind(kind string) string {
	if kind == "single_image" {
		return "image"
	}
	return kind
}

func (s *Server) inspirationLocalDir() string {
	return filepath.Clean(s.UploadDir) + "-inspiration"
}

func (s *Server) PublicInspirationMedia(c *gin.Context) {
	row, found := s.inspirationByID(c, IDParam(c, "id"), false)
	if !found {
		return
	}
	for _, media := range row.Media {
		if path.Base(media.Key) != c.Param("file") {
			continue
		}
		if row.PublishedAt == nil {
			expires := c.Query("expires")
			expiry, _ := strconv.ParseInt(expires, 10, 64)
			if expiry < time.Now().Unix() || !validMediaSignature("inspiration-preview:"+media.Key+":"+expires, c.Query("preview")) {
				break
			}
		}
		ctx := c.Request.Context()
		engine, err := s.storageEngineWithLocalDir(s.inspirationLocalDir())
		if err != nil {
			FailWithError(c, http.StatusServiceUnavailable, "作品媒体暂时不可用", err)
			return
		}
		if engine.Provider() != "local" {
			c.Header("Cache-Control", "private, no-store")
			signed, err := engine.SignedURL(ctx, media.Key, 15*time.Minute)
			if err != nil {
				FailWithError(c, http.StatusServiceUnavailable, "作品媒体暂时不可用", err)
				return
			}
			c.Redirect(http.StatusTemporaryRedirect, signed)
			return
		}
		if row.PublishedAt != nil {
			c.Header("Cache-Control", "public, max-age=3600")
		} else {
			c.Header("Cache-Control", "private, no-store")
		}
		reader, err := engine.Open(ctx, media.Key)
		if err != nil {
			FailWithError(c, http.StatusServiceUnavailable, "作品媒体读取失败", err)
			return
		}
		defer reader.Close()
		content, ok := reader.(io.ReadSeeker)
		if !ok {
			Fail(c, http.StatusServiceUnavailable, "作品媒体不支持分段读取")
			return
		}
		c.Header("Content-Type", media.MimeType)
		c.Header("X-Content-Type-Options", "nosniff")
		modTime := time.Time{}
		if row.PublishedAt != nil {
			modTime = row.UpdatedAt
		}
		http.ServeContent(c.Writer, c.Request, path.Base(media.Key), modTime, content)
		return
	}
	Fail(c, http.StatusNotFound, "作品媒体不存在")
}

func (s *Server) AdminListInspirations(c *gin.Context) {
	var rows []models.Inspiration
	if err := s.DB.Omit("Prompt").Order("id desc").Find(&rows).Error; err != nil {
		FailWithError(c, http.StatusInternalServerError, "灵感列表加载失败", err)
		return
	}
	submitterIDs := make([]uint, 0, len(rows))
	for _, row := range rows {
		if row.SubmitterID != nil {
			submitterIDs = append(submitterIDs, *row.SubmitterID)
		}
	}
	submitters, err := userBriefMap(s, submitterIDs)
	if err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "投稿用户信息加载失败", err)
		return
	}
	type listItem struct {
		inspirationCard
		Published     bool       `json:"published"`
		ReviewStatus  string     `json:"reviewStatus"`
		ReviewNote    string     `json:"reviewNote"`
		Submitter     gin.H      `json:"submitter,omitempty"`
		SubmittedName string     `json:"submittedName,omitempty"`
		SubmittedAt   *time.Time `json:"submittedAt,omitempty"`
	}
	items := make([]listItem, 0, len(rows))
	for _, row := range rows {
		item := listItem{
			inspirationCard: inspirationCardView(row, true),
			Published:       row.PublishedAt != nil,
			ReviewStatus:    inspirationReviewStatus(row),
			ReviewNote:      row.ReviewNote,
			SubmittedName:   row.SubmitterName,
		}
		if row.SubmitterID != nil {
			item.Submitter = submitters[*row.SubmitterID]
			created := row.CreatedAt
			item.SubmittedAt = &created
		}
		items = append(items, item)
	}
	OK(c, items)
}

func adminInspirationDetail(row models.Inspiration) any {
	var submittedAt *time.Time
	if row.SubmitterID != nil {
		created := row.CreatedAt
		submittedAt = &created
	}
	return struct {
		inspirationCard
		Prompt        string                 `json:"prompt"`
		Media         []inspirationMediaView `json:"media"`
		CoverIndex    int                    `json:"coverIndex"`
		Revision      uint                   `json:"revision"`
		Published     bool                   `json:"published"`
		ReviewStatus  string                 `json:"reviewStatus"`
		ReviewNote    string                 `json:"reviewNote"`
		SubmitterID   *uint                  `json:"submitterId,omitempty"`
		SubmittedName string                 `json:"submittedName,omitempty"`
		SubmittedAt   *time.Time             `json:"submittedAt,omitempty"`
	}{inspirationCardView(row, true), row.Prompt, inspirationMediaViews(row, true), row.CoverIndex,
		row.Revision, row.PublishedAt != nil, inspirationReviewStatus(row), row.ReviewNote,
		row.SubmitterID, row.SubmitterName, submittedAt}
}

func (s *Server) AdminGetInspiration(c *gin.Context) {
	row, found := s.inspirationByID(c, IDParam(c, "id"), false)
	if found {
		OK(c, adminInspirationDetail(row))
	}
}

func (s *Server) AdminSaveInspiration(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, inspirationUploadBytes)
	form, err := c.MultipartForm()
	if err != nil {
		FailWithError(c, http.StatusBadRequest, "无法读取上传内容，或文件总大小超出限制", err)
		return
	}
	defer form.RemoveAll()

	var row models.Inspiration
	if c.Param("id") != "" {
		var found bool
		row, found = s.inspirationByID(c, IDParam(c, "id"), false)
		if !found {
			return
		}
		revision, err := strconv.ParseUint(c.PostForm("revision"), 10, 64)
		if err != nil || revision != uint64(row.Revision) {
			Fail(c, http.StatusConflict, "作品已更新，请重新打开后再保存")
			return
		}
	}

	title := strings.TrimSpace(c.PostForm("title"))
	category := strings.TrimSpace(c.PostForm("category"))
	prompt := strings.TrimSpace(c.PostForm("prompt"))
	kind := c.PostForm("kind")
	published, publishErr := strconv.ParseBool(c.PostForm("published"))
	coverIndex, coverErr := strconv.Atoi(c.PostForm("coverIndex"))
	var order []string
	orderErr := json.Unmarshal([]byte(c.PostForm("mediaOrder")), &order)
	switch {
	case title == "" || utf8.RuneCountInString(title) > 120 || utf8.RuneCountInString(category) > 48:
		err = errors.New("请填写作品标题，标题最多 120 字，分类最多 48 字")
	case kind != "single_image" && kind != "image" && kind != "video":
		err = errors.New("请选择单图、图片组或视频")
	case len(utf16.Encode([]rune(prompt))) > 4000:
		err = errors.New("提示词最多 4000 字符")
	case publishErr != nil || coverErr != nil || orderErr != nil || coverIndex < 0 ||
		(len(order) > 0 && coverIndex >= len(order)) || (len(order) == 0 && coverIndex != 0):
		err = errors.New("作品媒体顺序或封面无效")
	case published && (category == "" || prompt == "" || len(order) == 0):
		err = errors.New("发布前请填写分类、提示词，并上传成片")
	}
	if err != nil {
		Fail(c, http.StatusBadRequest, err.Error())
		return
	}
	files := form.File["files"]
	media, err := prepareInspirationMedia(kind, row.Media, order, files)
	if err != nil {
		Fail(c, http.StatusBadRequest, err.Error())
		return
	}

	ctx := c.Request.Context()
	previousMedia := row.Media
	newKeys := make([]string, 0, len(files))
	if len(files) > 0 {
		if err := s.storeInspirationFiles(ctx, media, order, files, &newKeys); err != nil {
			s.cleanInspirationFiles(ctx, newKeys)
			_ = c.Error(err)
			FailWithError(c, http.StatusInternalServerError, "成片存储失败，请检查媒体存储配置后重试", err)
			return
		}
	}
	row.Title, row.Category, row.Kind, row.Prompt = title, category, kind, prompt
	row.Media, row.CoverIndex = media, coverIndex
	if !published {
		row.PublishedAt = nil
	} else if row.PublishedAt == nil {
		now := time.Now()
		row.PublishedAt = &now
	}
	if row.SubmitterID != nil && published {
		row.ReviewStatus = "approved"
	}
	row.Revision++
	if row.ID == 0 {
		err = s.DB.Create(&row).Error
	} else {
		result := s.DB.Model(&row).Where("revision = ?", row.Revision-1).Select(
			"Title", "Category", "Kind", "Prompt", "Media", "CoverIndex", "ReviewStatus", "PublishedAt", "Revision", "UpdatedAt",
		).Updates(&row)
		err = result.Error
		if err == nil && result.RowsAffected == 0 {
			s.cleanInspirationFiles(ctx, newKeys)
			Fail(c, http.StatusConflict, "作品已更新，请重新打开后再保存")
			return
		}
	}
	if err != nil {
		s.cleanInspirationFiles(ctx, newKeys)
		_ = c.Error(err)
		FailWithError(c, http.StatusInternalServerError, "灵感作品保存失败", err)
		return
	}
	retained := make(map[string]bool, len(media))
	for _, item := range media {
		retained[item.Key] = true
	}
	var removedKeys []string
	for _, item := range previousMedia {
		if !retained[item.Key] {
			removedKeys = append(removedKeys, item.Key)
		}
	}
	s.cleanInspirationFiles(ctx, removedKeys)
	OK(c, adminInspirationDetail(row))
}

func prepareInspirationMedia(kind string, previous []models.InspirationMedia, order []string, files []*multipart.FileHeader) ([]models.InspirationMedia, error) {
	switch {
	case kind == "single_image" && len(order) > 1:
		return nil, errors.New("单图作品只能上传 1 张图片")
	case kind == "video" && len(order) > 1:
		return nil, errors.New("视频作品只能上传 1 条视频")
	case len(order) > inspirationImageLimit:
		return nil, errors.New("图片组最多上传 12 张图片")
	}
	mediaKind := inspirationMediaKind(kind)
	existing := make(map[string]models.InspirationMedia, len(previous))
	for _, item := range previous {
		existing[path.Base(item.Key)] = item
	}
	media := make([]models.InspirationMedia, 0, len(order))
	fileIndex := 0
	for _, id := range order {
		if id != "" {
			item, ok := existing[id]
			if !ok || !strings.HasPrefix(item.MimeType, mediaKind+"/") {
				return nil, errors.New("成片必须属于当前作品并与作品类型一致")
			}
			media = append(media, item)
			delete(existing, id)
			continue
		}
		if fileIndex >= len(files) {
			return nil, errors.New("上传文件与媒体顺序不匹配")
		}
		item, err := inspectInspirationFile(mediaKind, files[fileIndex])
		if err != nil {
			return nil, err
		}
		media = append(media, item)
		fileIndex++
	}
	if fileIndex != len(files) {
		return nil, errors.New("上传文件与媒体顺序不匹配")
	}
	return media, nil
}

func inspectInspirationFile(kind string, header *multipart.FileHeader) (models.InspirationMedia, error) {
	var media models.InspirationMedia
	ext := strings.ToLower(filepath.Ext(header.Filename))
	mimeType, allowed := allowedUploadType(ext)
	if !allowed || !strings.HasPrefix(mimeType, kind+"/") || (kind == "video" && ext != ".mp4" && ext != ".webm") {
		return media, errors.New("仅支持 JPG、PNG、WebP、GIF 图片或 MP4、WebM 视频")
	}
	limit := int64(inspirationImageBytes)
	if kind == "video" {
		limit = inspirationVideoBytes
	}
	if header.Size <= 0 || header.Size > limit {
		return media, fmt.Errorf("文件必须有内容，且单个文件不能超过 %d MB", limit/(1024*1024))
	}
	file, err := header.Open()
	if err != nil {
		return media, errors.New("无法读取上传文件")
	}
	defer file.Close()
	var head [512]byte
	length, _ := io.ReadFull(file, head[:])
	if http.DetectContentType(head[:length]) != mimeType {
		return media, errors.New("文件内容与所选格式不一致")
	}
	return models.InspirationMedia{
		Key: newObjectKey("inspirations", ext), Name: filepath.Base(header.Filename), MimeType: mimeType,
	}, nil
}

func (s *Server) storeInspirationFiles(ctx context.Context, media []models.InspirationMedia, order []string, files []*multipart.FileHeader, newKeys *[]string) error {
	engine, err := s.storageEngineWithLocalDir(s.inspirationLocalDir())
	if err != nil {
		return err
	}
	fileIndex := 0
	for index, id := range order {
		if id != "" {
			continue
		}
		header := files[fileIndex]
		fileIndex++
		file, err := header.Open()
		if err != nil {
			return err
		}
		item := media[index]
		*newKeys = append(*newKeys, item.Key)
		err = engine.Put(ctx, item.Key, file, header.Size, item.MimeType)
		file.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) cleanInspirationFiles(ctx context.Context, keys []string) {
	if len(keys) == 0 {
		return
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	engine, err := s.storageEngineWithLocalDir(s.inspirationLocalDir())
	if err == nil {
		for _, key := range keys {
			_ = engine.Delete(cleanup, key)
		}
	}
}
