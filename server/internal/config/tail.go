package config

import (
	"fmt"
	"time"
)

const (
	defaultTailMaxDuration  = time.Hour
	defaultTailPollInterval = 2 * time.Second
	defaultTailLookback     = 10 * time.Second
	defaultTailHeartbeat    = 15 * time.Second
	defaultTailRecheck      = 30 * time.Second

	TailMaxDurationFloor    = time.Minute
	TailMaxDurationCeiling  = 24 * time.Hour
	TailPollIntervalFloor   = 500 * time.Millisecond
	TailPollIntervalCeiling = time.Minute
	TailLookbackCeiling     = time.Minute
	TailHeartbeatFloor      = time.Second
	TailHeartbeatCeiling    = 5 * time.Minute
	TailRecheckFloor        = time.Second
	TailRecheckCeiling      = time.Minute
)

type TailConfig struct {
	MaxDuration  time.Duration  `yaml:"max_duration"`
	PollInterval time.Duration  `yaml:"poll_interval"`
	Lookback     *time.Duration `yaml:"lookback"`
	Heartbeat    time.Duration  `yaml:"heartbeat"`
	Recheck      time.Duration  `yaml:"recheck"`
}

func (t TailConfig) LookbackWindow() time.Duration {
	if t.Lookback == nil {
		return defaultTailLookback
	}
	return *t.Lookback
}

func (t *TailConfig) applyDefaults() {
	if t.MaxDuration == 0 {
		t.MaxDuration = defaultTailMaxDuration
	}
	if t.PollInterval == 0 {
		t.PollInterval = defaultTailPollInterval
	}
	if t.Lookback == nil {
		w := defaultTailLookback
		t.Lookback = &w
	}
	if t.Heartbeat == 0 {
		t.Heartbeat = defaultTailHeartbeat
	}
	if t.Recheck == 0 {
		t.Recheck = defaultTailRecheck
	}
}

func (t TailConfig) validate() error {
	if w := t.LookbackWindow(); w < 0 || w > TailLookbackCeiling {
		return fmt.Errorf("tail.lookback must be between 0 and %s, got %s", TailLookbackCeiling, w)
	}
	for _, c := range []struct {
		key        string
		value      time.Duration
		floor, top time.Duration
	}{
		{"tail.max_duration", t.MaxDuration, TailMaxDurationFloor, TailMaxDurationCeiling},
		{"tail.poll_interval", t.PollInterval, TailPollIntervalFloor, TailPollIntervalCeiling},
		{"tail.heartbeat", t.Heartbeat, TailHeartbeatFloor, TailHeartbeatCeiling},
		{"tail.recheck", t.Recheck, TailRecheckFloor, TailRecheckCeiling},
	} {
		if c.value < c.floor || c.value > c.top {
			return fmt.Errorf("%s must be between %s and %s", c.key, c.floor, c.top)
		}
	}
	return nil
}
