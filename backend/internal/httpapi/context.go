package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"gorm.io/gorm"
	"sparkstudio/backend/internal/auth"
	"sparkstudio/backend/internal/models"
	"sparkstudio/backend/internal/storage"
)

type Server struct {
	DB                *gorm.DB
	UploadDir         string
	PublicURL         string
	workers           sync.WaitGroup
	activeMu          sync.Mutex
	studioCancels     map[uint]context.CancelFunc
	collectionCancels map[uint]context.CancelFunc
	settingsMu        sync.RWMutex
	settingsCache     map[string]string
	settingsExpires   time.Time
	storageMu         sync.RWMutex
	storageCfg        *models.StorageConfig
	storageCfgLoaded  bool
	storageEngines    map[string]storage.Engine
	storageExpires    time.Time
}

func (s *Server) invalidateSettingsCache() {
	s.settingsMu.Lock()
	s.settingsCache = nil
	s.settingsExpires = time.Time{}
	s.settingsMu.Unlock()
}

func (s *Server) invalidateStorageCache() {
	s.storageMu.Lock()
	s.storageCfg = nil
	s.storageCfgLoaded = false
	s.storageEngines = nil
	s.storageExpires = time.Time{}
	s.storageMu.Unlock()
}

func (s *Server) registerStudioCancel(jobID uint, cancel context.CancelFunc) {
	s.activeMu.Lock()
	defer s.activeMu.Unlock()
	if s.studioCancels == nil {
		s.studioCancels = make(map[uint]context.CancelFunc)
	}
	s.studioCancels[jobID] = cancel
}

func (s *Server) unregisterStudioCancel(jobID uint) {
	s.activeMu.Lock()
	defer s.activeMu.Unlock()
	delete(s.studioCancels, jobID)
}

func (s *Server) cancelRunningStudioJob(jobID uint) {
	s.activeMu.Lock()
	cancel := s.studioCancels[jobID]
	s.activeMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (s *Server) registerCollectionCancel(batchID uint, cancel context.CancelFunc) {
	s.activeMu.Lock()
	defer s.activeMu.Unlock()
	if s.collectionCancels == nil {
		s.collectionCancels = make(map[uint]context.CancelFunc)
	}
	s.collectionCancels[batchID] = cancel
}

func (s *Server) unregisterCollectionCancel(batchID uint) {
	s.activeMu.Lock()
	defer s.activeMu.Unlock()
	delete(s.collectionCancels, batchID)
}

func (s *Server) cancelRunningCollectionBatch(batchID uint) {
	s.activeMu.Lock()
	cancel := s.collectionCancels[batchID]
	s.activeMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func OK(c *gin.Context, data interface{}) {
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "ok", "data": data})
}

func Fail(c *gin.Context, status int, msg string) {
	c.AbortWithStatusJSON(status, gin.H{"code": status, "message": msg, "data": nil})
}

func (s *Server) AuthRequired() gin.HandlerFunc {
	return func(c *gin.Context) {
		h := c.GetHeader("Authorization")
		if !strings.HasPrefix(h, "Bearer ") {
			Fail(c, http.StatusUnauthorized, "请先登录")
			return
		}
		claims, err := auth.ParseToken(strings.TrimPrefix(h, "Bearer "))
		if err != nil {
			Fail(c, http.StatusUnauthorized, "登录已失效，请重新登录")
			return
		}
		var u models.User
		if claims.UserID == 0 {
			Fail(c, http.StatusUnauthorized, "登录已失效，请重新登录")
			return
		}
		if err := s.DB.WithContext(c.Request.Context()).First(&u, claims.UserID).Error; errors.Is(err, gorm.ErrRecordNotFound) {
			Fail(c, http.StatusUnauthorized, "账号不存在")
			return
		} else if err != nil {
			FailWithError(c, http.StatusServiceUnavailable, "暂时无法验证登录状态", err)
			return
		}
		if u.Status != "active" || u.TokenVersion != claims.TokenVersion {
			Fail(c, http.StatusUnauthorized, "登录状态已失效，请重新登录")
			return
		}
		c.Set("user", &u)
		c.Next()
	}
}

func (s *Server) AdminRequired() gin.HandlerFunc {
	return func(c *gin.Context) {
		u := CurrentUser(c)
		if u == nil || u.Role != "admin" {
			Fail(c, http.StatusForbidden, "需要管理员权限")
			return
		}
		c.Next()
	}
}

func CurrentUser(c *gin.Context) *models.User {
	v, ok := c.Get("user")
	if !ok {
		return nil
	}
	u, _ := v.(*models.User)
	return u
}

func IDParam(c *gin.Context, name string) uint {
	n, err := strconv.ParseUint(c.Param(name), 10, strconv.IntSize)
	if err != nil {
		return 0
	}
	return uint(n)
}
