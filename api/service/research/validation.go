package research

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/53AI/53AIHub/model"
	"github.com/53AI/53AIHub/service"
	"github.com/53AI/53AIHub/service/skill"
)

// ValidateResearchTimeWindowConfig validates the only currently supported lookback control.
func ValidateResearchTimeWindowConfig(raw string) error {
	if strings.TrimSpace(raw) == "" || strings.TrimSpace(raw) == "null" {
		return nil
	}
	var config struct {
		LookbackHours int `json:"lookback_hours"`
	}
	if err := json.Unmarshal([]byte(raw), &config); err != nil {
		return fmt.Errorf("time_window_config must be an object with an integer lookback_hours: %w", err)
	}
	if config.LookbackHours < 0 || config.LookbackHours > 24*90 {
		return fmt.Errorf("time_window_config.lookback_hours must be between 0 and %d", 24*90)
	}
	return nil
}

// ValidateResearchWebSearchAccess rejects tasks that cannot perform the required web search.
// The actual search handler still resolves credentials and validates the provider at execution time.
func ValidateResearchWebSearchAccess(agent *model.Agent) error {
	if agent == nil {
		return fmt.Errorf("research Agent is required")
	}
	config, err := agent.GetWebSearchConfig()
	if err != nil {
		return fmt.Errorf("read Agent Web Search configuration: %w", err)
	}
	if config == nil || !config.Enable {
		return fmt.Errorf("Agent Web Search must be enabled before creating a research task")
	}
	switch config.SourceType {
	case "api":
		if strings.TrimSpace(config.PlatformSettingID) == "" || strings.TrimSpace(config.PlatformKey) == "" {
			return fmt.Errorf("Agent Web Search API configuration is incomplete")
		}
	case "model":
		// Provider/model compatibility is checked by the configured search handler.
	default:
		return fmt.Errorf("Agent Web Search source is not configured")
	}
	return nil
}

// ValidateResearchSkillAccess applies the existing Skill Library publication,
// enablement and Agent binding rules. It never bypasses WorkAI permissions.
func ValidateResearchSkillAccess(ctx context.Context, agent *model.Agent, user *model.User, skillName string) (*skill.Skill, error) {
	if agent == nil || user == nil {
		return nil, fmt.Errorf("Agent and task owner are required")
	}
	skillName = strings.TrimSpace(skillName)
	if skillName == "" {
		skillName = "continuous-research"
	}
	if skillName != "continuous-research" {
		return nil, fmt.Errorf("research skill %q is not supported by the current result schema", skillName)
	}
	loaded := skill.GetManager().GetSkill(agent.Eid, skillName)
	if loaded == nil {
		return nil, fmt.Errorf("research skill %q is not installed for this enterprise", skillName)
	}
	if agent.AgentUsage != model.AgentUsageWorkAI {
		return loaded, nil
	}
	paths, err := service.NewSkillLibraryService().GetAgentRunnableSkillPathSet(ctx, agent.Eid, agent.AgentID, user.UserID)
	if err != nil {
		return nil, fmt.Errorf("load Agent runnable Skill set: %w", err)
	}
	path := filepath.Clean(strings.TrimSpace(loaded.Path))
	if path == "" || path == "." {
		return nil, fmt.Errorf("research skill %q has no runnable installation path", skillName)
	}
	if _, ok := paths[path]; !ok {
		return nil, fmt.Errorf("research skill %q is not published, enabled and bound to this Agent", skillName)
	}
	return loaded, nil
}
