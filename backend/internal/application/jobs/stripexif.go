package jobs

import (
	"context"
	"fmt"

	"katalog/backend/internal/imagingmeta"
)

// StripDerivativeMetadata — разовая зачистка: libvips 8.16 писала в WebP-деривативы
// EXIF-чанк (с GPS продавца, если он был в оригинале). Проходит все готовые фото,
// вырезает EXIF/XMP из каждого дериватива и перезаписывает объект по тому же
// ключу; на разницу в байтах поправляет drv_size и storage_used. Повторный
// запуск безопасен: чистые файлы не трогаются.
//
// В проде ключи деривативов кешируются CDN как immutable — после запуска нужен
// сброс кеша у провайдера.
func (p *Service) StripDerivativeMetadata(ctx context.Context) error {
	refs, err := p.Media.ListReadyPhotoRefs(ctx)
	if err != nil {
		return fmt.Errorf("list photos: %w", err)
	}
	var fixed, files int
	for _, ref := range refs {
		var delta int64
		for _, size := range imagingmeta.DerivativeSizes() {
			data, err := p.Store.DownloadDerivative(ctx, ref.ShopID, ref.ID, size)
			if err != nil {
				p.Log.Warn("strip-exif: download", "photo_id", ref.ID, "size", size, "error", err)
				continue
			}
			clean := p.Images.StripWebPMetadata(data)
			if len(clean) == len(data) {
				continue
			}
			if err := p.Store.UploadDerivative(ctx, ref.ShopID, ref.ID, size, clean); err != nil {
				return fmt.Errorf("upload photo %s derivative %d: %w", ref.ID, size, err)
			}
			delta += int64(len(clean) - len(data))
			files++
		}
		if delta == 0 {
			continue
		}
		fixed++
		if err := p.Media.AdjustPhotoDrvSize(ctx, ref.ID, delta); err != nil {
			return fmt.Errorf("adjust drv_size %s: %w", ref.ID, err)
		}
		if err := p.Media.AddShopStorageUsed(ctx, ref.ShopID, delta); err != nil {
			return fmt.Errorf("adjust storage %s: %w", ref.ShopID, err)
		}
	}
	p.Log.Info("strip-exif done", "photos", len(refs), "photos_fixed", fixed, "files_rewritten", files)
	return nil
}
