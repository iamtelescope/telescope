package config

import (
	"fmt"
	"log/slog"
	"slices"
	"strings"
)

const (
	LogFormatJSON = "json"
	LogFormatText = "text"
)

var logLevels = []string{"debug", "info", "warn", "error"}

type LogConfig struct {
	Level  string `yaml:"level"`
	Format string `yaml:"format"`
}

func (l *LogConfig) applyDefaults() {
	if l.Level == "" {
		l.Level = "info"
	}
	if l.Format == "" {
		l.Format = LogFormatJSON
	}
}

func (l LogConfig) validate() error {
	if !slices.Contains(logLevels, strings.ToLower(l.Level)) {
		return fmt.Errorf("log.level must be one of %s, got %q", strings.Join(logLevels, ", "), l.Level)
	}
	if l.Format != LogFormatJSON && l.Format != LogFormatText {
		return fmt.Errorf("log.format must be %q or %q, got %q", LogFormatJSON, LogFormatText, l.Format)
	}
	return nil
}

func (l LogConfig) SlogLevel() slog.Level {
	var level slog.Level
	if err := level.UnmarshalText([]byte(l.Level)); err != nil {
		return slog.LevelInfo
	}
	return level
}
