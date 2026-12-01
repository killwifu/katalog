package jobs

import (
	"context"
	"fmt"

	"katalog/backend/internal/imagingmeta"

	"github.com/google/uuid"
)

// staleUploadHours — через сколько часов незавершённая загрузка считается
// брошенной. Массовая загрузка с телефона идёт минутами, но confirm уходит
// сразу после последнего файла, поэтому сутки — заведомо безопасный запас.
const staleUploadHours = 24

// staleProcessingHours — потолок для обработки одного фото. Задача имеет
// таймаут 2 минуты и пять ретраев с backoff, так что шесть часов означают,
// что задачи больше нет: она в архиве asynq или потерялась вместе с Redis.
const staleProcessingHours = 6

// UploadsCleanup убирает фото, застрявшие в статусе uploading.
//
// Фото попадает туда при выдаче presign и выходит на confirm. Если confirm
// не дошёл — сеть, перезагрузка вкладки, ошибка сервера, — строка остаётся
// навсегда и продолжает занимать квоту продавца: CountShopPhotos считает всё,
// кроме failed. На боевом стенде таких накопилось шесть штук за неделю,
// и вернуть их было нечем: задача на обработку не поставлена, а исходник
// в S3 никем не учтён.
func (p *Service) UploadsCleanup(ctx context.Context) error {
	if err := p.failStaleProcessing(ctx); err != nil {
		return err
	}

	stale, err := p.Media.DeleteStaleUploads(ctx, staleUploadHours)
	if err != nil {
		return fmt.Errorf("delete stale uploads: %w", err)
	}
	if len(stale) == 0 {
		return nil
	}

	// Оригинал мог и не доехать в S3 — удаление «на всякий случай»
	// и его отсутствие ошибкой не считаем. Строку в БД мы уже убрали,
	// и повторять проход из-за мусорного объекта незачем.
	var removed int
	for _, ph := range stale {
		if err := p.Store.DeleteOriginal(ctx, ph.ShopID, ph.ID); err != nil {
			p.Log.Warn("cleanup: delete orphan original", "photo_id", ph.ID, "error", err)
			continue
		}
		removed++
	}
	p.Log.Info("stale uploads cleaned", "photos", len(stale), "originals_removed", removed)
	return nil
}

// failStaleProcessing переводит в failed фото, зависшие в processing.
// Вызывается из UploadsCleanup: обе уборки чинят одну и ту же поломку —
// фото без задачи в очереди.
func (p *Service) failStaleProcessing(ctx context.Context) error {
	ids, err := p.Media.FailStaleProcessing(ctx, staleProcessingHours)
	if err != nil {
		return fmt.Errorf("fail stale processing: %w", err)
	}
	if len(ids) > 0 {
		p.Log.Warn("stale processing photos marked failed", "photos", len(ids))
	}
	return nil
}

// StoragePurge убирает объекты S3, осиротевшие после удаления альбома
// или магазина: строки снёс каскад по внешнему ключу, а о хранилище он
// ничего не знает. Пустой список фото означает весь магазин.
func (p *Service) StoragePurge(ctx context.Context, shopID uuid.UUID, photoIDs []uuid.UUID) error {

	if len(photoIDs) == 0 {
		if err := p.Store.RemoveShop(ctx, shopID); err != nil {
			return fmt.Errorf("purge shop %s: %w", shopID, err)
		}
		p.Log.Info("shop storage purged", "shop_id", shopID)
		return nil
	}

	for _, id := range photoIDs {
		if err := p.Store.RemovePhoto(ctx, shopID, id, imagingmeta.DerivativeSizes()); err != nil {
			return fmt.Errorf("purge photo %s: %w", id, err)
		}
	}
	p.Log.Info("photo storage purged", "shop_id", shopID, "photos", len(photoIDs))
	return nil
}
