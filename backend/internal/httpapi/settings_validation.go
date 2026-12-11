package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"gorm.io/gorm"

	"sparkstudio/backend/internal/egress"
	"sparkstudio/backend/internal/models"
)

var editableSettings = map[string]bool{
	"registration.enabled": true, "registration.smsRequired": true,
	"registration.giftCredits": true, "registration.contactAdmin": true,
	"sms.signName": true, "sms.templateCode": true,
	"models.defaultImage": true, "models.defaultUnderstanding": true,
	"inspiration.upload.enabled": true, "inspiration.upload.title": true, "inspiration.upload.content": true,
	"inspiration.categories": true,
	"payment.mockMode":       true,
	"payment.alipay.enabled": true, "payment.alipay.appId": true,
	"payment.alipay.privateKey": true, "payment.alipay.publicKey": true,
	"payment.alipay.gateway": true, "payment.alipay.notifyUrl": true, "payment.alipay.sellerId": true,
	"payment.wechat.enabled": true, "payment.wechat.appId": true, "payment.wechat.mchId": true,
	"payment.wechat.serialNo": true, "payment.wechat.privateKey": true,
	"payment.wechat.platformPublicKey": true, "payment.wechat.apiV3Key": true,
	"payment.wechat.apiBase": true, "payment.wechat.notifyUrl": true,
	"payment.fyepay.enabled": true, "payment.fyepay.mchId": true, "payment.fyepay.key": true,
	"payment.fyepay.gateway": true, "payment.fyepay.notifyUrl": true, "payment.fyepay.tradeIp": true,
}

func normalizeEditableSetting(db *gorm.DB, key string, value interface{}) (string, bool, error) {
	if !editableSettings[key] {
		return "", false, fmt.Errorf("配置项不允许通过此接口修改：%s", key)
	}
	text, ok := value.(string)
	if !ok {
		return "", false, fmt.Errorf("配置项 %s 必须为字符串", key)
	}
	text = strings.TrimSpace(text)
	secret := isSecretSetting(key)
	if secret && (text == "" || strings.HasPrefix(text, "****")) {
		return "", true, nil
	}
	switch {
	case key == "registration.enabled" || key == "registration.smsRequired" ||
		key == "payment.mockMode" || strings.HasSuffix(key, ".enabled"):
		if text != "true" && text != "false" {
			return "", false, fmt.Errorf("配置项 %s 仅支持 true 或 false", key)
		}
	case key == "registration.giftCredits":
		amount, err := strconv.ParseInt(text, 10, 64)
		if err != nil || amount < 0 || amount > 1_000_000 {
			return "", false, errors.New("注册赠送积分应为 0–1000000 的整数")
		}
	case key == "registration.contactAdmin":
		if utf8.RuneCountInString(text) > 500 {
			return "", false, errors.New("联系管理员提示最多 500 个字符")
		}
	case key == "sms.signName" || key == "sms.templateCode":
		if utf8.RuneCountInString(text) > 64 {
			return "", false, fmt.Errorf("配置项 %s 最多 64 个字符", key)
		}
	case key == "inspiration.upload.title":
		if text == "" {
			text = inspirationUploadTitleDefault
		}
		if utf8.RuneCountInString(text) > 120 {
			return "", false, errors.New("上传协议标题最多 120 个字符")
		}
	case key == "inspiration.upload.content":
		if text == "" {
			return "", false, errors.New("上传协议正文不能为空")
		}
		if utf8.RuneCountInString(text) > inspirationUploadContentMax {
			return "", false, fmt.Errorf("上传协议正文最多 %d 个字符", inspirationUploadContentMax)
		}
	case key == "inspiration.categories":
		if text == "" {
			text = "[]"
		}
		var list []string
		if err := json.Unmarshal([]byte(text), &list); err != nil {
			return "", false, errors.New("灵感分类配置格式错误")
		}
		if len(list) > 60 {
			return "", false, errors.New("灵感分类最多 60 个")
		}
		seen := make(map[string]bool, len(list))
		out := make([]string, 0, len(list))
		for _, item := range list {
			item = strings.TrimSpace(item)
			if item == "" || seen[item] {
				continue
			}
			if utf8.RuneCountInString(item) > 48 {
				return "", false, fmt.Errorf("分类「%s」超过 48 个字符", item)
			}
			seen[item] = true
			out = append(out, item)
		}
		encoded, err := json.Marshal(out)
		if err != nil {
			return "", false, errors.New("灵感分类配置保存失败")
		}
		text = string(encoded)
	case key == "models.defaultImage" || key == "models.defaultUnderstanding":
		if text != "" {
			capability := "image"
			if key == "models.defaultUnderstanding" {
				capability = "understanding"
			}
			var count int64
			if err := db.Model(&models.ProviderModel{}).
				Joins("JOIN provider_configs ON provider_configs.id = provider_models.provider_id").
				Where("provider_models.model_id = ? AND provider_models.capability = ? AND provider_models.enabled = ? AND provider_configs.enabled = ?",
					text, capability, true, true).Count(&count).Error; err != nil {
				return "", false, errors.New("无法校验默认模型")
			}
			if count == 0 {
				return "", false, fmt.Errorf("默认模型 %s 不存在、能力不匹配或未启用", text)
			}
		}
	case strings.HasSuffix(key, ".gateway") || strings.HasSuffix(key, ".apiBase"):
		if text == "" {
			switch key {
			case "payment.alipay.gateway":
				text = alipayDefaultGateway
			case "payment.wechat.apiBase":
				text = wechatDefaultAPIBase
			case "payment.fyepay.gateway":
				text = fyepayDefaultGateway
			}
		}
		if err := egress.ValidateBaseURL(text); err != nil {
			return "", false, fmt.Errorf("配置项 %s 地址无效：%w", key, err)
		}
		text = strings.TrimRight(text, "/")
	case strings.HasSuffix(key, ".notifyUrl"):
		if text != "" {
			if err := egress.ValidateBaseURL(text); err != nil {
				return "", false, fmt.Errorf("配置项 %s 地址无效：%w", key, err)
			}
			parsed, _ := url.Parse(text)
			if !appIsDev() && (parsed.Scheme != "https" || egress.BlockedIP(net.ParseIP(parsed.Hostname()))) {
				return "", false, errors.New("生产支付回调地址必须使用公网 HTTPS 域名")
			}
		}
	case key == "payment.fyepay.tradeIp":
		if text != "" {
			ip := net.ParseIP(text)
			if ip == nil || ip.To4() == nil || ip.IsUnspecified() || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() {
				return "", false, errors.New("合众纵横交易 IP 应为有效的公网 IPv4")
			}
			text = ip.To4().String()
		}
	case key == "payment.alipay.privateKey" || key == "payment.wechat.privateKey":
		if _, err := parseRSAPrivateKey(text); err != nil {
			return "", false, fmt.Errorf("配置项 %s 格式无效：%w", key, err)
		}
	case key == "payment.alipay.publicKey" || key == "payment.wechat.platformPublicKey":
		if _, err := parseRSAPublicKey(text); err != nil {
			return "", false, fmt.Errorf("配置项 %s 格式无效：%w", key, err)
		}
	case key == "payment.wechat.apiV3Key":
		if len(text) != 32 {
			return "", false, errors.New("微信 APIv3 密钥必须为 32 字节")
		}
	default:
		if utf8.RuneCountInString(text) > 255 {
			return "", false, fmt.Errorf("配置项 %s 最多 255 个字符", key)
		}
	}
	if secret {
		encrypted, err := encryptSecret(text)
		if err != nil {
			return "", false, errors.New("敏感配置加密失败")
		}
		return encrypted, false, nil
	}
	return text, false, nil
}

func validateTikhubPricing(values map[string]int64, fallback int64) error {
	if fallback < 1 || fallback > 100_000 {
		return errors.New("默认单页积分应为 1–100000 的整数")
	}
	for platform, amount := range values {
		if _, supported := collectionPlatformNames[platform]; !supported {
			return fmt.Errorf("不支持的采集计价平台：%s", platform)
		}
		if amount < 1 || amount > 100_000 {
			return fmt.Errorf("%s 单页积分应为 1–100000 的整数", platform)
		}
	}
	return nil
}

func validateHeatWeights(values map[string]float64) error {
	var sum float64
	for _, key := range []string{"likes", "comments", "saves", "shares"} {
		weight, exists := values[key]
		if !exists || math.IsNaN(weight) || math.IsInf(weight, 0) || weight < 0 || weight > 100 {
			return errors.New("热度权重必须包含点赞、评论、收藏、分享，且每项为 0–100")
		}
		sum += weight
	}
	if len(values) != 4 || sum <= 0 {
		return errors.New("热度权重至少有一项大于 0")
	}
	return nil
}

func settingPaymentReadyFrom(values map[string]string, channel string) bool {
	get := func(key string) string { return values[key] }
	switch channel {
	case "alipay":
		return get("payment.alipay.appId") != "" && decryptSecret(get("payment.alipay.privateKey")) != ""
	case "wechat":
		return get("payment.wechat.appId") != "" && get("payment.wechat.mchId") != "" &&
			get("payment.wechat.serialNo") != "" && decryptSecret(get("payment.wechat.privateKey")) != ""
	case "fyepay":
		return get("payment.fyepay.mchId") != "" && decryptSecret(get("payment.fyepay.key")) != ""
	}
	return false
}

func settingValue(values map[string]string, key, fallback string) string {
	if value, exists := values[key]; exists {
		return value
	}
	return fallback
}

func validateEnabledSettings(tx *gorm.DB, server *Server) error {
	var rows []models.SystemSetting
	keys := []string{
		"payment.alipay.enabled", "payment.wechat.enabled", "payment.fyepay.enabled",
		"payment.alipay.appId", "payment.alipay.privateKey",
		"payment.wechat.appId", "payment.wechat.mchId", "payment.wechat.serialNo", "payment.wechat.privateKey",
		"payment.fyepay.mchId", "payment.fyepay.key",
	}
	if err := tx.Where("`key` IN ?", keys).Find(&rows).Error; err != nil {
		return err
	}
	values := make(map[string]string, len(rows))
	for _, row := range rows {
		values[row.Key] = row.Value
	}
	for _, channel := range []string{"alipay", "wechat", "fyepay"} {
		if settingValue(values, "payment."+channel+".enabled", "false") == "true" && !settingPaymentReadyFrom(values, channel) {
			return fmt.Errorf("%s 通道缺少必要商户配置，暂不能启用", paymentChannelLabel(channel))
		}
	}
	return nil
}

func validateStorageEndpoint(provider, raw string) (string, error) {
	endpoint := strings.TrimSpace(raw)
	if endpoint == "" {
		return "", errors.New("Endpoint 不能为空")
	}
	if !strings.HasPrefix(endpoint, "http://") && !strings.HasPrefix(endpoint, "https://") {
		endpoint = "https://" + endpoint
	}
	if err := egress.ValidateBaseURL(endpoint); err != nil {
		return "", err
	}
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Port() != "" {
		return "", errors.New("对象存储 Endpoint 应为不含端口的官方服务域名")
	}
	host := strings.ToLower(parsed.Hostname())
	suffixes := map[string][]string{
		"oss": {".aliyuncs.com"},
		"tos": {".volces.com"},
		"cos": {".myqcloud.com"},
	}
	allowed := false
	for _, suffix := range suffixes[provider] {
		if strings.HasSuffix(host, suffix) && len(host) > len(suffix) {
			allowed = true
			break
		}
	}
	if !allowed {
		return "", errors.New("对象存储 Endpoint 与所选服务商不匹配")
	}
	return strings.TrimRight(endpoint, "/"), nil
}

func storageSecretChanged(value, stored string) bool {
	value = strings.TrimSpace(value)
	return value != "" && !strings.HasPrefix(value, "****") && value != stored
}
