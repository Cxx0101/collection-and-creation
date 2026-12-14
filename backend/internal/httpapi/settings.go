package httpapi

import (
	"strconv"
	"time"

	"sparkstudio/backend/internal/models"
)

const settingsCacheTTL = 30 * time.Second

func (s *Server) loadSettingsMap() map[string]string {
	now := time.Now()
	s.settingsMu.RLock()
	if s.settingsCache != nil && now.Before(s.settingsExpires) {
		cached := s.settingsCache
		s.settingsMu.RUnlock()
		return cached
	}
	s.settingsMu.RUnlock()

	var rows []models.SystemSetting
	if err := s.DB.Select("`key`, value").Find(&rows).Error; err != nil {
		return nil
	}
	next := make(map[string]string, len(rows))
	for _, row := range rows {
		next[row.Key] = row.Value
	}
	s.settingsMu.Lock()
	s.settingsCache = next
	s.settingsExpires = time.Now().Add(settingsCacheTTL)
	s.settingsMu.Unlock()
	return next
}

func (s *Server) Setting(key, def string) string {
	if cached := s.loadSettingsMap(); cached != nil {
		if value := cached[key]; value != "" {
			return value
		}
		return def
	}
	var v models.SystemSetting
	if err := s.DB.Where("`key` = ?", key).First(&v).Error; err != nil {
		return def
	}
	if v.Value == "" {
		return def
	}
	return v.Value
}

func (s *Server) SetSetting(key, value string) error {
	if err := s.DB.Save(&models.SystemSetting{Key: key, Value: value}).Error; err != nil {
		return err
	}
	s.invalidateSettingsCache()
	return nil
}

func (s *Server) SettingBool(key string, def bool) bool {
	v := s.Setting(key, strconv.FormatBool(def))
	b, err := strconv.ParseBool(v)
	if err != nil {
		return def
	}
	return b
}

func (s *Server) SettingInt(key string, def int64) int64 {
	v := s.Setting(key, strconv.FormatInt(def, 10))
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return def
	}
	return n
}
