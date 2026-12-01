package jobworker

import (
	"katalog/backend/internal/application/jobs"
	"katalog/backend/internal/config"
)

func options(cfg config.Config) jobs.Options {
	return jobs.Options{
		SiteURL:                 cfg.SiteURL,
		TrafficAlertRecipient:   cfg.Mail.AdminEmail,
		TrafficAlertMinViews:    cfg.TrafficAlertMinViews,
		TrafficAlertMultiplier:  cfg.TrafficAlertMultiplier,
		RetentionLeadClicksDays: cfg.RetentionLeadClicksDays,
		RetentionDailyStatsDays: cfg.RetentionDailyStatsDays,
		TrashKeepDays:           cfg.TrashKeepDays,
		PlanStorageLimit:        func(plan string) int64 { return cfg.Billing.Limits(plan).MaxStorage },
		PlanPrice:               cfg.Billing.Price,
	}
}
