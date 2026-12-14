package httpapi

import (
	"bytes"
	"context"
	"errors"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"sparkstudio/backend/internal/models"
	"sparkstudio/backend/internal/storage"
)

const (
	identityImageLimit = 5 * 1024 * 1024
	identityImageSide  = 4096
	siteNameKey        = "site.name"
	siteLogoKey        = "site.logoKey"
	siteFaviconKey     = "site.faviconKey"
	defaultSiteName    = "SparkStudio"
)

type identityImage struct {
	data []byte
	ext  string
	mime string
}

func readIdentityImage(header *multipart.FileHeader) (*identityImage, error) {
	if header.Size > identityImageLimit {
		return nil, errors.New("图片不能超过 5 MB")
	}
	file, err := header.Open()
	if err != nil {
		return nil, errors.New("无法打开图片")
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, identityImageLimit+1))
	if err != nil {
		return nil, errors.New("无法读取图片")
	}
	if len(data) > identityImageLimit {
		return nil, errors.New("图片不能超过 5 MB")
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "jpeg" && format != "png") {
		return nil, errors.New("请选择有效的 JPG 或 PNG 图片")
	}
	if config.Width < 1 || config.Height < 1 || config.Width > identityImageSide || config.Height > identityImageSide {
		return nil, errors.New("图片宽高不能超过 4096 像素")
	}
	if _, _, err := image.Decode(bytes.NewReader(data)); err != nil {
		return nil, errors.New("图片内容不完整，请重新选择")
	}
	if format == "png" {
		return &identityImage{data: data, ext: ".png", mime: "image/png"}, nil
	}
	return &identityImage{data: data, ext: ".jpg", mime: "image/jpeg"}, nil
}

func (img *identityImage) store(ctx context.Context, engine storage.Engine, prefix string) (string, error) {
	key := newObjectKey(prefix, img.ext)
	if err := engine.Put(ctx, key, bytes.NewReader(img.data), int64(len(img.data)), img.mime); err != nil {
		deleteIdentityImages(ctx, engine, key)
		return "", err
	}
	return key, nil
}

func deleteIdentityImages(ctx context.Context, engine storage.Engine, keys ...string) {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	for _, key := range keys {
		if key != "" {
			_ = engine.Delete(cleanup, key)
		}
	}
}

func identityImageURL(key, prefix string) string {
	if !strings.HasPrefix(key, prefix+"/") || sanitizeObjectKey(key) != key {
		return ""
	}
	return "/api/v1/media/" + key + "?sig=" + mediaSignature(key)
}

func accountUser(user models.User) any {
	return struct {
		models.User
		AvatarURL string `json:"avatarUrl"`
	}{user, identityImageURL(user.AvatarKey, "avatars")}
}

func (s *Server) UploadAvatar(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, identityImageLimit+64*1024)
	form, err := c.MultipartForm()
	if err != nil {
		FailWithError(c, http.StatusBadRequest, "请选择不超过 5 MB 的 JPG 或 PNG 图片", err)
		return
	}
	defer form.RemoveAll()
	files := form.File["file"]
	if len(files) != 1 {
		Fail(c, http.StatusBadRequest, "请选择一张头像图片")
		return
	}
	img, err := readIdentityImage(files[0])
	if err != nil {
		Fail(c, http.StatusBadRequest, err.Error())
		return
	}

	ctx := c.Request.Context()
	engine, err := s.storageEngine()
	if err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "头像存储暂不可用", err)
		return
	}
	key, err := img.store(ctx, engine, "avatars")
	if err != nil {
		FailWithError(c, http.StatusBadGateway, "头像上传失败，请重试", err)
		return
	}
	user := CurrentUser(c)
	result := s.DB.WithContext(ctx).Model(&models.User{}).
		Where("id = ? AND COALESCE(avatar_key, '') = ?", user.ID, user.AvatarKey).
		Update("avatar_key", key)
	if result.Error != nil {
		deleteIdentityImages(ctx, engine, key)
		FailWithError(c, http.StatusInternalServerError, "头像保存失败，请重试", result.Error)
		return
	}
	if result.RowsAffected != 1 {
		deleteIdentityImages(ctx, engine, key)
		Fail(c, http.StatusConflict, "头像已在其他页面更新，请刷新后重试")
		return
	}
	deleteIdentityImages(ctx, engine, user.AvatarKey)
	OK(c, gin.H{"avatarUrl": identityImageURL(key, "avatars")})
}

type siteBranding struct {
	Name       string `json:"name"`
	LogoURL    string `json:"logoUrl"`
	FaviconURL string `json:"faviconUrl"`
}

func loadBrandingSettings(db *gorm.DB) (map[string]string, error) {
	var rows []models.SystemSetting
	err := db.Where("`key` IN ?", []string{siteNameKey, siteLogoKey, siteFaviconKey}).Find(&rows).Error
	settings := make(map[string]string, len(rows))
	for _, row := range rows {
		settings[row.Key] = row.Value
	}
	return settings, err
}

func brandingView(settings map[string]string) siteBranding {
	return siteBranding{
		Name:       defaultStr(strings.TrimSpace(settings[siteNameKey]), defaultSiteName),
		LogoURL:    identityImageURL(settings[siteLogoKey], "branding"),
		FaviconURL: identityImageURL(settings[siteFaviconKey], "branding"),
	}
}

func publicSiteBranding(db *gorm.DB) (siteBranding, error) {
	settings, err := loadBrandingSettings(db)
	if err != nil {
		return siteBranding{}, err
	}
	return brandingView(settings), nil
}

func (s *Server) AdminGetBranding(c *gin.Context) {
	settings, err := loadBrandingSettings(s.DB.WithContext(c.Request.Context()))
	if err != nil {
		FailWithError(c, http.StatusInternalServerError, "网站品牌加载失败", err)
		return
	}
	OK(c, brandingView(settings))
}

type brandingImageField struct {
	name   string
	label  string
	remove string
	key    string
	image  *identityImage
}

func (s *Server) AdminUpdateBranding(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2*identityImageLimit+64*1024)
	form, err := c.MultipartForm()
	if err != nil {
		FailWithError(c, http.StatusBadRequest, "请使用单张不超过 5 MB 的 JPG 或 PNG 图片", err)
		return
	}
	defer form.RemoveAll()
	name := strings.TrimSpace(c.PostForm("name"))
	if name == "" || utf8.RuneCountInString(name) > 64 {
		Fail(c, http.StatusBadRequest, "网站名称需填写 1–64 个字符")
		return
	}

	fields := []brandingImageField{
		{name: "logo", label: "网站 Logo", remove: "removeLogo", key: siteLogoKey},
		{name: "favicon", label: "浏览器标签页图标", remove: "removeFavicon", key: siteFaviconKey},
	}
	mediaChanged := false
	for index := range fields {
		field := &fields[index]
		files := form.File[field.name]
		if len(files) > 1 {
			Fail(c, http.StatusBadRequest, field.label+"只能上传一张图片")
			return
		}
		if len(files) == 1 {
			field.image, err = readIdentityImage(files[0])
			if err != nil {
				Fail(c, http.StatusBadRequest, field.label+"："+err.Error())
				return
			}
		}
		mediaChanged = mediaChanged || field.image != nil || c.PostForm(field.remove) == "true"
	}

	ctx := c.Request.Context()
	var engine storage.Engine
	var uploadedKeys, replacedKeys []string
	changes := map[string]string{siteNameKey: name}
	if mediaChanged {
		engine, err = s.storageEngine()
		if err != nil {
			FailWithError(c, http.StatusServiceUnavailable, "图片存储暂不可用", err)
			return
		}
		for _, field := range fields {
			if field.image != nil {
				key, err := field.image.store(ctx, engine, "branding")
				if err != nil {
					deleteIdentityImages(ctx, engine, uploadedKeys...)
					FailWithError(c, http.StatusBadGateway, field.label+"上传失败，请重试", err)
					return
				}
				changes[field.key] = key
				uploadedKeys = append(uploadedKeys, key)
			} else if c.PostForm(field.remove) == "true" {
				changes[field.key] = ""
			}
		}
	}

	var settings map[string]string
	err = s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var siteName models.SystemSetting
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&siteName, "`key` = ?", siteNameKey).Error; err != nil {
			return err
		}
		settings, err = loadBrandingSettings(tx)
		if err != nil {
			return err
		}
		rows := make([]models.SystemSetting, 0, len(changes))
		for key, value := range changes {
			if key != siteNameKey && identityImageURL(settings[key], "branding") != "" {
				replacedKeys = append(replacedKeys, settings[key])
			}
			rows = append(rows, models.SystemSetting{Key: key, Value: value})
			settings[key] = value
		}
		return tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&rows).Error
	})
	if err != nil {
		if len(uploadedKeys) > 0 {
			deleteIdentityImages(ctx, engine, uploadedKeys...)
		}
		FailWithError(c, http.StatusInternalServerError, "网站品牌保存失败", err)
		return
	}
	s.invalidateSettingsCache()
	if len(replacedKeys) > 0 {
		deleteIdentityImages(ctx, engine, replacedKeys...)
	}
	OK(c, brandingView(settings))
}
