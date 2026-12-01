package jobs

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"katalog/backend/internal/domain"
	"katalog/backend/internal/imagingmeta"
)

// AlbumRewatermark перерисовывает деривативы готовых фото альбома с
// текущим знаком (знак «запекается» в картинку при обработке). Ключи S3 те
// же, поэтому в конце поднимается shops.media_rev — он стоит в адресах
// картинок, и браузер с CDN не отдадут старую копию из кеша.
//
// Задачи одного альбома идут по очереди (advisory lock): две быстрые смены
// знака иначе рисовали бы параллельно, и последней могла лечь картинка со
// старым знаком, а drv_size двоился. Вторая задача ждёт первую и рисует уже
// с последней настройкой. Повтор задачи безопасен.
func (p *Service) AlbumRewatermark(ctx context.Context, albumID uuid.UUID) error {
	return p.Media.WithAlbumRewatermarkLock(ctx, albumID, func() error {
		refs, err := p.Media.ListReadyAlbumPhotoRefs(ctx, albumID)
		if err != nil {
			return fmt.Errorf("list album photos: %w", err)
		}
		if len(refs) == 0 {
			return nil
		}
		shopID := refs[0].ShopID
		for _, ref := range refs {
			if err := p.rewatermarkPhoto(ctx, ref.ID, ref.ShopID, albumID); err != nil {
				return err
			}
		}
		if err := p.Media.BumpShopMediaRev(ctx, shopID); err != nil {
			return fmt.Errorf("bump media rev: %w", err)
		}
		if shop, err := p.Media.GetShopByID(ctx, shopID); err != nil {
			p.Log.Warn("load shop for revalidate failed", "error", err)
		} else {
			p.Revalidate.Shop(shop.Slug)
		}
		p.Log.Info("album rewatermarked", "album_id", albumID, "photos", len(refs))
		return nil
	})
}

func (p *Service) rewatermarkPhoto(ctx context.Context, photoID, shopID, albumID uuid.UUID) error {
	log := p.Log.With("photo_id", photoID)
	data, err := p.Store.DownloadOriginal(ctx, shopID, photoID)
	if errors.Is(err, imagingmeta.ErrObjectNotFound) {
		// Оригинала нет — перерисовать нечем; остальные фото альбома важнее.
		log.Warn("rewatermark: original missing")
		return nil
	}
	if err != nil {
		return fmt.Errorf("download original %s: %w", photoID, err)
	}
	res, err := p.Images.ProcessWithWatermark(data, p.watermarkFor(ctx, shopID, albumID))
	var vErr *imagingmeta.ValidationError
	if errors.As(err, &vErr) {
		// Оригинал уже проходил проверку; не прошёл сейчас — оставляем
		// старые деривативы, а не роняем весь альбом.
		log.Warn("rewatermark: validation", "reason", vErr.Reason)
		return nil
	}
	if err != nil {
		return fmt.Errorf("process %s: %w", photoID, err)
	}
	// Пока шла отрисовка, фото могли заблокировать, удалить или вычистить
	// из корзины: блокировка уже убрала деривативы, и вернуть их — значит
	// снова раздавать заблокированное.
	if ok, err := p.stillReady(ctx, photoID); err != nil || !ok {
		return err
	}
	var size int64
	for px, blob := range res.Derivatives {
		if err := p.Store.UploadDerivative(ctx, shopID, photoID, px, blob); err != nil {
			return fmt.Errorf("upload photo %s derivative %d: %w", photoID, px, err)
		}
		size += int64(len(blob))
	}
	// И после заливки: блокировка могла пройти между проверкой и заливкой.
	photo, err := p.Media.GetPhoto(ctx, photoID)
	if errors.Is(err, ErrNotFound) || (err == nil && photo.Status != domain.PhotoReady) {
		log.Info("rewatermark: photo left ready during work, dropping derivatives")
		if err := p.Store.RemoveDerivatives(ctx, shopID, photoID, imagingmeta.DerivativeSizes()); err != nil {
			return fmt.Errorf("remove late derivatives: %w", err)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("reload photo %s: %w", photoID, err)
	}
	// drv_size меряем заново целиком: новый размер минус старый.
	delta := size - photo.DrvSize
	if delta == 0 {
		return nil
	}
	if err := p.Media.AdjustPhotoDrvSize(ctx, photoID, delta); err != nil {
		return fmt.Errorf("adjust drv_size %s: %w", photoID, err)
	}
	if err := p.Media.AddShopStorageUsed(ctx, shopID, delta); err != nil {
		return fmt.Errorf("adjust storage %s: %w", shopID, err)
	}
	return nil
}

func (p *Service) stillReady(ctx context.Context, photoID uuid.UUID) (bool, error) {
	photo, err := p.Media.GetPhoto(ctx, photoID)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("reload photo %s: %w", photoID, err)
	}
	return photo.Status == domain.PhotoReady, nil
}
