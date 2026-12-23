package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/53AI/53AIHub/common/utils/hashids"
	"github.com/53AI/53AIHub/model"
)

// validateAgentKnowledgeScopeSetting 校验智能体 Settings 中的 knowledge_scope_setting：
// 所选空间与知识库必须归属当前企业，阻断跨租户绑定或挂载个人私有库。
func validateAgentKnowledgeScopeSetting(ctx context.Context, eid int64, settingsJSON string) error {
	if strings.TrimSpace(settingsJSON) == "" {
		return nil
	}
	var settings map[string]interface{}
	if err := json.Unmarshal([]byte(settingsJSON), &settings); err != nil {
		return nil
	}
	raw, exists := settings["knowledge_scope_setting"]
	if !exists || raw == nil {
		return nil
	}
	rawBytes, err := json.Marshal(raw)
	if err != nil {
		return errors.New("invalid knowledge_scope_setting")
	}
	var cfg model.KnowledgeScopeConfig
	if err := json.Unmarshal(rawBytes, &cfg); err != nil {
		return errors.New("invalid knowledge_scope_setting format")
	}
	if !cfg.Enable && len(cfg.SpaceIDs) == 0 && len(cfg.LibraryIDs) == 0 {
		return nil
	}

	spaceIDs, err := parseUniqueScopeIDs(cfg.SpaceIDs, "space_id")
	if err != nil {
		return err
	}
	libraryIDs, err := parseUniqueScopeIDs(cfg.LibraryIDs, "library_id")
	if err != nil {
		return err
	}

	if len(spaceIDs) > 0 {
		var count int64
		if err := model.DB.WithContext(ctx).Model(&model.Space{}).
			Where("eid = ? AND id IN ?", eid, spaceIDs).
			Count(&count).Error; err != nil {
			return fmt.Errorf("校验关联空间失败: %w", err)
		}
		if int(count) != len(spaceIDs) {
			return errors.New("关联空间不存在或不属于当前企业")
		}
	}

	if len(libraryIDs) > 0 {
		var count int64
		if err := model.DB.WithContext(ctx).Model(&model.Library{}).
			Where("eid = ? AND id IN ? AND (library_kind IS NULL OR library_kind <> ?)", eid, libraryIDs, model.LIBRARY_KIND_PERSONAL_USER).
			Count(&count).Error; err != nil {
			return fmt.Errorf("校验关联知识库失败: %w", err)
		}
		if int(count) != len(libraryIDs) {
			return errors.New("关联知识库不存在、不属于当前企业或不可公开绑定")
		}
	}

	return nil
}

func parseUniqueScopeIDs(rawIDs []string, label string) ([]int64, error) {
	if len(rawIDs) == 0 {
		return nil, nil
	}
	seen := make(map[int64]struct{}, len(rawIDs))
	ids := make([]int64, 0, len(rawIDs))
	for _, raw := range rawIDs {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		id, err := hashids.TryParseID(trimmed)
		if err != nil || id <= 0 {
			return nil, fmt.Errorf("无效的 %s: %s", label, trimmed)
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	return ids, nil
}
