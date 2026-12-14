package httpapi

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"

	"sparkstudio/backend/internal/models"
	"sparkstudio/backend/internal/storage"
)

const storageCacheTTL = 30 * time.Second

func (s *Server) activeStorageConfig() (*models.StorageConfig, error) {
	now := time.Now()
	s.storageMu.RLock()
	if s.storageCfgLoaded && now.Before(s.storageExpires) {
		cfg := s.storageCfg
		s.storageMu.RUnlock()
		return cfg, nil
	}
	s.storageMu.RUnlock()

	var cfg models.StorageConfig
	err := s.DB.Where("enabled = ?", true).Order("id desc").First(&cfg).Error
	var found *models.StorageConfig
	if err == nil {
		copyCfg := cfg
		found = &copyCfg
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}

	s.storageMu.Lock()
	s.storageCfg = found
	s.storageCfgLoaded = true
	s.storageEngines = make(map[string]storage.Engine)
	s.storageExpires = time.Now().Add(storageCacheTTL)
	s.storageMu.Unlock()
	return found, nil
}

func (s *Server) storageEngine() (storage.Engine, error) {
	return s.storageEngineWithLocalDir(s.UploadDir)
}

func (s *Server) storageEngineWithLocalDir(localDir string) (storage.Engine, error) {
	cfg, err := s.activeStorageConfig()
	if err != nil {
		return nil, err
	}
	cacheKey := localDir
	s.storageMu.RLock()
	if s.storageCfgLoaded && time.Now().Before(s.storageExpires) && s.storageEngines != nil {
		if engine, ok := s.storageEngines[cacheKey]; ok {
			s.storageMu.RUnlock()
			return engine, nil
		}
	}
	s.storageMu.RUnlock()

	var engine storage.Engine
	if cfg == nil {
		engine, err = storage.New(storage.Config{
			Provider: "local", LocalDir: localDir, LocalBaseURL: s.PublicURL,
		})
	} else {
		secret := decryptSecret(cfg.SecretKey)
		if cfg.Provider == "" || cfg.Endpoint == "" || cfg.Bucket == "" || cfg.AccessKey == "" || secret == "" {
			return nil, errors.New("当前启用的对象存储配置不完整，请到后台补齐 AccessKey / SecretKey / Bucket")
		}
		engine, err = storage.New(storage.Config{
			Provider: cfg.Provider, Endpoint: cfg.Endpoint, Region: cfg.Region, Bucket: cfg.Bucket,
			AccessKey: cfg.AccessKey, SecretKey: secret, PublicBaseURL: cfg.PublicBaseURL,
			LocalDir: localDir, LocalBaseURL: s.PublicURL,
		})
	}
	if err != nil {
		return nil, err
	}
	s.storageMu.Lock()
	if s.storageCfgLoaded && time.Now().Before(s.storageExpires) {
		if s.storageEngines == nil {
			s.storageEngines = make(map[string]storage.Engine)
		}
		s.storageEngines[cacheKey] = engine
	}
	s.storageMu.Unlock()
	return engine, nil
}

func (s *Server) putObject(ctx context.Context, key string, reader io.Reader, size int64, contentType string) error {
	engine, err := s.storageEngine()
	if err != nil {
		return err
	}
	return engine.Put(ctx, key, reader, size, contentType)
}

func (s *Server) openObject(ctx context.Context, key string) (io.ReadCloser, error) {
	engine, err := s.storageEngine()
	if err != nil {
		return nil, err
	}
	return engine.Open(ctx, key)
}

func (s *Server) deleteObject(ctx context.Context, key string) error {
	if strings.TrimSpace(key) == "" {
		return nil
	}
	engine, err := s.storageEngine()
	if err != nil {
		return err
	}
	return engine.Delete(ctx, key)
}

func (s *Server) objectURL(key string) string {
	key = sanitizeObjectKey(key)
	if key == "" {
		return ""
	}
	if cfg, err := s.activeStorageConfig(); err == nil && cfg != nil {
		provider := strings.ToLower(strings.TrimSpace(cfg.Provider))
		if provider == "" || provider == "local" {
			return strings.TrimRight(s.PublicURL, "/") + "/uploads/" + key
		}
		if publicBaseURL := normalizePublicBaseURL(cfg.PublicBaseURL); publicBaseURL != "" {
			if signedURL, err := s.signedObjectURL(key); err == nil {
				if rebasedURL, err := rebaseObjectURL(signedURL, publicBaseURL, key); err == nil {
					return rebasedURL
				}
			}
		}
	}
	return strings.TrimRight(s.PublicURL, "/") + "/api/v1/media/" + key + "?sig=" + mediaSignature(key)
}

func (s *Server) signedObjectURL(key string) (string, error) {
	engine, err := s.storageEngine()
	if err != nil {
		return "", err
	}
	return engine.SignedURL(context.Background(), key, 24*time.Hour)
}

func rebaseObjectURL(rawURL, publicBaseURL, key string) (string, error) {
	signed, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}
	base, err := url.Parse(publicBaseURL)
	if err != nil {
		return "", err
	}
	base.Path = strings.TrimRight(base.Path, "/") + "/" + strings.TrimLeft(key, "/")
	base.RawPath = ""
	base.RawQuery = signed.RawQuery
	base.Fragment = ""
	return base.String(), nil
}

func (s *Server) assetURL(asset models.Asset) string {
	if strings.TrimSpace(asset.ObjectKey) != "" {
		return s.objectURL(asset.ObjectKey)
	}
	return asset.URL
}

func (s *Server) resolveAssetURLs(assets []models.Asset) {
	for index := range assets {
		assets[index].URL = s.assetURL(assets[index])
	}
}

func normalizePublicBaseURL(raw string) string {
	base := strings.TrimSpace(raw)
	if base == "" {
		return ""
	}
	if !strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://") {
		base = "https://" + strings.TrimLeft(base, "/")
	}
	return strings.TrimRight(base, "/")
}

func mediaSignature(key string) string {
	mac := hmac.New(sha256.New, []byte("sparkstudio-media:"+os.Getenv("JWT_SECRET")+":"+os.Getenv("DATA_ENCRYPTION_KEY")))
	_, _ = mac.Write([]byte(key))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func validMediaSignature(key, signature string) bool {
	expected := mediaSignature(key)
	return hmac.Equal([]byte(expected), []byte(signature))
}

func (s *Server) MediaFile(c *gin.Context) {
	key := strings.TrimPrefix(c.Param("key"), "/")
	if key == "" || sanitizeObjectKey(key) != key || strings.ContainsAny(key, "\\:") {
		Fail(c, http.StatusNotFound, "文件不存在")
		return
	}
	if !validMediaSignature(key, c.Query("sig")) {
		Fail(c, http.StatusForbidden, "文件访问签名无效")
		return
	}
	ctx := c.Request.Context()
	engine, err := s.storageEngine()
	if err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "对象存储暂不可用", err)
		return
	}
	contentType := mime.TypeByExtension(path.Ext(key))
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	disposition := "inline"
	if c.Query("download") == "1" {
		disposition = "attachment"
	}
	if engine.Provider() != "local" && c.GetHeader("Range") != "" && disposition == "inline" && strings.HasPrefix(contentType, "video/") {
		if signed, signErr := engine.SignedURL(ctx, key, 5*time.Minute); signErr == nil {
			c.Header("Cache-Control", "private, no-store")
			c.Redirect(http.StatusTemporaryRedirect, signed)
			return
		}
	}
	reader, err := engine.Open(ctx, key)
	if err != nil {
		FailWithError(c, http.StatusNotFound, "文件不存在或对象存储不可用", err)
		return
	}
	defer reader.Close()
	c.Header("Content-Type", contentType)
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Disposition", fmt.Sprintf(`%s; filename*=UTF-8''%s`, disposition, url.PathEscape(filepath.Base(key))))
	c.Header("Cache-Control", "private, max-age=86400")
	if content, ok := reader.(io.ReadSeeker); ok {
		http.ServeContent(c.Writer, c.Request, path.Base(key), time.Time{}, content)
		return
	}
	if _, err := io.Copy(c.Writer, reader); err != nil && !errors.Is(err, context.Canceled) {
		_ = c.Error(err)
		log.Printf("media stream failed for %s: %v", key, err)
	}
}

func sanitizeObjectKey(key string) string {
	clean := path.Clean("/" + strings.TrimLeft(key, "/"))
	return strings.TrimLeft(clean, "/")
}

func newObjectKey(prefix, ext string) string {
	if !strings.HasPrefix(ext, ".") {
		ext = "." + ext
	}
	return strings.Trim(prefix, "/") + "/" + time.Now().Format("200601/02") + "/" + randomObjectID() + ext
}

func randomObjectID() string {
	return uuid.NewString()
}

var browserUnsafeImageTypes = []string{"heif", "heic", "heix", "hevc", "mif1", "avif", "jxl"}

func browserUnsafeImage(mimeType, ext string) bool {
	value := strings.ToLower(mimeType + " " + ext)
	for _, marker := range browserUnsafeImageTypes {
		if strings.Contains(value, marker) {
			return true
		}
	}
	return false
}

func normalizeStoredImage(ctx context.Context, data []byte, mimeType, ext string) ([]byte, string) {
	if len(data) == 0 || !browserUnsafeImage(mimeType, ext) {
		return data, ext
	}
	converted, err := transcodeImageToJPEG(ctx, data)
	if err != nil || len(converted) == 0 {
		return data, ext
	}
	return converted, ".jpg"
}

func transcodeImageToJPEG(ctx context.Context, data []byte) ([]byte, error) {
	dir, err := os.MkdirTemp("", "sparkstudio-image-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	source := filepath.Join(dir, "source.img")
	target := filepath.Join(dir, "cover.jpg")
	if err := os.WriteFile(source, data, 0o600); err != nil {
		return nil, err
	}
	runCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, ffmpegBinary(),
		"-y", "-hide_banner", "-loglevel", "error",
		"-i", source, "-frames:v", "1", "-q:v", "3", target,
	)
	if output, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("图片转码失败：%s", strings.TrimSpace(string(output)))
	}
	return os.ReadFile(target)
}
