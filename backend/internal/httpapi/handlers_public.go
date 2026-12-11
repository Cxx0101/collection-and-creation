package httpapi

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"sparkstudio/backend/internal/models"
)

func (s *Server) PublicConfig(c *gin.Context) {
	ctx := c.Request.Context()
	var packages []models.CreditPackage
	if err := s.DB.WithContext(ctx).Where("enabled = ?", true).Order("sort_order asc, id asc").Find(&packages).Error; err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "公开套餐配置加载失败", err)
		return
	}
	var providers []models.ProviderConfig
	if err := s.DB.WithContext(ctx).Preload("Models").Where("enabled = ?", true).Order("sort_order asc, id asc").Find(&providers).Error; err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "公开模型配置加载失败", err)
		return
	}
	modelsOut := make([]gin.H, 0)
	for _, p := range providers {
		for _, m := range p.Models {
			if !m.Enabled {
				continue
			}
			modelsOut = append(modelsOut, gin.H{
				"id": m.ID, "providerId": p.ID, "provider": p.Provider, "providerName": p.DisplayName,
				"modelId": m.ModelID, "displayName": m.DisplayName, "capability": m.Capability,
				"unit": m.Unit, "credits": m.Credits,
				"credits480p": m.Credits480P, "credits720p": m.Credits720P, "credits1080p": m.Credits1080P,
				"supportsVideoRef": m.SupportsVideoRef, "maxRefImages": m.MaxRefImages,
				"value": "platform:" + m.ModelID, "source": "platform",
			})
		}
	}
	var tk models.TikhubConfig
	if err := s.DB.WithContext(ctx).First(&tk).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		FailWithError(c, http.StatusServiceUnavailable, "公开采集配置加载失败", err)
		return
	}
	basePrice := tk.CreditsPerPage
	if basePrice <= 0 {
		basePrice = 10
	}
	platformPricing := make(map[string]int64, len(collectionPlatformNames))
	for platform := range collectionPlatformNames {
		platformPricing[platform] = creditsPerPage(tk, platform)
	}
	fyepayReady := s.fyepayEnabled() && s.fyepayReady()
	alipayDirectEnabled := s.SettingBool("payment.alipay.enabled", false)
	wechatDirectEnabled := s.SettingBool("payment.wechat.enabled", false)
	provider := "direct"
	if fyepayReady {
		provider = "fyepay"
	}
	site, err := publicSiteBranding(s.DB.WithContext(ctx))
	if err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "公开站点品牌加载失败", err)
		return
	}
	OK(c, gin.H{
		"registration": gin.H{
			"enabled":      s.SettingBool("registration.enabled", true),
			"smsRequired":  s.SettingBool("registration.smsRequired", false),
			"giftCredits":  s.SettingInt("registration.giftCredits", 100),
			"contactAdmin": s.Setting("registration.contactAdmin", "请联系管理员重置密码。"),
		},
		"site":     site,
		"packages": packages,
		"models":   modelsOut,
		"collection": gin.H{
			"creditsPerPage":  basePrice,
			"enabled":         tk.Enabled,
			"platformPricing": platformPricing,
		},
		"inspirationUpload": s.inspirationUploadPolicyView(),
		"payments": gin.H{
			"alipayEnabled":       alipayDirectEnabled,
			"wechatEnabled":       wechatDirectEnabled,
			"alipayDirectEnabled": alipayDirectEnabled,
			"wechatDirectEnabled": wechatDirectEnabled,
			"fyepayEnabled":       fyepayReady,
			"mockMode":            s.mockPaymentsEnabled(),
			"provider":            provider,
		},
	})
}

func (s *Server) ListPublicPackages(c *gin.Context) {
	var list []models.CreditPackage
	if err := s.DB.Where("enabled = ?", true).Order("sort_order asc, id asc").Find(&list).Error; err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "充值套餐加载失败", err)
		return
	}
	OK(c, list)
}

func (s *Server) ModelCatalog(c *gin.Context) {
	u := CurrentUser(c)
	var providers []models.ProviderConfig
	if err := s.DB.Preload("Models").Where("enabled = ?", true).Order("sort_order asc, id asc").Find(&providers).Error; err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "平台模型目录加载失败", err)
		return
	}
	platform := make([]gin.H, 0)
	for _, p := range providers {
		for _, m := range p.Models {
			if !m.Enabled {
				continue
			}
			platform = append(platform, gin.H{
				"id": m.ID, "provider": p.Provider, "providerName": p.DisplayName,
				"modelId": m.ModelID, "displayName": m.DisplayName, "capability": m.Capability,
				"unit": m.Unit, "credits": m.Credits,
				"credits480p": m.Credits480P, "credits720p": m.Credits720P, "credits1080p": m.Credits1080P,
				"supportsVideoRef": m.SupportsVideoRef, "maxRefImages": m.MaxRefImages,
				"value": "platform:" + m.ModelID, "source": "platform",
			})
		}
	}
	var custom []models.UserProviderConfig
	if err := s.DB.Where("owner_user_id = ? AND enabled = ?", u.ID, true).Order("id asc").Find(&custom).Error; err != nil {
		FailWithError(c, 500, "自有模型目录加载失败", err)
		return
	}
	customOut := make([]gin.H, 0)
	for _, p := range custom {
		for _, model := range userProviderModels(p) {
			option := userProviderStudioModel(p, model)
			customOut = append(customOut, gin.H{
				"id": p.ID, "provider": p.Provider, "providerName": p.DisplayName,
				"modelId": option.ModelID, "displayName": option.DisplayName,
				"capability": option.Capability, "unit": option.Unit, "credits": option.Credits,
				"value": "custom:" + itoa(p.ID) + ":" + option.ModelID, "source": "custom",
			})
		}
	}
	OK(c, gin.H{"platform": platform, "custom": customOut})
}

func unitForCapability(capability string) string {
	switch capability {
	case "video":
		return "秒"
	case "understanding":
		return "次"
	default:
		return "张"
	}
}

func itoa(v uint) string {
	if v == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for v > 0 {
		i--
		b[i] = byte('0' + v%10)
		v /= 10
	}
	return string(b[i:])
}
