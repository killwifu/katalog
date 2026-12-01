package jobs

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"katalog/backend/internal/imagingmeta"
)

// logoMinSide — логотип меньше 200×200 в шапке витрины размыт (макет 17).
const logoMinSide = 200

// ShopLogo — логотип витрины тем же пайплайном, что фото: magic bytes,
// лимит разрешения до декодирования, EXIF применён и вычищен, WebP. Хранится
// один дериватив; оригинал после обработки удаляется. Неподходящий файл
// отмечается в Redis — кабинет опрашивает статус и показывает ошибку.
func (p *Service) ShopLogo(ctx context.Context, shopID, logoID uuid.UUID) error {
	shop, err := p.Media.GetShopByID(ctx, shopID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return fmt.Errorf("load logo shop: %w", err)
	}
	if err == nil && shop.LogoID.Valid && shop.LogoID.UUID == logoID {
		return nil
	}
	if errors.Is(err, ErrNotFound) || !shop.LogoUploadID.Valid || shop.LogoUploadID.UUID != logoID {
		return p.discardShopLogo(ctx, shopID, logoID)
	}

	fail := func(reason string) error {
		_ = p.LogoFailures.MarkLogoFailure(ctx, logoID, reason, 10*time.Minute)
		_ = p.Store.DeleteOriginal(ctx, shopID, logoID)
		return fmt.Errorf("logo rejected: %s: %w", reason, ErrPermanent)
	}
	data, err := p.Store.DownloadOriginal(ctx, shopID, logoID)
	if errors.Is(err, imagingmeta.ErrOriginalTooLarge) {
		return fail(imagingmeta.FailFileTooLarge)
	}
	if errors.Is(err, imagingmeta.ErrObjectNotFound) {
		return nil // повторная доставка: уже обработан и оригинал удалён
	}
	if err != nil {
		return fmt.Errorf("download logo: %w", err)
	}
	res, err := p.Images.ProcessWithWatermark(data, imagingmeta.Watermark{})
	var vErr *imagingmeta.ValidationError
	if errors.As(err, &vErr) {
		return fail(string(vErr.Code))
	}
	if err != nil {
		return fmt.Errorf("process logo: %w", err)
	}
	if res.Width < logoMinSide || res.Height < logoMinSide {
		return fail("too_small")
	}
	if err := p.Store.UploadDerivative(ctx, shopID, logoID, imagingmeta.LogoSize, res.Derivatives[imagingmeta.LogoSize]); err != nil {
		return fmt.Errorf("upload logo: %w", err)
	}
	shop, err = p.Media.GetShopByID(ctx, shopID)
	if errors.Is(err, ErrNotFound) {
		return p.discardShopLogo(ctx, shopID, logoID)
	}
	if err != nil {
		return fmt.Errorf("load shop: %w", err)
	}
	applied, err := p.Media.ApplyShopLogoUpload(ctx, shop.ID, logoID)
	if err != nil {
		return fmt.Errorf("set logo: %w", err)
	}
	if applied == 0 {
		current, err := p.Media.GetShopByID(ctx, shopID)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return fmt.Errorf("reload logo shop: %w", err)
		}
		if err == nil && current.LogoID.Valid && current.LogoID.UUID == logoID {
			return nil
		}
		return p.discardShopLogo(ctx, shopID, logoID)
	}
	if shop.LogoID.Valid && shop.LogoID.UUID != logoID {
		if err := p.Store.RemovePhoto(ctx, shop.ID, shop.LogoID.UUID, []int{imagingmeta.LogoSize}); err != nil {
			p.Log.Warn("remove previous logo", "shop_id", shop.ID, "error", err)
		}
	}
	if err := p.Store.DeleteOriginal(ctx, shopID, logoID); err != nil {
		p.Log.Warn("delete logo original", "shop_id", shop.ID, "error", err)
	}
	p.Revalidate.Shop(shop.Slug)
	return nil
}

// Старые задачи могли принять photo_id за logo_id: оригинал фото удалять нельзя.
func (p *Service) discardShopLogo(ctx context.Context, shopID, logoID uuid.UUID) error {
	err := p.Media.CheckPhotoForShop(ctx, shopID, logoID)
	if err == nil {
		return nil
	}
	if !errors.Is(err, ErrNotFound) {
		return fmt.Errorf("check stale logo target: %w", err)
	}
	return p.Store.RemovePhoto(ctx, shopID, logoID, []int{imagingmeta.LogoSize})
}
