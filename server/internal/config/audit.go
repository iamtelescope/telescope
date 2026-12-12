package config

import "fmt"

const (
	ClientIPFull   = "full"
	ClientIPMasked = "masked"
	ClientIPNone   = "none"

	defaultDeletedRetentionDays     = 90
	defaultActivityRetentionDays    = 90
	defaultMaintenanceRetentionDays = 365
)

type AuditConfig struct {
	Log                      bool         `yaml:"log"`
	Cleaner                  WorkerConfig `yaml:"cleaner"`
	DeletedRetentionDays     *int         `yaml:"deleted_retention_days"`
	ActivityRetentionDays    *int         `yaml:"activity_retention_days"`
	MaintenanceRetentionDays *int         `yaml:"maintenance_retention_days"`
}

type PrivacyConfig struct {
	ClientIP  string `yaml:"client_ip"`
	UserAgent *bool  `yaml:"user_agent"`
}

func intOr(v **int, def int) {
	if *v == nil {
		d := def
		*v = &d
	}
}

func (a *AuditConfig) applyDefaults() {
	a.Cleaner.applyDefaults()
	intOr(&a.DeletedRetentionDays, defaultDeletedRetentionDays)
	intOr(&a.ActivityRetentionDays, defaultActivityRetentionDays)
	intOr(&a.MaintenanceRetentionDays, defaultMaintenanceRetentionDays)
}

func (a AuditConfig) validate() error {
	if err := a.Cleaner.validate("audit.cleaner"); err != nil {
		return err
	}
	for name, v := range map[string]*int{
		"audit.deleted_retention_days":     a.DeletedRetentionDays,
		"audit.activity_retention_days":    a.ActivityRetentionDays,
		"audit.maintenance_retention_days": a.MaintenanceRetentionDays,
	} {
		if v != nil && *v < 0 {
			return fmt.Errorf("%s must be 0 (keep forever) or a number of days, got %d", name, *v)
		}
	}
	return nil
}

func (p *PrivacyConfig) applyDefaults() {
	if p.ClientIP == "" {
		p.ClientIP = ClientIPFull
	}
	if p.UserAgent == nil {
		t := true
		p.UserAgent = &t
	}
}

func (p PrivacyConfig) validate() error {
	switch p.ClientIP {
	case ClientIPFull, ClientIPMasked, ClientIPNone:
		return nil
	default:
		return fmt.Errorf("privacy.client_ip must be one of full, masked, none, got %q", p.ClientIP)
	}
}
