package httpapi

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"sparkstudio/backend/internal/auth"
	"sparkstudio/backend/internal/models"
)

var phoneRe = regexp.MustCompile(`^1[3-9]\d{9}$`)

type registerReq struct {
	Phone    string `json:"phone"`
	Password string `json:"password"`
	Nickname string `json:"nickname"`
	Code     string `json:"code"`
}

func (s *Server) Register(c *gin.Context) {
	if !s.SettingBool("registration.enabled", true) {
		Fail(c, 403, "当前未开放注册，请联系管理员")
		return
	}
	var req registerReq
	if err := c.ShouldBindJSON(&req); err != nil {
		FailBind(c, err, "注册请求参数格式错误")
		return
	}
	req.Phone = strings.TrimSpace(req.Phone)
	if !phoneRe.MatchString(req.Phone) {
		Fail(c, 400, "请输入正确的 11 位手机号")
		return
	}
	if len(req.Password) < 8 {
		Fail(c, 400, "密码至少 8 位")
		return
	}
	if len(req.Password) > 72 {
		Fail(c, 400, "密码不能超过 72 字节")
		return
	}
	nickname := strings.TrimSpace(req.Nickname)
	if utf8.RuneCountInString(nickname) > 64 {
		Fail(c, 400, "昵称最多 64 个字符")
		return
	}
	var exists int64
	if err := s.DB.Model(&models.User{}).Where("phone = ?", req.Phone).Count(&exists).Error; err != nil {
		FailWithError(c, 503, "注册服务暂不可用", err)
		return
	}
	if exists > 0 {
		Fail(c, 409, "该手机号已注册，请直接登录")
		return
	}
	if s.SettingBool("registration.smsRequired", false) {
		valid, err := s.consumeCode(req.Phone, "register", req.Code)
		if err != nil {
			FailWithError(c, 503, "验证码校验失败", err)
			return
		}
		if !valid {
			Fail(c, 400, "短信验证码错误或已过期")
			return
		}
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		FailWithError(c, 500, "密码加密失败", err)
		return
	}
	if nickname == "" {
		nickname = "创作者" + req.Phone[len(req.Phone)-4:]
	}
	gift := max(0, s.SettingInt("registration.giftCredits", 0))
	u := models.User{Phone: req.Phone, PasswordHash: hash, Nickname: nickname, Role: "user", Status: "active", TokenVersion: 1, Credits: gift, LastLoginAt: ptrTime(time.Now())}
	if err := s.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&u).Error; err != nil {
			return err
		}
		if gift > 0 {
			return tx.Create(&models.CreditTransaction{UserID: u.ID, Kind: "register_bonus", BizType: "register", BizID: fmt.Sprint(u.ID), DeltaAvailable: gift, BalanceAfter: gift, Note: "新用户注册赠送积分"}).Error
		}
		return nil
	}); err != nil {
		FailWithError(c, 500, "注册失败", err)
		return
	}
	token, err := auth.IssueToken(u.ID, u.Role, u.TokenVersion)
	if err != nil {
		FailWithError(c, 500, "登录凭证生成失败", err)
		return
	}
	OK(c, gin.H{"token": token, "user": accountUser(u)})
}

type loginReq struct {
	Phone    string `json:"phone"`
	Password string `json:"password"`
}

type loginFailBucket struct {
	count   int
	resetAt time.Time
}

var (
	loginLimitMu      sync.Mutex
	loginFailBuckets  = map[string]*loginFailBucket{}
	loginFailWindow   = 15 * time.Minute
	loginFailMaxTries = 8
)

func loginLimitKey(phone, ip string) string {
	return phone + "|" + ip
}

func loginRateLimited(phone, ip string) bool {
	key := loginLimitKey(phone, ip)
	now := time.Now()
	loginLimitMu.Lock()
	defer loginLimitMu.Unlock()
	bucket, ok := loginFailBuckets[key]
	if !ok {
		return false
	}
	if !now.Before(bucket.resetAt) {
		delete(loginFailBuckets, key)
		return false
	}
	return bucket.count >= loginFailMaxTries
}

func recordLoginFailure(phone, ip string) {
	key := loginLimitKey(phone, ip)
	now := time.Now()
	loginLimitMu.Lock()
	defer loginLimitMu.Unlock()
	if len(loginFailBuckets) > 4096 {
		for k, b := range loginFailBuckets {
			if !now.Before(b.resetAt) {
				delete(loginFailBuckets, k)
			}
		}
	}
	bucket, ok := loginFailBuckets[key]
	if !ok || !now.Before(bucket.resetAt) {
		loginFailBuckets[key] = &loginFailBucket{count: 1, resetAt: now.Add(loginFailWindow)}
		return
	}
	bucket.count++
}

func clearLoginFailures(phone, ip string) {
	loginLimitMu.Lock()
	delete(loginFailBuckets, loginLimitKey(phone, ip))
	loginLimitMu.Unlock()
}

func (s *Server) Login(c *gin.Context) {
	var req loginReq
	if err := c.ShouldBindJSON(&req); err != nil {
		FailBind(c, err, "登录请求参数格式错误")
		return
	}
	phone := strings.TrimSpace(req.Phone)
	clientIP := c.ClientIP()
	if loginRateLimited(phone, clientIP) {
		Fail(c, http.StatusTooManyRequests, "登录失败次数过多，请 15 分钟后再试")
		return
	}
	var u models.User
	if err := s.DB.Where("phone = ?", phone).First(&u).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		recordLoginFailure(phone, clientIP)
		Fail(c, 401, "手机号或密码错误")
		return
	} else if err != nil {
		FailWithError(c, 503, "登录服务暂不可用", err)
		return
	}
	if !auth.CheckPassword(u.PasswordHash, req.Password) {
		recordLoginFailure(phone, clientIP)
		Fail(c, 401, "手机号或密码错误")
		return
	}
	clearLoginFailures(phone, clientIP)
	if u.Status != "active" {
		Fail(c, 403, "账号已被禁用，请联系管理员")
		return
	}
	now := time.Now()
	u.LastLoginAt = &now
	s.DB.Model(&u).Update("last_login_at", now)
	token, err := auth.IssueToken(u.ID, u.Role, u.TokenVersion)
	if err != nil {
		FailWithError(c, 500, "登录凭证生成失败", err)
		return
	}
	OK(c, gin.H{"token": token, "user": accountUser(u)})
}

type sendCodeReq struct {
	Phone string `json:"phone"`
	Scene string `json:"scene"`
}

func (s *Server) SendCode(c *gin.Context) {
	var req sendCodeReq
	if err := c.ShouldBindJSON(&req); err != nil {
		FailBind(c, err, "验证码请求参数格式错误")
		return
	}
	if !phoneRe.MatchString(strings.TrimSpace(req.Phone)) {
		Fail(c, 400, "请输入正确的手机号")
		return
	}
	req.Phone = strings.TrimSpace(req.Phone)
	if req.Scene == "" {
		req.Scene = "register"
	}
	if req.Scene != "register" {
		Fail(c, 400, "不支持该验证码用途")
		return
	}
	if !s.SettingBool("registration.enabled", true) {
		Fail(c, 403, "当前未开放注册")
		return
	}
	smsRequired := s.SettingBool("registration.smsRequired", false)
	if !smsRequired && !appIsDev() {
		OK(c, gin.H{"sent": false, "note": "短信验证码当前关闭，无需填写"})
		return
	}
	var recent models.SmsCode
	if err := s.DB.Where("phone = ? AND scene = ? AND created_at > ?", req.Phone, req.Scene, time.Now().Add(-60*time.Second)).
		Order("id desc").First(&recent).Error; err == nil {
		Fail(c, 429, "验证码发送过于频繁，请 60 秒后重试")
		return
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		FailWithError(c, 503, "无法发送验证码", err)
		return
	}
	code, err := newSmsCode()
	if err != nil {
		FailWithError(c, 500, "验证码生成失败", err)
		return
	}
	sum := sha256.Sum256([]byte(code))
	rec := models.SmsCode{Phone: req.Phone, Scene: req.Scene, CodeHash: fmt.Sprintf("%x", sum), ExpiresAt: time.Now().Add(5 * time.Minute)}
	if err := s.DB.Create(&rec).Error; err != nil {
		FailWithError(c, 500, "验证码保存失败", err)
		return
	}
	if smsRequired {
		sendCtx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
		defer cancel()
		if err := sendSmsCode(sendCtx, req.Phone, code, s.Setting("sms.signName", ""), s.Setting("sms.templateCode", "")); err != nil {
			s.DB.Delete(&rec)
			Fail(c, 502, err.Error())
			return
		}
	}
	resp := gin.H{"sent": true, "expiresIn": 300}
	if !smsRequired {
		resp["note"] = "短信验证码当前关闭，无需填写"
	}
	if appIsDev() {
		resp["devCode"] = code
	}
	OK(c, resp)
}

func (s *Server) consumeCode(phone, scene, code string) (bool, error) {
	code = strings.TrimSpace(code)
	if len(code) != 6 {
		return false, nil
	}
	sum := sha256.Sum256([]byte(code))
	hash := fmt.Sprintf("%x", sum)
	valid := false
	err := s.DB.Transaction(func(tx *gorm.DB) error {
		var rec models.SmsCode
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("phone = ? AND scene = ?", phone, scene).Order("id desc").First(&rec).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		now := time.Now()
		if rec.UsedAt != nil || !now.Before(rec.ExpiresAt) || rec.FailedAttempts >= 5 {
			return nil
		}
		if subtle.ConstantTimeCompare([]byte(rec.CodeHash), []byte(hash)) != 1 {
			return tx.Model(&rec).Update("failed_attempts", rec.FailedAttempts+1).Error
		}
		valid = true
		return tx.Model(&rec).Update("used_at", now).Error
	})
	if err != nil {
		return false, err
	}
	return valid, nil
}

func (s *Server) Me(c *gin.Context) {
	u := CurrentUser(c)
	OK(c, accountUser(*u))
}

type updateMeReq struct {
	Nickname string `json:"nickname"`
}

func (s *Server) UpdateMe(c *gin.Context) {
	var req updateMeReq
	if err := c.ShouldBindJSON(&req); err != nil {
		FailBind(c, err, "个人资料请求参数格式错误")
		return
	}
	if strings.TrimSpace(req.Nickname) == "" || utf8.RuneCountInString(strings.TrimSpace(req.Nickname)) > 64 {
		Fail(c, 400, "昵称长度应为 1–64 个字符")
		return
	}
	u := CurrentUser(c)
	u.Nickname = strings.TrimSpace(req.Nickname)
	if err := s.DB.Model(u).Update("nickname", u.Nickname).Error; err != nil {
		FailWithError(c, 500, "昵称保存失败", err)
		return
	}
	OK(c, accountUser(*u))
}

type changePwdReq struct {
	OldPassword string `json:"oldPassword"`
	NewPassword string `json:"newPassword"`
}

func (s *Server) ChangePassword(c *gin.Context) {
	var req changePwdReq
	if err := c.ShouldBindJSON(&req); err != nil {
		FailBind(c, err, "密码修改请求参数格式错误")
		return
	}
	u := CurrentUser(c)
	if !auth.CheckPassword(u.PasswordHash, req.OldPassword) {
		Fail(c, 400, "当前密码不正确")
		return
	}
	if len(req.NewPassword) < 8 {
		Fail(c, 400, "新密码至少 8 位")
		return
	}
	hash, err := auth.HashPassword(req.NewPassword)
	if err != nil {
		FailWithError(c, 400, "新密码无法保存，请检查长度", err)
		return
	}
	result := s.DB.Model(u).Where("id = ? AND token_version = ?", u.ID, u.TokenVersion).
		Updates(map[string]interface{}{"password_hash": hash, "token_version": gorm.Expr("token_version + 1")})
	if result.Error != nil {
		FailWithError(c, 500, "密码保存失败", result.Error)
		return
	}
	if result.RowsAffected != 1 {
		Fail(c, 409, "登录状态已变化，请重新登录")
		return
	}
	token, err := auth.IssueToken(u.ID, u.Role, u.TokenVersion+1)
	if err != nil {
		FailWithError(c, 500, "密码已修改，但登录凭证生成失败，请重新登录", err)
		return
	}
	OK(c, gin.H{"token": token})
}

func (s *Server) MeSummary(c *gin.Context) {
	u := CurrentUser(c)
	var assets, products, jobs, unread int64
	if err := s.DB.Model(&models.Asset{}).Where("owner_user_id = ?", u.ID).Count(&assets).Error; err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "资产数量加载失败", err)
		return
	}
	if err := s.DB.Model(&models.Product{}).Where("owner_user_id = ?", u.ID).Count(&products).Error; err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "商品数量加载失败", err)
		return
	}
	if err := s.DB.Model(&models.StudioJob{}).Where("owner_user_id = ?", u.ID).Count(&jobs).Error; err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "任务数量加载失败", err)
		return
	}
	if err := s.DB.Model(&models.StudioJob{}).
		Where("owner_user_id = ? AND status IN ?", u.ID, []string{"queued", "running", "waiting_for_user"}).
		Count(&unread).Error; err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "进行中任务数量加载失败", err)
		return
	}
	OK(c, gin.H{"user": accountUser(*u), "assets": assets, "products": products, "jobs": jobs, "activeTasks": unread})
}

func ptrTime(t time.Time) *time.Time { return &t }
