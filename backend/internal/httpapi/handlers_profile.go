package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"

	"gorm.io/gorm"
	"sparkstudio/backend/internal/egress"
	"sparkstudio/backend/internal/models"
)

type userProviderReq struct {
	Provider     string                     `json:"provider"`
	DisplayName  string                     `json:"displayName"`
	BaseURL      string                     `json:"baseUrl"`
	APIKey       string                     `json:"apiKey"`
	SecretKey    string                     `json:"secretKey"`
	Models       string                     `json:"models"`
	Capability   string                     `json:"capability"`
	ModelConfigs []models.UserProviderModel `json:"modelConfigs"`
	Enabled      bool                       `json:"enabled"`
}

type userRemoteModelsReq struct {
	ProviderID uint   `json:"providerId"`
	Provider   string `json:"provider"`
	BaseURL    string `json:"baseUrl"`
	APIKey     string `json:"apiKey"`
}

func (s *Server) ListUserProviders(c *gin.Context) {
	u := CurrentUser(c)
	var list []models.UserProviderConfig
	if err := s.DB.Where("owner_user_id = ?", u.ID).Order("id desc").Find(&list).Error; err != nil {
		FailWithError(c, 500, "自有模型配置加载失败", err)
		return
	}
	out := make([]gin.H, 0, len(list))
	for _, p := range list {
		out = append(out, gin.H{
			"id": p.ID, "provider": p.Provider, "displayName": p.DisplayName, "baseUrl": p.BaseURL,
			"models": p.Models, "capability": p.Capability, "modelConfigs": userProviderModels(p), "enabled": p.Enabled,
			"hasApiKey": p.APIKey != "", "hasSecretKey": p.SecretKey != "",
			"createdAt": p.CreatedAt, "updatedAt": p.UpdatedAt,
		})
	}
	OK(c, out)
}

func (s *Server) CreateUserProvider(c *gin.Context) {
	var req userProviderReq
	if err := c.ShouldBindJSON(&req); err != nil {
		FailBind(c, err, "自有模型配置请求参数格式错误")
		return
	}
	if err := validateProviderRequest(req); err != nil {
		Fail(c, 400, err.Error())
		return
	}
	u := CurrentUser(c)
	row := models.UserProviderConfig{
		OwnerUserID: u.ID, Provider: req.Provider, DisplayName: req.DisplayName,
		BaseURL: strings.TrimRight(strings.TrimSpace(req.BaseURL), "/"), Enabled: req.Enabled,
	}
	if err := saveUserProviderModels(req, &row); err != nil {
		Fail(c, 400, err.Error())
		return
	}
	apiKey, err := encryptSecret(strings.TrimSpace(req.APIKey))
	if err != nil {
		FailWithError(c, 500, "密钥加密失败", err)
		return
	}
	secretKey, err := encryptSecret(strings.TrimSpace(req.SecretKey))
	if err != nil {
		FailWithError(c, 500, "密钥加密失败", err)
		return
	}
	row.APIKey, row.SecretKey = apiKey, secretKey
	if err := s.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		if !req.Enabled {
			return tx.Model(&row).Update("enabled", false).Error
		}
		return nil
	}); err != nil {
		FailWithError(c, 500, "自有模型配置保存失败", err)
		return
	}
	OK(c, gin.H{"id": row.ID, "saved": true})
}

func (s *Server) UpdateUserProvider(c *gin.Context) {
	var req userProviderReq
	if err := c.ShouldBindJSON(&req); err != nil {
		FailBind(c, err, "自有模型配置保存请求参数格式错误")
		return
	}
	if err := validateProviderRequest(req); err != nil {
		Fail(c, 400, err.Error())
		return
	}
	u := CurrentUser(c)
	var row models.UserProviderConfig
	if err := s.DB.Where("id = ? AND owner_user_id = ?", IDParam(c, "id"), u.ID).First(&row).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		Fail(c, 404, "自有模型配置不存在")
		return
	} else if err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "读取自有模型配置失败", err)
		return
	}
	if err := saveUserProviderModels(req, &row); err != nil {
		Fail(c, 400, err.Error())
		return
	}
	row.Provider, row.DisplayName, row.BaseURL = req.Provider, req.DisplayName, strings.TrimRight(strings.TrimSpace(req.BaseURL), "/")
	row.Enabled = req.Enabled
	if strings.TrimSpace(req.APIKey) != "" {
		encrypted, err := encryptSecret(strings.TrimSpace(req.APIKey))
		if err != nil {
			FailWithError(c, 500, "密钥加密失败", err)
			return
		}
		row.APIKey = encrypted
	}
	if strings.TrimSpace(req.SecretKey) != "" {
		encrypted, err := encryptSecret(strings.TrimSpace(req.SecretKey))
		if err != nil {
			FailWithError(c, 500, "密钥加密失败", err)
			return
		}
		row.SecretKey = encrypted
	}
	if err := s.DB.Save(&row).Error; err != nil {
		FailWithError(c, 500, "自有模型配置保存失败", err)
		return
	}
	OK(c, gin.H{"updated": true})
}

func (s *Server) DeleteUserProvider(c *gin.Context) {
	u := CurrentUser(c)
	res := s.DB.Where("id = ? AND owner_user_id = ?", IDParam(c, "id"), u.ID).Delete(&models.UserProviderConfig{})
	if res.Error != nil {
		FailWithError(c, 500, "自有模型配置删除失败", res.Error)
		return
	}
	if res.RowsAffected == 0 {
		Fail(c, 404, "自有模型配置不存在")
		return
	}
	OK(c, gin.H{"deleted": true})
}

func (s *Server) ListUserRemoteModels(c *gin.Context) {
	var req userRemoteModelsReq
	if err := c.ShouldBindJSON(&req); err != nil {
		FailBind(c, err, "拉取自有模型请求参数格式错误")
		return
	}

	u := CurrentUser(c)
	if req.ProviderID > 0 {
		var saved models.UserProviderConfig
		if err := s.DB.Where("id = ? AND owner_user_id = ?", req.ProviderID, u.ID).First(&saved).Error; errors.Is(err, gorm.ErrRecordNotFound) {
			Fail(c, 404, "自有模型配置不存在")
			return
		} else if err != nil {
			FailWithError(c, http.StatusServiceUnavailable, "读取自有模型配置失败", err)
			return
		}
		if strings.TrimSpace(req.Provider) == "" {
			req.Provider = saved.Provider
		}
		if strings.TrimSpace(req.BaseURL) == "" {
			req.BaseURL = saved.BaseURL
		}
		if strings.TrimSpace(req.APIKey) == "" {
			req.APIKey = decryptSecret(saved.APIKey)
		}
	}

	if err := validateProviderBaseURL(req.BaseURL); err != nil {
		Fail(c, 400, err.Error())
		return
	}
	if strings.TrimSpace(req.APIKey) == "" {
		Fail(c, 400, "尚未填写 API Key，请先输入或保存供应商密钥后再拉取模型")
		return
	}

	provider := models.ProviderConfig{
		Provider: defaultStr(strings.TrimSpace(req.Provider), "openai"),
		BaseURL:  strings.TrimRight(strings.TrimSpace(req.BaseURL), "/"),
	}
	list, err := fetchRemoteModels(c.Request.Context(), provider, strings.TrimSpace(req.APIKey))
	if err != nil {
		writeRemoteModelsError(c, err)
		return
	}
	OK(c, gin.H{"models": list, "count": len(list)})
}

func validateProviderRequest(req userProviderReq) error {
	if strings.TrimSpace(req.DisplayName) == "" {
		return fmt.Errorf("供应商名称不能为空")
	}
	return validateProviderBaseURL(req.BaseURL)
}

func validateProviderBaseURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return fmt.Errorf("请填写有效的 Base URL")
	}
	if u.Scheme != "https" && !appIsDev() {
		return fmt.Errorf("自有模型 Base URL 必须使用 HTTPS")
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return fmt.Errorf("Base URL 仅支持 HTTP 或 HTTPS")
	}
	if u.User != nil {
		return fmt.Errorf("Base URL 不允许包含用户名或密码")
	}
	if err := egress.ValidateURL(raw); err != nil {
		return err
	}
	return nil
}

type wechatReq struct {
	AccountName string `json:"accountName"`
	AppID       string `json:"appId"`
	AppSecret   string `json:"appSecret"`
	Enabled     bool   `json:"enabled"`
}

func (s *Server) ListWechats(c *gin.Context) {
	u := CurrentUser(c)
	var list []models.WechatAccount
	if err := s.DB.Where("owner_user_id = ?", u.ID).Order("id desc").Find(&list).Error; err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "公众号绑定列表加载失败", err)
		return
	}
	out := make([]gin.H, 0, len(list))
	for _, w := range list {
		out = append(out, gin.H{"id": w.ID, "accountName": w.AccountName, "appId": w.AppID, "enabled": w.Enabled, "hasSecret": w.AppSecret != "", "createdAt": w.CreatedAt})
	}
	OK(c, out)
}

func (s *Server) CreateWechat(c *gin.Context) {
	var req wechatReq
	if err := c.ShouldBindJSON(&req); err != nil {
		FailBind(c, err, "公众号绑定请求参数格式错误")
		return
	}
	if strings.TrimSpace(req.AccountName) == "" || strings.TrimSpace(req.AppID) == "" {
		Fail(c, 400, "公众号名称与 AppID 不能为空")
		return
	}
	u := CurrentUser(c)
	secret, err := encryptSecret(strings.TrimSpace(req.AppSecret))
	if err != nil {
		FailWithError(c, 500, "密钥加密失败", err)
		return
	}
	row := models.WechatAccount{OwnerUserID: u.ID, AccountName: req.AccountName, AppID: req.AppID, AppSecret: secret, Enabled: req.Enabled}
	if err := s.DB.Create(&row).Error; err != nil {
		FailWithError(c, 500, "公众号绑定失败", err)
		return
	}
	OK(c, gin.H{"id": row.ID, "saved": true})
}

func (s *Server) UpdateWechat(c *gin.Context) {
	var req wechatReq
	if err := c.ShouldBindJSON(&req); err != nil {
		FailBind(c, err, "公众号绑定保存请求参数格式错误")
		return
	}
	if strings.TrimSpace(req.AccountName) == "" || strings.TrimSpace(req.AppID) == "" {
		Fail(c, 400, "公众号名称与 AppID 不能为空")
		return
	}
	u := CurrentUser(c)
	var row models.WechatAccount
	if err := s.DB.Where("id = ? AND owner_user_id = ?", IDParam(c, "id"), u.ID).First(&row).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		Fail(c, 404, "公众号绑定不存在")
		return
	} else if err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "读取公众号绑定失败", err)
		return
	}
	row.AccountName, row.AppID, row.Enabled = req.AccountName, req.AppID, req.Enabled
	if strings.TrimSpace(req.AppSecret) != "" {
		encrypted, err := encryptSecret(strings.TrimSpace(req.AppSecret))
		if err != nil {
			FailWithError(c, 500, "密钥加密失败", err)
			return
		}
		row.AppSecret = encrypted
	}
	if err := s.DB.Save(&row).Error; err != nil {
		FailWithError(c, 500, "公众号绑定保存失败", err)
		return
	}
	OK(c, gin.H{"updated": true})
}

func (s *Server) DeleteWechat(c *gin.Context) {
	u := CurrentUser(c)
	res := s.DB.Where("id = ? AND owner_user_id = ?", IDParam(c, "id"), u.ID).Delete(&models.WechatAccount{})
	if res.Error != nil {
		FailWithError(c, 500, "公众号绑定删除失败", res.Error)
		return
	}
	if res.RowsAffected == 0 {
		Fail(c, 404, "公众号绑定不存在")
		return
	}
	OK(c, gin.H{"deleted": true})
}

func (s *Server) EgressIP(c *gin.Context) {
	OK(c, gin.H{"ip": s.Setting("server.egressIp", "")})
}
