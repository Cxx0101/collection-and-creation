package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"sparkstudio/backend/internal/auth"
	"sparkstudio/backend/internal/egress"
	"sparkstudio/backend/internal/models"
	"sparkstudio/backend/internal/storage"
	"sparkstudio/backend/internal/tikhub"
)

func (s *Server) AdminStats(c *gin.Context) {
	ctx := c.Request.Context()
	beijing := time.FixedZone("UTC+8", 8*60*60)
	local := time.Now().In(beijing)
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, beijing)
	db, err := s.DB.DB()
	if err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "数据库状态不可用", err)
		return
	}
	pingCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := db.PingContext(pingCtx); err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "数据库连接不可用", err)
		return
	}
	queryDB := s.DB.WithContext(ctx)
	var userStats struct {
		Total  int64
		Active int64
		Today  int64
	}
	if err := queryDB.Model(&models.User{}).Where("role = ?", "user").Select(
		"COUNT(*) AS total, COALESCE(SUM(CASE WHEN status = 'active' THEN 1 ELSE 0 END), 0) AS active, COALESCE(SUM(CASE WHEN created_at >= ? THEN 1 ELSE 0 END), 0) AS today",
		today,
	).Scan(&userStats).Error; err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "运营统计加载失败", err)
		return
	}
	var studioStats struct {
		Queued  int64
		Running int64
		Waiting int64
	}
	if err := queryDB.Model(&models.StudioJob{}).Where("status IN ?", []string{"queued", "running", "waiting_for_user"}).Select(
		"COALESCE(SUM(CASE WHEN status = 'queued' THEN 1 ELSE 0 END), 0) AS queued, COALESCE(SUM(CASE WHEN status = 'running' THEN 1 ELSE 0 END), 0) AS running, COALESCE(SUM(CASE WHEN status = 'waiting_for_user' THEN 1 ELSE 0 END), 0) AS waiting",
	).Scan(&studioStats).Error; err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "运营统计加载失败", err)
		return
	}
	var collectionStats struct {
		Queued  int64
		Running int64
	}
	if err := queryDB.Model(&models.CollectionBatch{}).Where("status IN ?", []string{"queued", "running"}).Select(
		"COALESCE(SUM(CASE WHEN status = 'queued' THEN 1 ELSE 0 END), 0) AS queued, COALESCE(SUM(CASE WHEN status = 'running' THEN 1 ELSE 0 END), 0) AS running",
	).Scan(&collectionStats).Error; err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "运营统计加载失败", err)
		return
	}
	var activeWorkflows, workflowJobs, collectionPages, todayConsumed int64
	if err := queryDB.Model(&models.Workflow{}).Where("enabled = ? AND schedule <> ?", true, "manual").Count(&activeWorkflows).Error; err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "运营统计加载失败", err)
		return
	}
	if err := queryDB.Model(&models.WorkflowRun{}).Where("status IN ?", []string{"queued", "running"}).Count(&workflowJobs).Error; err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "运营统计加载失败", err)
		return
	}
	if err := queryDB.Model(&models.CollectionBatch{}).Where("status = ? AND created_at >= ?", "succeeded", today).Select("COALESCE(SUM(pages_fetched),0)").Scan(&collectionPages).Error; err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "运营统计加载失败", err)
		return
	}
	var orderStats struct {
		Pending          int64
		Revenue          int64
		TodayRevenue     int64
		YesterdayRevenue int64
	}
	if err := queryDB.Model(&models.PaymentOrder{}).Select(
		"COALESCE(SUM(CASE WHEN status = 'pending' AND expires_at > ? THEN 1 ELSE 0 END), 0) AS pending, "+
			"COALESCE(SUM(CASE WHEN status = 'paid' THEN amount_cents ELSE 0 END), 0) AS revenue, "+
			"COALESCE(SUM(CASE WHEN status = 'paid' AND paid_at >= ? THEN amount_cents ELSE 0 END), 0) AS today_revenue, "+
			"COALESCE(SUM(CASE WHEN status = 'paid' AND paid_at >= ? AND paid_at < ? THEN amount_cents ELSE 0 END), 0) AS yesterday_revenue",
		time.Now(), today, today.AddDate(0, 0, -1), today,
	).Scan(&orderStats).Error; err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "运营统计加载失败", err)
		return
	}
	if err := queryDB.Model(&models.CreditTransaction{}).Where("created_at >= ? AND delta_consumed > 0", today).Select("COALESCE(SUM(delta_consumed),0)").Scan(&todayConsumed).Error; err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "运营统计加载失败", err)
		return
	}
	totalUsers, activeUsers, todayUsers := userStats.Total, userStats.Active, userStats.Today
	studioQueued, studioRunning, waitingJobs := studioStats.Queued, studioStats.Running, studioStats.Waiting
	studioJobs := studioQueued + studioRunning + waitingJobs
	collectionQueued, collectionRunning := collectionStats.Queued, collectionStats.Running
	collectionJobs := collectionQueued + collectionRunning
	pendingOrders := orderStats.Pending
	revenue, todayRevenue, yesterdayRevenue := orderStats.Revenue, orderStats.TodayRevenue, orderStats.YesterdayRevenue
	registrationEnabled := s.SettingBool("registration.enabled", false)
	activeJobs := studioJobs + collectionJobs + workflowJobs
	var growth *float64
	if yesterdayRevenue > 0 {
		change := float64(todayRevenue-yesterdayRevenue) / float64(yesterdayRevenue) * 100
		growth = &change
	}
	pool := db.Stats()
	var version string
	if err := s.DB.WithContext(ctx).Raw("SELECT VERSION()").Scan(&version).Error; err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "数据库版本读取失败", err)
		return
	}
	if !strings.HasPrefix(version, "5.7.") && !strings.HasPrefix(version, "8.") {
		Fail(c, http.StatusServiceUnavailable, "生产数据库需要 MySQL 5.7 或 8")
		return
	}
	storageCfg, err := s.activeStorageConfig()
	if err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "读取存储状态失败", err)
		return
	}
	var storage models.StorageConfig
	if storageCfg != nil {
		storage = *storageCfg
	}
	var tk models.TikhubConfig
	if err := s.DB.WithContext(ctx).First(&tk).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		FailWithError(c, http.StatusServiceUnavailable, "读取采集配置状态失败", err)
		return
	}
	fyepayReady := s.fyepayEnabled() && s.fyepayReady()
	alipayDirectEnabled := s.SettingBool("payment.alipay.enabled", false)
	wechatDirectEnabled := s.SettingBool("payment.wechat.enabled", false)
	provider := "direct"
	if fyepayReady {
		provider = "fyepay"
	}
	OK(c, gin.H{
		"totalUsers": totalUsers, "activeUsers": activeUsers, "todayNewUsers": todayUsers,
		"revenueCents": revenue, "todayConsumed": todayConsumed, "activeJobs": activeJobs,
		"pendingOrders": pendingOrders, "collectionPagesToday": collectionPages,
		"storage":              gin.H{"provider": storage.Provider, "bucket": storage.Bucket, "enabled": storage.Enabled},
		"tikhub":               gin.H{"enabled": tk.Enabled, "baseUrl": tk.BaseURL},
		"revenueChangePercent": growth,
		"registrationEnabled":  registrationEnabled,
		"database":             gin.H{"version": version, "inUse": pool.InUse, "maxOpen": pool.MaxOpenConnections, "healthy": true},
		"workers": gin.H{
			"running": studioRunning + collectionRunning, "queued": studioQueued + collectionQueued,
			"waiting": waitingJobs, "active": activeJobs, "activeSchedules": activeWorkflows,
		},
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

func (s *Server) AdminTrend(c *gin.Context) {
	now := time.Now().In(time.FixedZone("UTC+8", 8*60*60))
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	weekStart := today.AddDate(0, 0, -6)
	weekEnd := today.AddDate(0, 0, 1)

	days := make([]time.Time, 7)
	rechargeExprs := make([]string, 7)
	consumedExprs := make([]string, 7)
	rechargeArgs := make([]interface{}, 0, 14)
	consumedArgs := make([]interface{}, 0, 14)
	for idx := 0; idx < 7; idx++ {
		start := today.AddDate(0, 0, idx-6)
		end := start.AddDate(0, 0, 1)
		days[idx] = start
		rechargeExprs[idx] = fmt.Sprintf("COALESCE(SUM(CASE WHEN paid_at >= ? AND paid_at < ? THEN amount_cents ELSE 0 END), 0) AS d%d", idx)
		rechargeArgs = append(rechargeArgs, start, end)
		consumedExprs[idx] = fmt.Sprintf("COALESCE(SUM(CASE WHEN created_at >= ? AND created_at < ? THEN delta_consumed ELSE 0 END), 0) AS d%d", idx)
		consumedArgs = append(consumedArgs, start, end)
	}
	type weekRow struct {
		D0 int64 `gorm:"column:d0"`
		D1 int64 `gorm:"column:d1"`
		D2 int64 `gorm:"column:d2"`
		D3 int64 `gorm:"column:d3"`
		D4 int64 `gorm:"column:d4"`
		D5 int64 `gorm:"column:d5"`
		D6 int64 `gorm:"column:d6"`
	}
	var rechargeRow, consumedRow weekRow
	if err := s.DB.WithContext(c.Request.Context()).Model(&models.PaymentOrder{}).
		Where("status = ? AND paid_at >= ? AND paid_at < ?", "paid", weekStart, weekEnd).
		Select(strings.Join(rechargeExprs, ", "), rechargeArgs...).
		Scan(&rechargeRow).Error; err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "充值趋势加载失败", err)
		return
	}
	if err := s.DB.WithContext(c.Request.Context()).Model(&models.CreditTransaction{}).
		Where("created_at >= ? AND created_at < ? AND delta_consumed > 0", weekStart, weekEnd).
		Select(strings.Join(consumedExprs, ", "), consumedArgs...).
		Scan(&consumedRow).Error; err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "积分消耗趋势加载失败", err)
		return
	}
	recharges := [7]int64{rechargeRow.D0, rechargeRow.D1, rechargeRow.D2, rechargeRow.D3, rechargeRow.D4, rechargeRow.D5, rechargeRow.D6}
	consumeds := [7]int64{consumedRow.D0, consumedRow.D1, consumedRow.D2, consumedRow.D3, consumedRow.D4, consumedRow.D5, consumedRow.D6}
	out := make([]gin.H, 0, 7)
	for idx, start := range days {
		out = append(out, gin.H{
			"date": start.Format("2006-01-02"), "label": start.Format("01-02"),
			"rechargeCents": recharges[idx], "consumedCredits": consumeds[idx],
		})
	}
	OK(c, out)
}

func (s *Server) AdminListUsers(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("pageSize", "20"))
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}
	q := s.DB.Model(&models.User{})
	if kw := strings.TrimSpace(c.Query("q")); kw != "" {
		q = q.Where("phone LIKE ? OR nickname LIKE ?", "%"+kw+"%", "%"+kw+"%")
	}
	if role := strings.TrimSpace(c.Query("role")); role != "" && role != "all" {
		q = q.Where("role = ?", role)
	}
	if status := strings.TrimSpace(c.Query("status")); status != "" && status != "all" {
		q = q.Where("status = ?", status)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "用户总数加载失败", err)
		return
	}
	var list []models.User
	if err := q.Order("id desc").Offset((page - 1) * pageSize).Limit(pageSize).Find(&list).Error; err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "用户列表加载失败", err)
		return
	}
	out := make([]gin.H, 0, len(list))
	for _, item := range list {
		out = append(out, adminUserResponse(item))
	}
	OK(c, gin.H{"list": out, "total": total, "page": page, "pageSize": pageSize})
}

func adminUserResponse(u models.User) gin.H {
	return gin.H{
		"id": u.ID, "phone": u.Phone, "nickname": u.Nickname, "role": u.Role,
		"status": u.Status, "credits": u.Credits, "frozenCredits": u.FrozenCredits,
		"totalRecharged": u.TotalRecharged, "totalConsumed": u.TotalConsumed,
		"tokenVersion": u.TokenVersion, "createdAt": u.CreatedAt, "lastLoginAt": u.LastLoginAt,
	}
}

type adminUserReq struct {
	Phone    string `json:"phone"`
	Password string `json:"password"`
	Nickname string `json:"nickname"`
	Role     string `json:"role"`
	Status   string `json:"status"`
	Credits  int64  `json:"credits"`
}

func (s *Server) AdminCreateUser(c *gin.Context) {
	var req adminUserReq
	if err := c.ShouldBindJSON(&req); err != nil {
		FailBind(c, err, "用户创建请求参数格式错误")
		return
	}
	req.Phone = strings.TrimSpace(req.Phone)
	if !phoneRe.MatchString(req.Phone) {
		Fail(c, 400, "请输入正确的手机号")
		return
	}
	if len(req.Password) < 8 || len(req.Password) > 72 {
		Fail(c, 400, "密码长度应为 8–72 字节")
		return
	}
	if req.Role != "admin" && req.Role != "user" {
		req.Role = "user"
	}
	if req.Status != "active" && req.Status != "disabled" {
		req.Status = "active"
	}
	var exists int64
	if err := s.DB.Model(&models.User{}).Where("phone = ?", req.Phone).Count(&exists).Error; err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "手机号重复检查失败", err)
		return
	}
	if exists > 0 {
		Fail(c, 409, "手机号已存在")
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		FailWithError(c, 400, "密码无法保存，请检查长度", err)
		return
	}
	req.Nickname = strings.TrimSpace(req.Nickname)
	if utf8.RuneCountInString(req.Nickname) > 64 {
		Fail(c, 400, "昵称最多 64 个字符")
		return
	}
	if req.Nickname == "" {
		req.Nickname = "用户" + req.Phone[len(req.Phone)-4:]
	}
	if req.Credits < 0 {
		req.Credits = 0
	}
	u := models.User{Phone: req.Phone, PasswordHash: hash, Nickname: req.Nickname, Role: req.Role, Status: req.Status, Credits: req.Credits, TokenVersion: 1}
	err = s.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&u).Error; err != nil {
			return err
		}
		if req.Credits > 0 {
			return tx.Create(&models.CreditTransaction{
				UserID: u.ID, Kind: "admin_adjust", BizType: "admin_user_create", BizID: fmt.Sprint(u.ID),
				DeltaAvailable: req.Credits, BalanceAfter: req.Credits, Note: "管理员创建用户并设置初始积分",
			}).Error
		}
		return nil
	})
	if err != nil {
		FailWithError(c, 500, "用户创建失败", err)
		return
	}
	OK(c, adminUserResponse(u))
}

type adminUpdateUserReq struct {
	Nickname string `json:"nickname"`
	Role     string `json:"role"`
	Status   string `json:"status"`
}

func (s *Server) AdminUpdateUser(c *gin.Context) {
	var req adminUpdateUserReq
	if err := c.ShouldBindJSON(&req); err != nil {
		FailBind(c, err, "用户保存请求参数格式错误")
		return
	}
	var u models.User
	if err := s.DB.First(&u, IDParam(c, "id")).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		Fail(c, 404, "用户不存在")
		return
	} else if err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "读取用户失败", err)
		return
	}
	me := CurrentUser(c)
	if u.ID == me.ID && req.Status != "" && req.Status != "active" {
		Fail(c, 400, "不能禁用当前登录的管理员账号")
		return
	}
	updates := map[string]interface{}{}
	if strings.TrimSpace(req.Nickname) != "" {
		if utf8.RuneCountInString(strings.TrimSpace(req.Nickname)) > 64 {
			Fail(c, 400, "昵称最多 64 个字符")
			return
		}
		updates["nickname"] = strings.TrimSpace(req.Nickname)
	}
	if req.Role == "admin" || req.Role == "user" {
		if u.ID == me.ID && req.Role != "admin" {
			Fail(c, 400, "不能取消当前管理员权限")
			return
		}
		updates["role"] = req.Role
	}
	if req.Status == "active" || req.Status == "disabled" {
		updates["status"] = req.Status
	}
	statusChanged := (req.Status == "active" || req.Status == "disabled") && req.Status != u.Status
	roleChanged := (req.Role == "admin" || req.Role == "user") && req.Role != u.Role
	if statusChanged || roleChanged {
		updates["token_version"] = gorm.Expr("token_version + 1")
	}
	if len(updates) > 0 {
		if err := s.DB.Model(&u).Updates(updates).Error; err != nil {
			FailWithError(c, 500, "用户更新失败", err)
			return
		}
	}
	if err := s.DB.First(&u, u.ID).Error; err != nil {
		FailWithError(c, 500, "用户已保存，但读取最新资料失败", err)
		return
	}
	OK(c, adminUserResponse(u))
}

func (s *Server) AdminDeleteUser(c *gin.Context) {
	id := IDParam(c, "id")
	if id == CurrentUser(c).ID {
		Fail(c, 400, "不能删除当前登录的管理员账号")
		return
	}
	var objectKeys []string
	retained := errors.New("账号有积分、支付记录或正在处理的任务，无法删除，可先禁用账号")
	err := s.DB.Transaction(func(tx *gorm.DB) error {
		var u models.User
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&u, id).Error; err != nil {
			return err
		}
		if u.Credits != 0 || u.FrozenCredits != 0 || u.TotalRecharged != 0 || u.TotalConsumed != 0 {
			return retained
		}
		for _, query := range []*gorm.DB{
			tx.Model(&models.PaymentOrder{}).Where("user_id = ?", id),
			tx.Model(&models.CreditTransaction{}).Where("user_id = ?", id),
			tx.Model(&models.StudioJob{}).Where("owner_user_id = ? AND status IN ?", id, []string{"queued", "running", "waiting_for_user"}),
			tx.Model(&models.CollectionBatch{}).Where("owner_user_id = ? AND status IN ?", id, []string{"queued", "running"}),
			tx.Model(&models.WorkflowRun{}).Where("owner_user_id = ? AND status IN ?", id, []string{"queued", "running"}),
		} {
			var count int64
			if err := query.Limit(1).Count(&count).Error; err != nil {
				return err
			}
			if count > 0 {
				return retained
			}
		}
		if err := tx.Unscoped().Model(&models.Asset{}).
			Where("owner_user_id = ? AND object_key <> ''", id).Pluck("object_key", &objectKeys).Error; err != nil {
			return err
		}
		var productIDs []uint
		if err := tx.Model(&models.Product{}).Where("owner_user_id = ?", id).Pluck("id", &productIDs).Error; err != nil {
			return err
		}
		if len(productIDs) > 0 {
			if err := tx.Where("product_id IN ?", productIDs).Delete(&models.ProductImage{}).Error; err != nil {
				return err
			}
		}
		if err := tx.Unscoped().Where("owner_user_id = ?", id).Delete(&models.Asset{}).Error; err != nil {
			return err
		}
		tables := []interface{}{
			&models.Product{}, &models.CollectionItem{}, &models.CollectionBatch{},
			&models.CollectionKeyword{}, &models.StudioJob{}, &models.Skill{}, &models.WorkflowRun{}, &models.Workflow{},
			&models.CloneDraft{}, &models.UserProviderConfig{}, &models.WechatAccount{},
		}
		for _, table := range tables {
			if err := tx.Where("owner_user_id = ?", id).Delete(table).Error; err != nil {
				return err
			}
		}
		return tx.Delete(&u).Error
	})
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		Fail(c, 404, "用户不存在")
		return
	case errors.Is(err, retained):
		Fail(c, 409, retained.Error())
		return
	case err != nil:
		FailWithError(c, 500, "用户删除失败", err)
		return
	}
	var cleanupErr error
	for _, key := range objectKeys {
		if err := s.deleteObject(context.Background(), key); err != nil && cleanupErr == nil {
			cleanupErr = fmt.Errorf("对象 %s 清理失败：%w", key, err)
		}
	}
	if cleanupErr != nil {
		FailWithError(c, http.StatusBadGateway, "用户记录已删除，但部分存储文件清理失败", cleanupErr)
		return
	}
	OK(c, gin.H{"deleted": true})
}

func (s *Server) AdminAdjustCredits(c *gin.Context) {
	var req struct {
		Delta int64  `json:"delta"`
		Note  string `json:"note"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		FailBind(c, err, "积分调整请求参数格式错误")
		return
	}
	if req.Delta == 0 {
		Fail(c, 400, "请输入非零的积分调整值")
		return
	}
	var u models.User
	if err := s.DB.First(&u, IDParam(c, "id")).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		Fail(c, 404, "用户不存在")
		return
	} else if err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "读取用户失败", err)
		return
	}
	if req.Note == "" {
		req.Note = "管理员调整积分"
	}
	err := s.DB.Transaction(func(tx *gorm.DB) error {
		var fresh models.User
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&fresh, u.ID).Error; err != nil {
			return err
		}
		if fresh.Credits+req.Delta < 0 {
			return fmt.Errorf("调减后积分不能小于 0")
		}
		fresh.Credits += req.Delta
		if err := tx.Model(&fresh).Update("credits", fresh.Credits).Error; err != nil {
			return err
		}
		return tx.Create(&models.CreditTransaction{
			UserID: fresh.ID, Kind: "admin_adjust", BizType: "admin_adjust", BizID: fmt.Sprint(time.Now().UnixNano()),
			DeltaAvailable: req.Delta, BalanceAfter: fresh.Credits, Note: req.Note,
		}).Error
	})
	if err != nil {
		Fail(c, 400, err.Error())
		return
	}
	if err := s.DB.First(&u, u.ID).Error; err != nil {
		FailWithError(c, 500, "积分已调整，但读取最新用户资料失败", err)
		return
	}
	OK(c, adminUserResponse(u))
}

func (s *Server) AdminResetPassword(c *gin.Context) {
	var req struct {
		NewPassword string `json:"newPassword"`
	}
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		FailBind(c, err, "密码重置请求参数格式错误")
		return
	}
	tempPassword := strings.TrimSpace(req.NewPassword)
	if tempPassword == "" {
		tempPassword = randomPassword(10)
	}
	if len(tempPassword) < 8 {
		Fail(c, 400, "新密码至少 8 位")
		return
	}
	if len(tempPassword) > 72 {
		Fail(c, 400, "新密码不能超过 72 字节")
		return
	}
	var u models.User
	if err := s.DB.First(&u, IDParam(c, "id")).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		Fail(c, 404, "用户不存在")
		return
	} else if err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "读取用户失败", err)
		return
	}
	hash, err := auth.HashPassword(tempPassword)
	if err != nil {
		FailWithError(c, 400, "密码无法保存，请检查长度", err)
		return
	}
	if err := s.DB.Model(&u).Updates(map[string]interface{}{"password_hash": hash, "token_version": u.TokenVersion + 1}).Error; err != nil {
		FailWithError(c, 500, "密码重置失败", err)
		return
	}
	OK(c, gin.H{"reset": true, "temporaryPassword": tempPassword})
}

type adminPackageReq struct {
	Name         string `json:"name"`
	BadgeText    string `json:"badgeText"`
	Description  string `json:"description"`
	PriceCents   int64  `json:"priceCents"`
	Credits      int64  `json:"credits"`
	BonusCredits int64  `json:"bonusCredits"`
	SortOrder    int    `json:"sortOrder"`
	Enabled      bool   `json:"enabled"`
}

func (s *Server) AdminListPackages(c *gin.Context) {
	var list []models.CreditPackage
	if err := s.DB.Order("sort_order asc, id asc").Find(&list).Error; err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "套餐列表加载失败", err)
		return
	}
	OK(c, list)
}

func (s *Server) AdminCreatePackage(c *gin.Context) {
	var req adminPackageReq
	if err := c.ShouldBindJSON(&req); err != nil {
		FailBind(c, err, "套餐创建请求参数格式错误")
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		Fail(c, 400, "套餐名称不能为空")
		return
	}
	if req.PriceCents < 0 || req.Credits <= 0 || req.BonusCredits < 0 {
		Fail(c, 400, "套餐价格或积分设置无效")
		return
	}
	row := models.CreditPackage{
		Name: req.Name, BadgeText: req.BadgeText, Description: req.Description,
		PriceCents: req.PriceCents, Credits: req.Credits, BonusCredits: req.BonusCredits,
		SortOrder: req.SortOrder, Enabled: req.Enabled,
	}
	if err := s.DB.Create(&row).Error; err != nil {
		FailWithError(c, 500, "套餐创建失败", err)
		return
	}
	OK(c, row)
}

func (s *Server) AdminUpdatePackage(c *gin.Context) {
	var req adminPackageReq
	if err := c.ShouldBindJSON(&req); err != nil {
		FailBind(c, err, "套餐保存请求参数格式错误")
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		Fail(c, 400, "套餐名称不能为空")
		return
	}
	if req.PriceCents < 0 || req.Credits <= 0 || req.BonusCredits < 0 {
		Fail(c, 400, "套餐价格或积分设置无效")
		return
	}
	var row models.CreditPackage
	if err := s.DB.First(&row, IDParam(c, "id")).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		Fail(c, 404, "套餐不存在")
		return
	} else if err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "读取套餐失败", err)
		return
	}
	row.Name, row.BadgeText, row.Description = req.Name, req.BadgeText, req.Description
	row.PriceCents, row.Credits, row.BonusCredits = req.PriceCents, req.Credits, req.BonusCredits
	row.SortOrder, row.Enabled = req.SortOrder, req.Enabled
	if err := s.DB.Save(&row).Error; err != nil {
		FailWithError(c, 500, "套餐保存失败", err)
		return
	}
	OK(c, row)
}

func (s *Server) AdminDeletePackage(c *gin.Context) {
	var count int64
	if err := s.DB.Model(&models.PaymentOrder{}).Where("package_id = ? AND status = ?", IDParam(c, "id"), "pending").Count(&count).Error; err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "检查套餐关联订单失败", err)
		return
	}
	if count > 0 {
		Fail(c, 409, "该套餐存在待支付订单，暂时无法删除，可先下架")
		return
	}
	res := s.DB.Delete(&models.CreditPackage{}, IDParam(c, "id"))
	if res.Error != nil {
		FailWithError(c, 500, "套餐删除失败", res.Error)
		return
	}
	if res.RowsAffected == 0 {
		Fail(c, 404, "套餐不存在")
		return
	}
	OK(c, gin.H{"deleted": true})
}

func (s *Server) AdminListOrders(c *gin.Context) {
	q := s.DB.Model(&models.PaymentOrder{})
	if status := c.Query("status"); status != "" && status != "all" {
		q = q.Where("status = ?", status)
	}
	if channel := c.Query("channel"); channel != "" && channel != "all" {
		q = q.Where("channel = ?", channel)
	}
	var list []models.PaymentOrder
	if err := q.Order("id desc").Limit(200).Find(&list).Error; err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "订单列表加载失败", err)
		return
	}
	users, err := userBriefMap(s, orderUserIDs(list))
	if err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "订单用户信息加载失败", err)
		return
	}
	out := make([]gin.H, 0, len(list))
	for _, order := range list {
		out = append(out, gin.H{"order": order, "user": users[order.UserID]})
	}
	OK(c, out)
}

func (s *Server) AdminMarkPaid(c *gin.Context) {
	var req struct {
		TradeNo string `json:"tradeNo"`
	}
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		FailBind(c, err, "订单核销请求参数格式错误")
		return
	}
	tradeNo := strings.TrimSpace(req.TradeNo)
	if tradeNo == "" || len(tradeNo) > 128 {
		Fail(c, 400, "请填写支付渠道的真实交易号（128 字符以内），确认线下到账后再核销")
		return
	}
	var order models.PaymentOrder
	if err := s.DB.First(&order, IDParam(c, "id")).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		Fail(c, 404, "订单不存在")
		return
	} else if err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "读取订单失败", err)
		return
	}
	operator := CurrentUser(c)
	paid, err := s.settlePaidOrderWithOperator(order.OrderNo, order.Channel, tradeNo, order.AmountCents, "admin", operator.ID)
	if err != nil {
		Fail(c, 400, err.Error())
		return
	}
	OK(c, paid)
}

func (s *Server) AdminGetSettings(c *gin.Context) {
	var rows []models.SystemSetting
	if err := s.DB.WithContext(c.Request.Context()).Order("`key` asc").Find(&rows).Error; err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "配置读取失败，请稍后重试", err)
		return
	}
	settings := make(map[string]string)
	secrets := make(map[string]bool)
	for _, row := range rows {
		if isSecretSetting(row.Key) {
			secrets[row.Key] = row.Value != ""
			continue
		}
		settings[row.Key] = row.Value
	}
	OK(c, gin.H{"settings": settings, "secretsConfigured": secrets})
}

func (s *Server) AdminUpdateSettings(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
	var req struct {
		Settings map[string]interface{} `json:"settings"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		FailBind(c, err, "配置保存请求参数格式错误")
		return
	}
	if len(req.Settings) == 0 {
		Fail(c, 400, "没有可保存的配置")
		return
	}
	updates := make(map[string]string, len(req.Settings))
	keys := make([]string, 0, len(req.Settings))
	for key := range req.Settings {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		text, skip, err := normalizeEditableSetting(s.DB, key, req.Settings[key])
		if err != nil {
			Fail(c, http.StatusBadRequest, err.Error())
			return
		}
		if !skip {
			updates[key] = text
		}
	}
	err := s.DB.Transaction(func(tx *gorm.DB) error {
		for _, key := range keys {
			text, exists := updates[key]
			if !exists {
				continue
			}
			if err := tx.Save(&models.SystemSetting{Key: key, Value: text}).Error; err != nil {
				return err
			}
		}
		return validateEnabledSettings(tx, s)
	})
	if err != nil {
		if strings.Contains(err.Error(), "暂不能启用") {
			Fail(c, http.StatusBadRequest, err.Error())
		} else {
			FailWithError(c, http.StatusServiceUnavailable, "配置保存失败，所有更改均已撤销", err)
		}
		return
	}
	s.invalidateSettingsCache()
	OK(c, gin.H{"saved": true})
}

func (s *Server) AdminListProviders(c *gin.Context) {
	var list []models.ProviderConfig
	if err := s.DB.Preload("Models").Order("sort_order asc, id asc").Find(&list).Error; err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "供应商列表加载失败", err)
		return
	}
	out := make([]gin.H, 0, len(list))
	for _, p := range list {
		out = append(out, gin.H{
			"id": p.ID, "provider": p.Provider, "displayName": p.DisplayName, "baseUrl": p.BaseURL,
			"enabled": p.Enabled, "sortOrder": p.SortOrder, "hasApiKey": p.APIKey != "",
			"hasSecretKey": p.SecretKey != "", "models": p.Models,
			"createdAt": p.CreatedAt, "updatedAt": p.UpdatedAt,
		})
	}
	OK(c, out)
}

type providerReq struct {
	Provider    string `json:"provider"`
	DisplayName string `json:"displayName"`
	BaseURL     string `json:"baseUrl"`
	APIKey      string `json:"apiKey"`
	SecretKey   string `json:"secretKey"`
	Enabled     bool   `json:"enabled"`
	SortOrder   int    `json:"sortOrder"`
}

func (s *Server) AdminCreateProvider(c *gin.Context) {
	var req providerReq
	if err := c.ShouldBindJSON(&req); err != nil {
		FailBind(c, err, "供应商创建请求参数格式错误")
		return
	}
	if strings.TrimSpace(req.Provider) == "" || strings.TrimSpace(req.DisplayName) == "" {
		Fail(c, 400, "供应商协议与显示名称不能为空")
		return
	}
	if strings.TrimSpace(req.BaseURL) == "" {
		Fail(c, 400, "Base URL 不能为空")
		return
	}
	if err := validateProviderBaseURL(req.BaseURL); err != nil {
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
	row := models.ProviderConfig{
		Provider: req.Provider, DisplayName: req.DisplayName, BaseURL: strings.TrimRight(req.BaseURL, "/"),
		APIKey: apiKey, SecretKey: secretKey, Enabled: req.Enabled, SortOrder: req.SortOrder,
	}
	if err := s.DB.Create(&row).Error; err != nil {
		FailWithError(c, 500, "供应商创建失败", err)
		return
	}
	OK(c, gin.H{"id": row.ID, "saved": true})
}

func (s *Server) AdminUpdateProvider(c *gin.Context) {
	var req providerReq
	if err := c.ShouldBindJSON(&req); err != nil {
		FailBind(c, err, "供应商保存请求参数格式错误")
		return
	}
	var row models.ProviderConfig
	if err := s.DB.First(&row, IDParam(c, "id")).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		Fail(c, 404, "供应商不存在")
		return
	} else if err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "读取供应商失败", err)
		return
	}
	if req.Provider != "" {
		row.Provider = req.Provider
	}
	if req.DisplayName != "" {
		row.DisplayName = req.DisplayName
	}
	if req.BaseURL != "" {
		if err := validateProviderBaseURL(req.BaseURL); err != nil {
			Fail(c, 400, err.Error())
			return
		}
		row.BaseURL = strings.TrimRight(req.BaseURL, "/")
	}
	row.Enabled, row.SortOrder = req.Enabled, req.SortOrder
	if strings.TrimSpace(req.APIKey) != "" && !strings.HasPrefix(req.APIKey, "****") {
		encrypted, err := encryptSecret(strings.TrimSpace(req.APIKey))
		if err != nil {
			FailWithError(c, 500, "密钥加密失败", err)
			return
		}
		row.APIKey = encrypted
	}
	if strings.TrimSpace(req.SecretKey) != "" && !strings.HasPrefix(req.SecretKey, "****") {
		encrypted, err := encryptSecret(strings.TrimSpace(req.SecretKey))
		if err != nil {
			FailWithError(c, 500, "密钥加密失败", err)
			return
		}
		row.SecretKey = encrypted
	}
	if err := s.DB.Save(&row).Error; err != nil {
		FailWithError(c, 500, "供应商保存失败", err)
		return
	}
	OK(c, gin.H{"saved": true})
}

func (s *Server) AdminDeleteProvider(c *gin.Context) {
	id := IDParam(c, "id")
	var provider models.ProviderConfig
	if err := s.DB.First(&provider, id).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		Fail(c, 404, "供应商不存在")
		return
	} else if err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "读取供应商失败", err)
		return
	}
	err := s.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("provider_id = ?", id).Delete(&models.ProviderModel{}).Error; err != nil {
			return err
		}
		return tx.Delete(&models.ProviderConfig{}, id).Error
	})
	if err != nil {
		FailWithError(c, 500, "供应商删除失败", err)
		return
	}
	OK(c, gin.H{"deleted": true})
}

type modelReq struct {
	ModelID          string `json:"modelId"`
	DisplayName      string `json:"displayName"`
	Capability       string `json:"capability"`
	Unit             string `json:"unit"`
	Credits          int64  `json:"credits"`
	Credits480P      int64  `json:"credits480p"`
	Credits720P      int64  `json:"credits720p"`
	Credits1080P     int64  `json:"credits1080p"`
	Enabled          bool   `json:"enabled"`
	SupportsVideoRef bool   `json:"supportsVideoRef"`
	MaxRefImages     int    `json:"maxRefImages"`
}

func (s *Server) AdminCreateModel(c *gin.Context) {
	var req modelReq
	if err := c.ShouldBindJSON(&req); err != nil {
		FailBind(c, err, "模型创建请求参数格式错误")
		return
	}
	if strings.TrimSpace(req.ModelID) == "" {
		Fail(c, 400, "模型 ID 不能为空")
		return
	}
	var provider models.ProviderConfig
	if err := s.DB.First(&provider, IDParam(c, "id")).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		Fail(c, 404, "供应商不存在")
		return
	} else if err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "读取供应商失败", err)
		return
	}
	req = normalizeModelReq(req)
	row := models.ProviderModel{
		ProviderID: provider.ID, ModelID: req.ModelID, DisplayName: defaultStr(req.DisplayName, req.ModelID),
		Capability: req.Capability, Unit: req.Unit, Credits: req.Credits,
		Credits480P: req.Credits480P, Credits720P: req.Credits720P, Credits1080P: req.Credits1080P,
		Enabled:          req.Enabled,
		SupportsVideoRef: req.SupportsVideoRef, MaxRefImages: req.MaxRefImages,
	}
	if err := s.DB.Create(&row).Error; err != nil {
		FailWithError(c, 500, "模型创建失败", err)
		return
	}
	OK(c, row)
}

func (s *Server) AdminUpdateModel(c *gin.Context) {
	var req modelReq
	if err := c.ShouldBindJSON(&req); err != nil {
		FailBind(c, err, "模型保存请求参数格式错误")
		return
	}
	var row models.ProviderModel
	if err := s.DB.Where("id = ? AND provider_id = ?", IDParam(c, "modelId"), IDParam(c, "id")).First(&row).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		Fail(c, 404, "模型不存在")
		return
	} else if err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "读取模型失败", err)
		return
	}
	req = normalizeModelReq(req)
	if req.ModelID != "" {
		row.ModelID = req.ModelID
	}
	row.DisplayName = defaultStr(req.DisplayName, row.ModelID)
	row.Capability, row.Unit, row.Credits = req.Capability, req.Unit, req.Credits
	row.Credits480P, row.Credits720P, row.Credits1080P = req.Credits480P, req.Credits720P, req.Credits1080P
	row.Enabled, row.SupportsVideoRef, row.MaxRefImages = req.Enabled, req.SupportsVideoRef, req.MaxRefImages
	if err := s.DB.Save(&row).Error; err != nil {
		FailWithError(c, 500, "模型保存失败", err)
		return
	}
	OK(c, row)
}

func (s *Server) AdminDeleteModel(c *gin.Context) {
	res := s.DB.Where("id = ? AND provider_id = ?", IDParam(c, "modelId"), IDParam(c, "id")).Delete(&models.ProviderModel{})
	if res.Error != nil {
		FailWithError(c, 500, "模型删除失败", res.Error)
		return
	}
	if res.RowsAffected == 0 {
		Fail(c, 404, "模型不存在")
		return
	}
	OK(c, gin.H{"deleted": true})
}

func (s *Server) AdminTestProvider(c *gin.Context) {
	var p models.ProviderConfig
	if err := s.DB.First(&p, IDParam(c, "id")).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		Fail(c, 404, "供应商不存在")
		return
	} else if err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "读取供应商失败", err)
		return
	}
	if p.APIKey == "" {
		OK(c, gin.H{"ok": false, "message": "尚未配置 API Key"})
		return
	}
	start := time.Now()
	req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodGet, strings.TrimRight(p.BaseURL, "/")+"/models", nil)
	if err != nil {
		FailWithError(c, 400, "Base URL 无效", err)
		return
	}
	req.Header.Set("Authorization", "Bearer "+decryptSecret(p.APIKey))
	req.Header.Set("Accept", "application/json")
	client := egress.Client(8 * time.Second)
	resp, err := client.Do(req)
	if err != nil {
		OK(c, gin.H{"ok": false, "message": "连接失败：" + err.Error()})
		return
	}
	defer resp.Body.Close()
	OK(c, gin.H{"ok": resp.StatusCode >= 200 && resp.StatusCode < 400, "statusCode": resp.StatusCode, "latencyMs": time.Since(start).Milliseconds(), "message": "供应商接口响应正常"})
}

func (s *Server) AdminGetStorage(c *gin.Context) {
	var list []models.StorageConfig
	if err := s.DB.Order("id asc").Find(&list).Error; err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "存储配置加载失败", err)
		return
	}
	out := make([]gin.H, 0, len(list))
	for _, item := range list {
		out = append(out, gin.H{
			"id": item.ID, "provider": item.Provider, "endpoint": item.Endpoint, "region": item.Region,
			"bucket": item.Bucket, "accessKey": item.AccessKey, "publicBaseUrl": item.PublicBaseURL,
			"enabled": item.Enabled, "hasSecretKey": item.SecretKey != "", "updatedAt": item.UpdatedAt,
		})
	}
	OK(c, out)
}

func (s *Server) AdminUpdateStorage(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
	var req struct {
		Provider      string `json:"provider"`
		Endpoint      string `json:"endpoint"`
		Region        string `json:"region"`
		Bucket        string `json:"bucket"`
		AccessKey     string `json:"accessKey"`
		SecretKey     string `json:"secretKey"`
		PublicBaseURL string `json:"publicBaseUrl"`
		Enabled       bool   `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		FailBind(c, err, "存储配置请求参数格式错误")
		return
	}
	if req.Provider != "oss" && req.Provider != "tos" && req.Provider != "cos" {
		Fail(c, 400, "请选择 OSS / TOS / COS 存储引擎")
		return
	}
	req.Bucket = strings.TrimSpace(req.Bucket)
	req.AccessKey = strings.TrimSpace(req.AccessKey)
	if req.Bucket == "" || req.Endpoint == "" {
		Fail(c, 400, "Endpoint 与 Bucket 不能为空")
		return
	}
	endpoint, err := validateStorageEndpoint(req.Provider, req.Endpoint)
	if err != nil {
		Fail(c, 400, err.Error())
		return
	}
	publicBaseURL := normalizePublicBaseURL(req.PublicBaseURL)
	if publicBaseURL != "" {
		if err := egress.ValidateBaseURL(publicBaseURL); err != nil {
			Fail(c, 400, "公开访问地址无效："+err.Error())
			return
		}
	}
	if utf8.RuneCountInString(req.Bucket) > 128 || utf8.RuneCountInString(req.Region) > 64 || utf8.RuneCountInString(req.AccessKey) > 255 {
		Fail(c, 400, "Bucket、Region 或 AccessKey 长度超出限制")
		return
	}
	var row models.StorageConfig
	err = s.DB.Where("provider = ?", req.Provider).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		row.Provider = req.Provider
	} else if err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "无法读取存储配置", err)
		return
	}
	if req.Enabled && (req.AccessKey == "" || (!storageSecretChanged(req.SecretKey, row.SecretKey) && row.SecretKey == "")) {
		Fail(c, 400, "启用存储前必须填写 AccessKey 与 SecretKey")
		return
	}
	row.Endpoint, row.Region, row.Bucket, row.AccessKey = endpoint, strings.TrimSpace(req.Region), req.Bucket, req.AccessKey
	row.PublicBaseURL = publicBaseURL
	row.Enabled = req.Enabled
	if storageSecretChanged(req.SecretKey, row.SecretKey) {
		encrypted, err := encryptSecret(strings.TrimSpace(req.SecretKey))
		if err != nil {
			FailWithError(c, 500, "存储密钥加密失败", err)
			return
		}
		row.SecretKey = encrypted
	}
	err = s.DB.Transaction(func(tx *gorm.DB) error {
		if req.Enabled {
			if err := tx.Model(&models.StorageConfig{}).Where("id <> ?", row.ID).Update("enabled", false).Error; err != nil {
				return err
			}
		}
		if row.ID == 0 {
			return tx.Create(&row).Error
		}
		return tx.Save(&row).Error
	})
	if err != nil {
		FailWithError(c, 500, "存储配置保存失败", err)
		return
	}
	s.invalidateStorageCache()
	OK(c, gin.H{"saved": true})
}

func (s *Server) AdminTestStorage(c *gin.Context) {
	var req struct {
		Provider string `json:"provider"`
	}
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		FailBind(c, err, "存储测试请求参数格式错误")
		return
	}
	q := s.DB.Model(&models.StorageConfig{})
	if req.Provider != "" {
		q = q.Where("provider = ?", req.Provider)
	} else {
		q = q.Where("enabled = ?", true)
	}
	var cfg models.StorageConfig
	if err := q.First(&cfg).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		Fail(c, 400, "尚未配置对应存储引擎")
		return
	} else if err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "读取存储配置失败", err)
		return
	}
	secret := decryptSecret(cfg.SecretKey)
	if cfg.Bucket == "" || cfg.AccessKey == "" || secret == "" {
		OK(c, gin.H{"ok": false, "message": "存储 AccessKey / SecretKey / Bucket 尚未配置完整"})
		return
	}
	engine, err := storage.New(storage.Config{
		Provider: cfg.Provider, Endpoint: cfg.Endpoint, Region: cfg.Region, Bucket: cfg.Bucket,
		AccessKey: cfg.AccessKey, SecretKey: secret, PublicBaseURL: cfg.PublicBaseURL,
		LocalDir: s.UploadDir, LocalBaseURL: s.PublicURL,
	})
	if err != nil {
		OK(c, gin.H{"ok": false, "message": err.Error()})
		return
	}
	start := time.Now()
	if err := engine.Test(c.Request.Context()); err != nil {
		OK(c, gin.H{"ok": false, "message": "对象存储测试失败：" + err.Error()})
		return
	}
	OK(c, gin.H{
		"ok": true, "message": "已完成真实上传、读取与删除测试", "provider": cfg.Provider,
		"bucket": cfg.Bucket, "latencyMs": time.Since(start).Milliseconds(),
	})
}

func (s *Server) AdminGetTikhub(c *gin.Context) {
	var row models.TikhubConfig
	if err := s.DB.First(&row).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		FailWithError(c, http.StatusServiceUnavailable, "读取 TikHub 配置失败", err)
		return
	}
	var platformPricing, heatWeights interface{}
	if row.PlatformPricingJSON != "" {
		if err := json.Unmarshal([]byte(row.PlatformPricingJSON), &platformPricing); err != nil {
			FailWithError(c, http.StatusInternalServerError, "TikHub 平台计价配置损坏", err)
			return
		}
	}
	if row.HeatWeightsJSON != "" {
		if err := json.Unmarshal([]byte(row.HeatWeightsJSON), &heatWeights); err != nil {
			FailWithError(c, http.StatusInternalServerError, "TikHub 热度权重配置损坏", err)
			return
		}
	}
	OK(c, gin.H{
		"id": row.ID, "baseUrl": row.BaseURL, "creditsPerPage": row.CreditsPerPage,
		"proxyUrl": row.ProxyURL, "videoLinkCredits": row.VideoLinkCredits,
		"platformPricing": platformPricing, "heatWeights": heatWeights,
		"enabled": row.Enabled, "hasApiKey": row.APIKey != "", "updatedAt": row.UpdatedAt,
	})
}

func (s *Server) AdminUpdateTikhub(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
	var req struct {
		BaseURL          string             `json:"baseUrl"`
		APIKey           string             `json:"apiKey"`
		CreditsPerPage   int64              `json:"creditsPerPage"`
		ProxyURL         string             `json:"proxyUrl"`
		VideoLinkCredits int64              `json:"videoLinkCredits"`
		PlatformPricing  map[string]int64   `json:"platformPricing"`
		HeatWeights      map[string]float64 `json:"heatWeights"`
		Enabled          bool               `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		FailBind(c, err, "TikHub 配置请求参数格式错误")
		return
	}
	if strings.TrimSpace(req.BaseURL) == "" {
		Fail(c, 400, "TikHub Base URL 不能为空")
		return
	}
	if err := validateTikhubPricing(req.PlatformPricing, req.CreditsPerPage); err != nil {
		Fail(c, 400, err.Error())
		return
	}
	if req.VideoLinkCredits < 0 || req.VideoLinkCredits > 100_000 {
		Fail(c, 400, "单视频直链积分应为 0–100000 的整数")
		return
	}
	if req.HeatWeights != nil {
		if err := validateHeatWeights(req.HeatWeights); err != nil {
			Fail(c, 400, err.Error())
			return
		}
	}
	baseURL := strings.TrimRight(strings.TrimSpace(req.BaseURL), "/")
	_, err := tikhub.New(tikhub.Config{BaseURL: baseURL, ProxyURL: req.ProxyURL})
	if err != nil {
		Fail(c, 400, err.Error())
		return
	}
	var row models.TikhubConfig
	if err := s.DB.First(&row).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		FailWithError(c, http.StatusServiceUnavailable, "无法读取 TikHub 配置", err)
		return
	}
	if req.Enabled && strings.TrimSpace(req.APIKey) == "" && row.APIKey == "" {
		Fail(c, 400, "启用 TikHub 前必须配置 API Key")
		return
	}
	row.BaseURL = baseURL
	row.CreditsPerPage = req.CreditsPerPage
	row.ProxyURL = strings.TrimSpace(req.ProxyURL)
	row.VideoLinkCredits = req.VideoLinkCredits
	row.Enabled = req.Enabled
	if strings.TrimSpace(req.APIKey) != "" && !strings.HasPrefix(req.APIKey, "****") && strings.TrimSpace(req.APIKey) != decryptSecret(row.APIKey) {
		encrypted, err := encryptSecret(strings.TrimSpace(req.APIKey))
		if err != nil {
			FailWithError(c, 500, "TikHub 密钥加密失败", err)
			return
		}
		row.APIKey = encrypted
	}
	if req.PlatformPricing != nil {
		data, err := json.Marshal(req.PlatformPricing)
		if err != nil {
			FailWithError(c, 400, "TikHub 平台计价配置无法序列化", err)
			return
		}
		row.PlatformPricingJSON = string(data)
	}
	if req.HeatWeights != nil {
		data, err := json.Marshal(req.HeatWeights)
		if err != nil {
			FailWithError(c, 400, "TikHub 热度权重配置无法序列化", err)
			return
		}
		row.HeatWeightsJSON = string(data)
	}
	if err := s.DB.Save(&row).Error; err != nil {
		FailWithError(c, 500, "TikHub 配置保存失败", err)
		return
	}
	OK(c, gin.H{"saved": true})
}

func (s *Server) AdminTestTikhub(c *gin.Context) {
	var row models.TikhubConfig
	if err := s.DB.First(&row).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		FailWithError(c, http.StatusServiceUnavailable, "读取 TikHub 配置失败", err)
		return
	}
	if row.BaseURL == "" {
		OK(c, gin.H{"ok": false, "message": "尚未配置 TikHub Base URL"})
		return
	}
	client, err := tikhub.New(tikhub.Config{BaseURL: row.BaseURL, APIKey: decryptSecret(row.APIKey), ProxyURL: row.ProxyURL})
	if err != nil {
		OK(c, gin.H{"ok": false, "message": err.Error()})
		return
	}
	start := time.Now()
	err = client.Test(c.Request.Context())
	if err != nil {
		OK(c, gin.H{"ok": false, "message": "连接失败：" + err.Error(), "latencyMs": time.Since(start).Milliseconds()})
		return
	}
	OK(c, gin.H{"ok": true, "latencyMs": time.Since(start).Milliseconds(), "message": "TikHub 网关响应正常"})
}

func (s *Server) AdminListJobs(c *gin.Context) {
	q := s.DB.Model(&models.StudioJob{})
	if status := c.Query("status"); status != "" && status != "all" {
		q = q.Where("status = ?", status)
	}
	if userID := c.Query("userId"); userID != "" && userID != "all" {
		q = q.Where("owner_user_id = ?", userID)
	}
	var list []models.StudioJob
	if err := q.Order("id desc").Limit(200).Find(&list).Error; err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "任务列表加载失败", err)
		return
	}
	ids := make([]uint, 0, len(list))
	for _, job := range list {
		ids = append(ids, job.OwnerUserID)
	}
	users, err := userBriefMap(s, ids)
	if err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "任务用户信息加载失败", err)
		return
	}
	out := make([]gin.H, 0, len(list))
	for _, job := range list {
		out = append(out, gin.H{"job": job, "user": users[job.OwnerUserID]})
	}
	OK(c, out)
}

func (s *Server) AdminGetJobOutputs(c *gin.Context) {
	var job models.StudioJob
	if err := s.DB.First(&job, IDParam(c, "id")).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		Fail(c, 404, "任务不存在")
		return
	} else if err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "读取任务失败", err)
		return
	}

	var assets []models.Asset
	if err := s.DB.Where("job_id = ? AND owner_user_id = ?", job.ID, job.OwnerUserID).
		Order("id asc").Find(&assets).Error; err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "读取任务产物失败", err)
		return
	}
	s.resolveAssetURLs(assets)

	var params map[string]interface{}
	if strings.TrimSpace(job.ParamsJSON) != "" {
		if err := json.Unmarshal([]byte(job.ParamsJSON), &params); err != nil {
			FailWithError(c, http.StatusInternalServerError, "任务结果数据损坏", err)
			return
		}
	}
	users, err := userBriefMap(s, []uint{job.OwnerUserID})
	if err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "任务用户信息加载失败", err)
		return
	}
	OK(c, gin.H{
		"job": job, "assets": assets, "params": params, "user": users[job.OwnerUserID],
	})
}

func (s *Server) AdminCancelJob(c *gin.Context) {
	var job models.StudioJob
	if err := s.DB.First(&job, IDParam(c, "id")).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		Fail(c, 404, "任务不存在")
		return
	} else if err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "读取任务失败", err)
		return
	}
	err := s.DB.Transaction(func(tx *gorm.DB) error {
		var fresh models.StudioJob
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&fresh, job.ID).Error; err != nil {
			return err
		}
		if fresh.Status == "succeeded" || fresh.Status == "failed" || fresh.Status == "cancelled" {
			return fmt.Errorf("该任务已结束，无法取消")
		}
		if fresh.Status != "running" && fresh.Status != "queued" && fresh.Status != "waiting_for_user" {
			return fmt.Errorf("任务状态已变化，无法取消")
		}
		if !fresh.CreditsSettled && fresh.CreditsCharged > 0 {
			if err := s.refundReserved(tx, fresh.OwnerUserID, fresh.CreditsCharged, jobBizType(fresh.Tool), fmt.Sprint(fresh.ID), "管理员取消任务，全额退回"); err != nil {
				return err
			}
		}
		now := time.Now()
		return tx.Model(&fresh).Updates(map[string]interface{}{
			"status": "cancelled", "credits_settled": true, "completed_at": &now,
			"error_message": "管理员已取消任务，预冻结积分已全额退回",
		}).Error
	})
	if err != nil {
		if err.Error() == "该任务已结束，无法取消" || err.Error() == "任务状态已变化，无法取消" {
			Fail(c, 400, err.Error())
		} else {
			FailWithError(c, 500, "取消任务失败", err)
		}
		return
	}
	s.cancelRunningStudioJob(job.ID)
	OK(c, gin.H{"cancelled": true})
}

func (s *Server) AdminListLedger(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	if page < 1 {
		page = 1
	}
	pageSize := 50
	q := s.DB.Model(&models.CreditTransaction{})
	if bizType := c.Query("bizType"); bizType != "" && bizType != "all" {
		q = q.Where("biz_type = ?", bizType)
	}
	if userID := c.Query("userId"); userID != "" && userID != "all" {
		q = q.Where("user_id = ?", userID)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "积分流水总数加载失败", err)
		return
	}
	var list []models.CreditTransaction
	if err := q.Order("id desc").Offset((page - 1) * pageSize).Limit(pageSize).Find(&list).Error; err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "积分流水加载失败", err)
		return
	}
	ids := make([]uint, 0, len(list))
	for _, tx := range list {
		ids = append(ids, tx.UserID)
	}
	users, err := userBriefMap(s, ids)
	if err != nil {
		FailWithError(c, http.StatusServiceUnavailable, "积分流水用户信息加载失败", err)
		return
	}
	out := make([]gin.H, 0, len(list))
	for _, tx := range list {
		out = append(out, gin.H{"transaction": tx, "user": users[tx.UserID]})
	}
	OK(c, gin.H{"list": out, "total": total, "page": page, "pageSize": pageSize})
}

func normalizeModelReq(req modelReq) modelReq {
	if req.Capability != "image" && req.Capability != "video" && req.Capability != "understanding" {
		req.Capability = "image"
	}
	if req.Unit == "" {
		req.Unit = "张"
		if req.Capability == "video" {
			req.Unit = "秒"
		}
		if req.Capability == "understanding" {
			req.Unit = "次"
		}
	}
	if req.Credits < 0 {
		req.Credits = 0
	}
	if req.Credits480P < 0 {
		req.Credits480P = 0
	}
	if req.Credits720P < 0 {
		req.Credits720P = 0
	}
	if req.Credits1080P < 0 {
		req.Credits1080P = 0
	}
	if req.Capability != "video" {
		req.Credits480P, req.Credits720P, req.Credits1080P = 0, 0, 0
	}
	if req.MaxRefImages <= 0 {
		req.MaxRefImages = 4
	}
	return req
}

func isSecretSetting(key string) bool {
	lower := strings.ToLower(key)
	return strings.Contains(lower, "privatekey") ||
		strings.Contains(lower, "apikey") ||
		strings.Contains(lower, "secret") ||
		strings.Contains(lower, "publickey") ||
		strings.Contains(lower, "apiv3key") ||
		strings.HasSuffix(lower, ".key")
}

func randomPassword(n int) string {
	const chars = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789"
	b := make([]byte, n)
	raw := make([]byte, n)
	_, _ = rand.Read(raw)
	for i := range b {
		b[i] = chars[int(raw[i])%len(chars)]
	}
	return string(b)
}

func userBriefMap(s *Server, ids []uint) (map[uint]gin.H, error) {
	out := make(map[uint]gin.H)
	if len(ids) == 0 {
		return out, nil
	}
	unique := make([]uint, 0, len(ids))
	seen := map[uint]bool{}
	for _, id := range ids {
		if id > 0 && !seen[id] {
			seen[id] = true
			unique = append(unique, id)
		}
	}
	var users []models.User
	if err := s.DB.Where("id IN ?", unique).Find(&users).Error; err != nil {
		return nil, err
	}
	for _, u := range users {
		out[u.ID] = gin.H{"id": u.ID, "phone": u.Phone, "nickname": u.Nickname, "role": u.Role, "status": u.Status, "credits": u.Credits}
	}
	return out, nil
}

func orderUserIDs(list []models.PaymentOrder) []uint {
	out := make([]uint, 0, len(list))
	for _, order := range list {
		out = append(out, order.UserID)
	}
	return out
}
