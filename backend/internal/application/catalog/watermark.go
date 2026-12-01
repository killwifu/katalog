package catalog

import (
	"encoding/json"
	"strings"

	"katalog/backend/internal/domain"
	"katalog/backend/internal/imagingmeta"
)

type AlbumWatermark struct {
	Enabled  bool   `json:"enabled"`
	Position string `json:"position"`
}

func parseAlbumWatermark(raw json.RawMessage) ([]byte, error) {
	if string(raw) == "null" {
		return nil, nil
	}
	var wm AlbumWatermark
	if err := json.Unmarshal(raw, &wm); err != nil {
		return nil, invalid("invalid_watermark", "watermark must be null or {enabled, position}")
	}
	if wm.Position == "" {
		wm.Position = "br"
	}
	if !imagingmeta.ValidWatermarkPosition(wm.Position) {
		return nil, invalid("invalid_watermark",
			"watermark.position must be \"tile\" or comma-separated distinct cells of "+strings.Join(imagingmeta.WatermarkPositions, ", "))
	}
	return json.Marshal(wm)
}

// watermarkEnabled — включён ли знак: raw — {"enabled": …} знака альбома
// или настройки магазина, если nested (знак лежит в settings.watermark).
func watermarkEnabled(raw []byte, nested bool) bool {
	if len(raw) == 0 {
		return false
	}
	var wm struct {
		Enabled bool `json:"enabled"`
	}
	if nested {
		var s struct {
			Watermark *struct {
				Enabled bool `json:"enabled"`
			} `json:"watermark"`
		}
		if json.Unmarshal(raw, &s) != nil || s.Watermark == nil {
			return false
		}
		return s.Watermark.Enabled
	}
	return json.Unmarshal(raw, &wm) == nil && wm.Enabled
}

// WatermarkChange checks whether a seller may turn on a watermark.
func WatermarkChange(plan string, before, after []byte, nested bool) error {
	if plan == domain.PlanFree && watermarkEnabled(after, nested) && !watermarkEnabled(before, nested) {
		return forbidden("watermark_plan_required", "watermark is not available on the free plan")
	}
	return nil
}
