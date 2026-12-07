package httpapi

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"sparkstudio/backend/internal/models"
)

func (s *Server) ListAssets(c *gin.Context) {
	u := CurrentUser(c)
	q := s.DB.Where("owner_user_id = ?", u.ID)
	if k := c.Query("kind"); k != "" && k != "all" {
		q = q.Where("kind = ?", k)
	}
	if kw := strings.TrimSpace(c.Query("q")); kw != "" {
		q = q.Where("name LIKE ?", "%"+kw+"%")
	}
	var list []models.Asset
	if err := q.Order("id desc").Limit(300).Find(&list).Error; err != nil {
		FailWithError(c, 500, "资产列表加载失败", err)
		return
	}
	s.resolveAssetURLs(list)
	OK(c, list)
}

func (s *Server) UploadAsset(c *gin.Context) {
	u := CurrentUser(c)
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 201<<20)
	fh, err := c.FormFile("file")
	if err != nil {
		FailWithError(c, 400, "请选择需要上传的文件", err)
		return
	}
	if fh.Size > 200*1024*1024 {
		Fail(c, 400, "单个文件不能超过 200MB")
		return
	}
	ext := strings.ToLower(filepath.Ext(fh.Filename))
	contentType, allowed := allowedUploadType(ext)
	if !allowed {
		Fail(c, 400, "仅支持 JPG / PNG / WebP / GIF、MP4 / MOV / WebM、Markdown / TXT 文件")
		return
	}
	if strings.HasPrefix(contentType, "image/") && fh.Size > 20<<20 {
		Fail(c, 400, "单张图片不能超过 20 MB")
		return
	}
	name := c.PostForm("name")
	if name == "" {
		name = fh.Filename
	}
	objectKey := newObjectKey("uploads", ext)
	file, err := fh.Open()
	if err != nil {
		FailWithError(c, 400, "无法读取上传文件", err)
		return
	}
	defer file.Close()
	if strings.HasPrefix(contentType, "image/") {
		var signature [512]byte
		size, readErr := file.Read(signature[:])
		if size == 0 || (readErr != nil && readErr != io.EOF) || http.DetectContentType(signature[:size]) != contentType {
			Fail(c, 400, "图片内容与文件格式不匹配")
			return
		}
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			FailWithError(c, 400, "无法读取上传图片", err)
			return
		}
	}
	if err := s.putObject(c.Request.Context(), objectKey, file, fh.Size, contentType); err != nil {
		FailWithError(c, 500, "对象存储上传失败", err)
		return
	}
	kind := detectKind(contentType, name)
	a := models.Asset{
		OwnerUserID: u.ID, Name: name, Kind: kind, Source: "个人上传",
		Size: humanSize(fh.Size), URL: s.objectURL(objectKey),
		ObjectKey: objectKey, MimeType: contentType, Seed: int(time.Now().UnixNano() % 6),
	}
	if err := s.DB.Create(&a).Error; err != nil {
		_ = s.deleteObject(c.Request.Context(), objectKey)
		FailWithError(c, 500, "资产记录创建失败", err)
		return
	}
	OK(c, a)
}

func (s *Server) DeleteAsset(c *gin.Context) {
	u := CurrentUser(c)
	var a models.Asset
	if err := s.DB.Where("id = ? AND owner_user_id = ?", IDParam(c, "id"), u.ID).First(&a).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		Fail(c, 404, "资产不存在")
		return
	} else if err != nil {
		FailWithError(c, 500, "读取资产失败", err)
		return
	}
	if err := s.DB.Delete(&a).Error; err != nil {
		FailWithError(c, 500, "资产记录删除失败", err)
		return
	}
	if err := s.deleteObject(c.Request.Context(), a.ObjectKey); err != nil {
		FailWithError(c, 502, "资产记录已删除，但存储文件删除失败", err)
		return
	}
	OK(c, gin.H{"deleted": true})
}

func (s *Server) BatchDeleteAssets(c *gin.Context) {
	var req struct {
		IDs []uint `json:"ids"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		FailBind(c, err, "批量删除请求参数格式错误")
		return
	}
	if len(req.IDs) == 0 {
		Fail(c, 400, "请选择需要删除的资产")
		return
	}
	u := CurrentUser(c)
	var assets []models.Asset
	if err := s.DB.Where("owner_user_id = ? AND id IN ?", u.ID, req.IDs).Find(&assets).Error; err != nil {
		FailWithError(c, 500, "读取待删除资产失败", err)
		return
	}
	if err := s.DB.Where("owner_user_id = ? AND id IN ?", u.ID, req.IDs).Delete(&models.Asset{}).Error; err != nil {
		FailWithError(c, 500, "批量删除资产记录失败", err)
		return
	}
	var cleanupErr error
	for _, asset := range assets {
		if err := s.deleteObject(c.Request.Context(), asset.ObjectKey); err != nil && cleanupErr == nil {
			cleanupErr = fmt.Errorf("文件 %s 删除失败：%w", asset.Name, err)
		}
	}
	if cleanupErr != nil {
		FailWithError(c, 502, "资产记录已批量删除，但部分存储文件清理失败", cleanupErr)
		return
	}
	OK(c, gin.H{"deleted": len(assets)})
}

func (s *Server) DownloadAssetsZip(c *gin.Context) {
	u := CurrentUser(c)
	raw := c.Query("ids")
	if raw == "" {
		Fail(c, 400, "请选择需要打包的资产")
		return
	}
	parts := strings.Split(raw, ",")
	ids := make([]uint, 0, len(parts))
	for _, p := range parts {
		if n, err := strconv.Atoi(strings.TrimSpace(p)); err == nil && n > 0 {
			ids = append(ids, uint(n))
		}
	}
	var list []models.Asset
	if err := s.DB.Where("owner_user_id = ? AND id IN ?", u.ID, ids).Find(&list).Error; err != nil {
		FailWithError(c, 500, "读取待打包资产失败", err)
		return
	}
	if len(list) == 0 {
		Fail(c, 404, "没有可打包的资产")
		return
	}
	temp, err := os.CreateTemp("", "sparkstudio-assets-*.zip")
	if err != nil {
		FailWithError(c, 500, "创建压缩包失败", err)
		return
	}
	tempName := temp.Name()
	defer func() {
		_ = temp.Close()
		_ = os.Remove(tempName)
	}()
	zw := zip.NewWriter(temp)
	for _, a := range list {
		if a.ObjectKey == "" {
			continue
		}
		f, err := s.openObject(c.Request.Context(), a.ObjectKey)
		if err != nil {
			_ = zw.Close()
			FailWithError(c, 502, fmt.Sprintf("打包资产「%s」失败", a.Name), err)
			return
		}
		w, err := zw.Create(filepath.Base(a.Name))
		if err == nil {
			_, err = io.Copy(w, f)
		}
		closeErr := f.Close()
		if err == nil {
			err = closeErr
		}
		if err != nil {
			_ = zw.Close()
			FailWithError(c, 502, fmt.Sprintf("写入资产「%s」失败", a.Name), err)
			return
		}
	}
	if err := zw.Close(); err != nil {
		FailWithError(c, 500, "完成压缩包失败", err)
		return
	}
	if _, err := temp.Seek(0, io.SeekStart); err != nil {
		FailWithError(c, 500, "读取压缩包失败", err)
		return
	}
	c.Header("Content-Type", "application/zip")
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="sparkstudio-assets-%s.zip"`, time.Now().Format("20060102-150405")))
	if _, err := io.Copy(c.Writer, temp); err != nil {
		_ = c.Error(err)
	}
}

func detectKind(contentType, name string) string {
	ct := strings.ToLower(contentType)
	ext := strings.ToLower(filepath.Ext(name))
	if strings.HasPrefix(ct, "video/") || ext == ".mp4" || ext == ".mov" || ext == ".webm" {
		return "video"
	}
	if strings.Contains(ct, "markdown") || ext == ".md" || ext == ".txt" {
		return "markdown"
	}
	return "image"
}

func allowedUploadType(ext string) (string, bool) {
	types := map[string]string{
		".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".png": "image/png",
		".webp": "image/webp", ".gif": "image/gif",
		".mp4": "video/mp4", ".mov": "video/quicktime", ".webm": "video/webm", ".m4v": "video/x-m4v",
		".md": "text/markdown; charset=utf-8", ".txt": "text/plain; charset=utf-8",
	}
	value, ok := types[strings.ToLower(ext)]
	return value, ok
}

func humanSize(n int64) string {
	if n >= 1024*1024 {
		return fmt.Sprintf("%.1f MB", float64(n)/1024/1024)
	}
	if n >= 1024 {
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	}
	return fmt.Sprintf("%d B", n)
}

func defaultStr(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return v
}

func (s *Server) ListProducts(c *gin.Context) {
	u := CurrentUser(c)
	var list []models.Product
	if err := s.DB.Preload("Images").Where("owner_user_id = ?", u.ID).Order("id desc").Find(&list).Error; err != nil {
		FailWithError(c, 500, "商品列表加载失败", err)
		return
	}
	OK(c, list)
}

type productReq struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Seed        int    `json:"seed"`
	Images      []struct {
		Name string `json:"name"`
		URL  string `json:"url"`
		Seed int    `json:"seed"`
	} `json:"images"`
}

func (s *Server) CreateProduct(c *gin.Context) {
	var req productReq
	if err := c.ShouldBindJSON(&req); err != nil {
		FailBind(c, err, "商品创建请求参数格式错误")
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		Fail(c, 400, "商品名称不能为空")
		return
	}
	u := CurrentUser(c)
	p := models.Product{OwnerUserID: u.ID, Name: req.Name, Description: req.Description, Seed: req.Seed}
	if err := s.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&p).Error; err != nil {
			return err
		}
		return replaceProductImages(tx, p.ID, req)
	}); err != nil {
		FailWithError(c, 500, "商品创建失败", err)
		return
	}
	if err := s.DB.Preload("Images").First(&p, p.ID).Error; err != nil {
		FailWithError(c, 500, "商品已创建，但读取商品资料失败", err)
		return
	}
	OK(c, p)
}

func (s *Server) UpdateProduct(c *gin.Context) {
	var req productReq
	if err := c.ShouldBindJSON(&req); err != nil {
		FailBind(c, err, "商品保存请求参数格式错误")
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		Fail(c, 400, "商品名称不能为空")
		return
	}
	u := CurrentUser(c)
	var p models.Product
	if err := s.DB.Where("id = ? AND owner_user_id = ?", IDParam(c, "id"), u.ID).First(&p).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		Fail(c, 404, "商品不存在")
		return
	} else if err != nil {
		FailWithError(c, 500, "读取商品失败", err)
		return
	}
	p.Name, p.Description, p.Seed = req.Name, req.Description, req.Seed
	if err := s.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(&p).Error; err != nil {
			return err
		}
		if err := tx.Where("product_id = ?", p.ID).Delete(&models.ProductImage{}).Error; err != nil {
			return err
		}
		return replaceProductImages(tx, p.ID, req)
	}); err != nil {
		FailWithError(c, 500, "商品保存失败", err)
		return
	}
	if err := s.DB.Preload("Images").First(&p, p.ID).Error; err != nil {
		FailWithError(c, 500, "商品已保存，但读取商品资料失败", err)
		return
	}
	OK(c, p)
}

func replaceProductImages(tx *gorm.DB, productID uint, req productReq) error {
	for i, img := range req.Images {
		name := img.Name
		if strings.TrimSpace(name) == "" {
			name = fmt.Sprintf("参考图_%02d.png", i+1)
		}
		if err := tx.Create(&models.ProductImage{ProductID: productID, Name: name, URL: img.URL, Seed: img.Seed, SortOrder: i + 1}).Error; err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) DeleteProduct(c *gin.Context) {
	u := CurrentUser(c)
	var p models.Product
	if err := s.DB.Where("id = ? AND owner_user_id = ?", IDParam(c, "id"), u.ID).First(&p).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		Fail(c, 404, "商品不存在")
		return
	} else if err != nil {
		FailWithError(c, 500, "读取商品失败", err)
		return
	}
	if err := s.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("product_id = ?", p.ID).Delete(&models.ProductImage{}).Error; err != nil {
			return err
		}
		return tx.Delete(&p).Error
	}); err != nil {
		FailWithError(c, 500, "商品删除失败", err)
		return
	}
	OK(c, gin.H{"deleted": true})
}

func (s *Server) AssetsHandlerFallback(c *gin.Context) { c.Status(http.StatusNotFound) }
