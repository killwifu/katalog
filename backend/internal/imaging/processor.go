package imaging

import "katalog/backend/internal/imagingmeta"

type Processor struct{}

func (Processor) ProcessWithWatermark(data []byte, wm imagingmeta.Watermark) (*imagingmeta.Result, error) {
	return ProcessWithWatermark(data, wm)
}

func (Processor) StripWebPMetadata(data []byte) []byte { return StripWebPMetadata(data) }
