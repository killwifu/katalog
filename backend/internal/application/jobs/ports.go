package jobs

import (
	"context"

	"github.com/google/uuid"

	"katalog/backend/internal/imagingmeta"
)

type ObjectStore interface {
	DownloadOriginal(context.Context, uuid.UUID, uuid.UUID) ([]byte, error)
	DeleteOriginal(context.Context, uuid.UUID, uuid.UUID) error
	DownloadDerivative(context.Context, uuid.UUID, uuid.UUID, int) ([]byte, error)
	UploadDerivative(context.Context, uuid.UUID, uuid.UUID, int, []byte) error
	RemoveDerivatives(context.Context, uuid.UUID, uuid.UUID, []int) error
	RemovePhoto(context.Context, uuid.UUID, uuid.UUID, []int) error
	RemoveShop(context.Context, uuid.UUID) error
}

type ImageProcessor interface {
	ProcessWithWatermark([]byte, imagingmeta.Watermark) (*imagingmeta.Result, error)
	StripWebPMetadata([]byte) []byte
}

type Options struct {
	SiteURL                 string
	TrafficAlertRecipient   string
	TrafficAlertMinViews    int64
	TrafficAlertMultiplier  float64
	RetentionLeadClicksDays int64
	RetentionDailyStatsDays int64
	TrashKeepDays           int64
	PlanStorageLimit        func(plan string) int64
	PlanPrice               func(plan string, year bool) int64
}
