// Package jobs выполняет фоновые сценарии приложения.
package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/google/uuid"

	"katalog/backend/internal/domain"
	"katalog/backend/internal/imagingmeta"
	"katalog/backend/internal/notification"
	"katalog/backend/internal/payment"
)

type Service struct {
	Media        MediaRepository
	Analytics    AnalyticsRepository
	Views        ViewCounters
	LogoFailures LogoFailures
	Renewals     BillingRepository
	Store        ObjectStore
	Images       ImageProcessor

	Revalidate    interface{ Shop(string) }
	Billing       payment.Gateway
	PaymentEvents interface {
		Redeliver(context.Context, string, string) error
	}
	Cfg  Options
	Mail notification.Sender
	Log  *slog.Logger
}

// PhotoProcess — пайплайн обработки фото (см. инвариант в CLAUDE.md):
// скачать оригинал -> magic bytes -> лимит разрешения до декодирования ->
// EXIF-ориентация + полная зачистка метаданных -> деривативы WebP -> pHash ->
// статус ready. Ошибки контента постоянны (failed + SkipRetry), ошибки
// инфраструктуры ретраятся, после исчерпания ретраев задача уходит в архив
// asynq (дедлеттер).
func (p *Service) PhotoProcess(ctx context.Context, photoID uuid.UUID) error {
	log := p.Log.With("photo_id", photoID)

	photo, err := p.Media.GetPhoto(ctx, photoID)
	if errors.Is(err, ErrNotFound) {
		log.Warn("photo not found, skipping")
		return nil
	}
	if err != nil {
		return fmt.Errorf("load photo: %w", err)
	}
	if photo.Status != domain.PhotoProcessing {
		// Идемпотентность: повторная доставка уже обработанной задачи.
		log.Info("photo not in processing status, skipping", "status", photo.Status)
		return nil
	}

	data, err := p.Store.DownloadOriginal(ctx, photo.ShopID, photo.ID)
	// PUT-ссылка многоразовая: изменившийся размер отклоняем до декодирования.
	// shortcut: замена тем же размером неотличима; для фиксации байтов нужен ETag/version при confirm.
	reason := ""
	if errors.Is(err, imagingmeta.ErrOriginalTooLarge) {
		reason = imagingmeta.FailFileTooLarge
	} else if err == nil && int64(len(data)) != photo.OrigSize {
		reason = string(imagingmeta.FailCorrupt)
	}
	if reason != "" {
		if err := p.failAndRelease(ctx, photo, reason); err != nil {
			return fmt.Errorf("reject replaced original: %w", err)
		}
		return fmt.Errorf("original changed after confirm: %s: %w", reason, ErrPermanent)
	}
	if err != nil {
		return fmt.Errorf("download original: %w", err)
	}

	wm := p.watermarkFor(ctx, photo.ShopID, photo.AlbumID)
	res, err := p.Images.ProcessWithWatermark(data, wm)
	// Знак сменили, пока шла отрисовка: перерисовка альбома это фото не
	// увидит (оно ещё не ready) — рисуем заново с новым знаком.
	if now := p.watermarkFor(ctx, photo.ShopID, photo.AlbumID); err == nil && now != wm {
		res, err = p.Images.ProcessWithWatermark(data, now)
	}
	var vErr *imagingmeta.ValidationError
	if errors.As(err, &vErr) {
		log.Warn("photo validation failed", "reason", vErr.Reason)
		if dbErr := p.failAndRelease(ctx, photo, string(vErr.Code)); dbErr != nil {
			return fmt.Errorf("mark photo failed: %w", dbErr)
		}
		return fmt.Errorf("validation: %s: %w", vErr.Reason, ErrPermanent)
	}
	if err != nil {
		return fmt.Errorf("process image: %w", err)
	}

	var drvBytes int64
	for size, blob := range res.Derivatives {
		if err := p.Store.UploadDerivative(ctx, photo.ShopID, photo.ID, size, blob); err != nil {
			return fmt.Errorf("upload derivative %d: %w", size, err)
		}
		drvBytes += int64(len(blob))
	}

	// Три записи одной транзакцией. Порознь сбой на второй или третьей
	// оставлял расхождение навсегда: статус ready уже проставлен, ретрай
	// задачи видит его и пропускает обработку (идемпотентность выше), так
	// что байты деривативов и счётчик альбома не досчитаются уже никогда.
	// В транзакции сбой откатывает и статус — ретрай доводит дело до конца.
	ready, err := p.Media.MarkPhotoReady(ctx, photo, Dimensions{
		Width: int32(res.Width), Height: int32(res.Height), PHash: res.PHash,
	}, drvBytes)
	if err != nil {
		return err
	}
	if !ready {
		return p.dropLateDerivatives(ctx, photo)
	}

	// Фото стало видимым на витрине — инвалидируем ISR-кеш магазина.
	if shop, err := p.Media.GetShopByID(ctx, photo.ShopID); err != nil {
		log.Warn("load shop for revalidate failed", "error", err)
	} else {
		p.Revalidate.Shop(shop.Slug)
	}

	log.Info("photo processed", "width", res.Width, "height", res.Height, "derivative_bytes", drvBytes)
	return nil
}

// watermarkFor читает настройку знака из shops.settings и переопределение
// альбома (albums.watermark: включён ли и где). Ошибка здесь не должна
// ронять обработку: фото важнее подписи, поэтому при сбое просто
// обрабатываем без знака и пишем в лог.
func (p *Service) watermarkFor(ctx context.Context, shopID, albumID uuid.UUID) imagingmeta.Watermark {
	shop, err := p.Media.GetShopByID(ctx, shopID)
	if err != nil {
		p.Log.Warn("load shop for watermark", "shop_id", shopID, "error", err)
		return imagingmeta.Watermark{}
	}
	var settings struct {
		Watermark struct {
			Enabled  bool    `json:"enabled"`
			Text     string  `json:"text"`
			Opacity  float64 `json:"opacity"`
			Position string  `json:"position"`
			Color    string  `json:"color"`
		} `json:"watermark"`
	}
	if err := json.Unmarshal(shop.Settings, &settings); err != nil {
		p.Log.Warn("parse shop settings", "shop_id", shopID, "error", err)
		return imagingmeta.Watermark{}
	}
	wm := settings.Watermark
	// Альбом может включить, выключить знак или сдвинуть его (макет 11–12).
	if raw, err := p.Media.GetAlbumWatermark(ctx, albumID); err != nil {
		p.Log.Warn("load album watermark", "album_id", albumID, "error", err)
	} else if len(raw) > 0 {
		var own struct {
			Enabled  bool   `json:"enabled"`
			Position string `json:"position"`
		}
		if err := json.Unmarshal(raw, &own); err == nil {
			wm.Enabled = own.Enabled
			if own.Position != "" {
				wm.Position = own.Position
			}
		}
	}
	if !wm.Enabled {
		return imagingmeta.Watermark{}
	}
	// Текст знака — подпись магазина; если её ещё не задавали, знаком
	// служит название витрины (так же делает кабинет при включении).
	if wm.Text == "" {
		wm.Text = shop.Name
	}
	settings.Watermark = wm
	opacity := settings.Watermark.Opacity
	if opacity <= 0 {
		opacity = 0.55
	}
	return imagingmeta.Watermark{
		Text:     settings.Watermark.Text,
		Opacity:  opacity,
		Position: settings.Watermark.Position,
		Color:    settings.Watermark.Color,
	}
}

// dropLateDerivatives: пока шла обработка, фото перестало её ждать —
// обычно его заблокировал модератор. Деривативы уже залиты, а блокировка
// удаляла их раньше, чем они появились; оставить их — значит раздавать
// заблокированное по прямой ссылке. Готовое фото (параллельная доставка
// той же задачи) не трогаем: его деривативы и есть эти файлы.
func (p *Service) dropLateDerivatives(ctx context.Context, photo Photo) error {
	cur, err := p.Media.GetPhoto(ctx, photo.ID)
	if errors.Is(err, ErrNotFound) {
		cur.Status = domain.PhotoFailed // строки нет — файлы ничьи
	} else if err != nil {
		return fmt.Errorf("reload photo: %w", err)
	}
	if cur.Status == domain.PhotoReady {
		return nil
	}
	p.Log.Info("photo left processing during work, dropping derivatives",
		"photo_id", photo.ID, "status", cur.Status)
	if err := p.Store.RemoveDerivatives(ctx, photo.ShopID, photo.ID, imagingmeta.DerivativeSizes()); err != nil {
		return fmt.Errorf("remove late derivatives: %w", err)
	}
	return nil
}

// failAndRelease помечает фото failed и возвращает в тариф байты оригинала:
// файл не прошёл проверку (не картинка, SVG, «бомба») и обработан не будет
// никогда, а до фикса продолжал занимать место продавца, пока тот сам не
// удалит фото и не очистит корзину. Статус и счётчик — одной транзакцией;
// мусорный оригинал из S3 — после, без отката при сбое (его подберёт уборка).
func (p *Service) failAndRelease(ctx context.Context, photo Photo, reason string) error {
	failed, err := p.Media.MarkPhotoFailed(ctx, photo, reason)
	if err != nil || !failed {
		return err
	}
	if err := p.Store.DeleteOriginal(ctx, photo.ShopID, photo.ID); err != nil {
		p.Log.Warn("failed photo: delete original", "photo_id", photo.ID, "error", err)
	}
	return nil
}
