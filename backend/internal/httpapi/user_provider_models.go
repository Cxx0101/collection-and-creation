package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"sparkstudio/backend/internal/models"
)

func validUserModelCapability(capability string) bool {
	return capability == "image" || capability == "video" || capability == "understanding"
}

func userProviderModels(provider models.UserProviderConfig) []models.UserProviderModel {
	if provider.ModelConfigsJSON != "" {
		var configured []models.UserProviderModel
		if err := json.Unmarshal([]byte(provider.ModelConfigsJSON), &configured); err == nil && len(configured) > 0 {
			return configured
		}
	}
	capability := defaultStr(provider.Capability, "image")
	configured := make([]models.UserProviderModel, 0)
	seen := make(map[string]bool)
	for _, raw := range strings.Split(provider.Models, ",") {
		modelID := strings.TrimSpace(raw)
		if modelID == "" || seen[modelID] {
			continue
		}
		seen[modelID] = true
		configured = append(configured, models.UserProviderModel{
			ModelID: modelID, DisplayName: modelID, Capability: capability,
		})
	}
	return configured
}

func saveUserProviderModels(req userProviderReq, provider *models.UserProviderConfig) error {
	if req.ModelConfigs == nil {
		modelIDs := strings.TrimSpace(req.Models)
		capability := defaultStr(req.Capability, "image")
		if modelIDs == "" {
			return fmt.Errorf("请填写模型 ID")
		}
		if !validUserModelCapability(capability) {
			return fmt.Errorf("模型能力类型无效")
		}
		if modelIDs != provider.Models || capability != provider.Capability {
			provider.ModelConfigsJSON = ""
		}
		provider.Models, provider.Capability = modelIDs, capability
		return nil
	}

	if len(req.ModelConfigs) == 0 || len(req.ModelConfigs) > remoteModelsMaxItems {
		return fmt.Errorf("请配置 1 至 %d 个模型", remoteModelsMaxItems)
	}
	configured := make([]models.UserProviderModel, 0, len(req.ModelConfigs))
	modelIDs := make([]string, 0, len(req.ModelConfigs))
	seen := make(map[string]bool, len(req.ModelConfigs))
	for _, model := range req.ModelConfigs {
		model.ModelID = strings.TrimSpace(model.ModelID)
		if model.ModelID == "" || strings.Contains(model.ModelID, ",") || utf8.RuneCountInString(model.ModelID) > 120 {
			return fmt.Errorf("模型 ID 必须为 1 至 120 个字符，且不能含英文逗号")
		}
		if seen[model.ModelID] {
			return fmt.Errorf("模型 ID 重复：%s", model.ModelID)
		}
		if !validUserModelCapability(model.Capability) {
			return fmt.Errorf("请选择模型「%s」的能力类型", model.ModelID)
		}
		model.DisplayName = defaultStr(strings.TrimSpace(model.DisplayName), model.ModelID)
		if utf8.RuneCountInString(model.DisplayName) > 120 {
			return fmt.Errorf("模型显示名称不能超过 120 个字符")
		}
		seen[model.ModelID] = true
		modelIDs = append(modelIDs, model.ModelID)
		configured = append(configured, model)
	}

	modelsCSV := strings.Join(modelIDs, ",")
	if len(modelsCSV) > 65535 {
		return fmt.Errorf("模型 ID 总长度超出存储上限")
	}
	if utf8.RuneCountInString(req.DisplayName) > 64 {
		return fmt.Errorf("供应商名称不能超过 64 个字符")
	}
	data, err := json.Marshal(configured)
	if err != nil {
		return err
	}
	provider.Models = modelsCSV
	provider.Capability = configured[0].Capability
	provider.ModelConfigsJSON = string(data)
	return nil
}

func userProviderStudioModel(provider models.UserProviderConfig, model models.UserProviderModel) models.ProviderModel {
	return models.ProviderModel{
		ModelID: model.ModelID, DisplayName: provider.DisplayName + " · " + model.DisplayName,
		Capability: model.Capability, Unit: unitForCapability(model.Capability), MaxRefImages: 4,
	}
}

func (s *Server) resolveUserProviderModel(userID uint, value, capability string) (*models.ProviderModel, *models.UserProviderConfig, string, error) {
	query := s.DB.Where("owner_user_id = ? AND enabled = ?", userID, true)
	modelID := strings.TrimSpace(value)
	if rest, encoded := strings.CutPrefix(modelID, "custom:"); encoded {
		idText, name, found := strings.Cut(rest, ":")
		id, err := strconv.ParseUint(idText, 10, 64)
		if err != nil || id == 0 || !found || strings.TrimSpace(name) == "" {
			return nil, nil, "", errors.New("自有模型选项无效，请重新选择")
		}
		query = query.Where("id = ?", id)
		modelID = strings.TrimSpace(name)
	}
	var providers []models.UserProviderConfig
	if err := query.Order("id asc").Find(&providers).Error; err != nil {
		return nil, nil, "", fmt.Errorf("自有模型配置读取失败：%w", err)
	}
	mismatch := false
	for _, provider := range providers {
		for _, model := range userProviderModels(provider) {
			if modelID != "" && model.ModelID != modelID {
				continue
			}
			if model.Capability != capability {
				mismatch = true
				continue
			}
			resolved := userProviderStudioModel(provider, model)
			return &resolved, &provider, provider.Provider, nil
		}
	}
	if mismatch {
		return nil, nil, "", errors.New("自有模型能力与当前创作区不匹配")
	}
	return nil, nil, "", errors.New("未找到所选自有模型，请重新选择")
}
