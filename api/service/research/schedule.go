package research

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/53AI/53AIHub/model"
)

type ScheduleConfig struct {
	Time    string `json:"time,omitempty"`
	Weekday *int   `json:"weekday,omitempty"`
	At      string `json:"at,omitempty"`
}

// NextScheduledTime computes the first execution strictly after after.
// Daily and weekly wall-clock times are interpreted in the supplied IANA timezone.
func NextScheduledTime(scheduleType, rawConfig, timezone string, after time.Time) (time.Time, error) {
	location, err := time.LoadLocation(strings.TrimSpace(timezone))
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid timezone %q: %w", timezone, err)
	}
	config, err := parseScheduleConfig(rawConfig)
	if err != nil {
		return time.Time{}, err
	}
	localAfter := after.In(location)

	switch scheduleType {
	case model.ResearchScheduleDaily:
		hour, minute, err := parseClockTime(config.Time)
		if err != nil {
			return time.Time{}, err
		}
		next := time.Date(localAfter.Year(), localAfter.Month(), localAfter.Day(), hour, minute, 0, 0, location)
		if !next.After(localAfter) {
			next = next.AddDate(0, 0, 1)
		}
		return next, nil

	case model.ResearchScheduleWeekly:
		if config.Weekday == nil || *config.Weekday < 0 || *config.Weekday > 6 {
			return time.Time{}, fmt.Errorf("weekly weekday must be provided and be between 0 (Sunday) and 6 (Saturday)")
		}
		hour, minute, err := parseClockTime(config.Time)
		if err != nil {
			return time.Time{}, err
		}
		days := (*config.Weekday - int(localAfter.Weekday()) + 7) % 7
		nextDate := localAfter.AddDate(0, 0, days)
		next := time.Date(nextDate.Year(), nextDate.Month(), nextDate.Day(), hour, minute, 0, 0, location)
		if !next.After(localAfter) {
			next = next.AddDate(0, 0, 7)
		}
		return next, nil

	case model.ResearchScheduleOnce:
		at := strings.TrimSpace(config.At)
		if at == "" {
			return time.Time{}, fmt.Errorf("once schedule requires RFC3339 at")
		}
		next, err := time.Parse(time.RFC3339, at)
		if err != nil {
			return time.Time{}, fmt.Errorf("once schedule at must be RFC3339 with timezone: %w", err)
		}
		if !next.After(after) {
			return time.Time{}, fmt.Errorf("once schedule time must be in the future")
		}
		return next, nil

	default:
		return time.Time{}, fmt.Errorf("unsupported research schedule type %q", scheduleType)
	}
}

func parseScheduleConfig(raw string) (ScheduleConfig, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ScheduleConfig{}, fmt.Errorf("schedule_config is required")
	}
	var config ScheduleConfig
	decoder := json.NewDecoder(bytes.NewBufferString(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&config); err != nil {
		return ScheduleConfig{}, fmt.Errorf("invalid schedule_config: %w", err)
	}
	if err := decoder.Decode(new(interface{})); err != io.EOF {
		return ScheduleConfig{}, fmt.Errorf("schedule_config must contain one JSON object")
	}
	return config, nil
}

func parseClockTime(value string) (int, int, error) {
	parsed, err := time.Parse("15:04", strings.TrimSpace(value))
	if err != nil {
		return 0, 0, fmt.Errorf("schedule time must use HH:mm format")
	}
	return parsed.Hour(), parsed.Minute(), nil
}
