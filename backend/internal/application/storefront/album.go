package storefront

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"katalog/backend/internal/application"
)

type AlbumInput struct {
	ShopSlug   string
	AlbumKey   string
	AlbumToken string
	Page       int
	PerPage    int
}

func (s *Service) GetAlbum(ctx context.Context, in AlbumInput) (AlbumPage, error) {
	shop, err := s.findShop(ctx, in.ShopSlug)
	if err != nil {
		return AlbumPage{}, err
	}
	var album Album
	if id, parseErr := uuid.Parse(in.AlbumKey); parseErr == nil {
		album, err = s.Repository.AlbumByID(ctx, shop.ID, id)
	} else {
		album, err = s.Repository.AlbumBySlug(ctx, shop.ID, in.AlbumKey)
	}
	if errors.Is(err, application.ErrNotFound) {
		return AlbumPage{}, notFound("album")
	}
	if err != nil {
		return AlbumPage{}, fmt.Errorf("load public album: %w", err)
	}

	lock, err := s.albumLock(ctx, shop.ID, album)
	if err != nil {
		return AlbumPage{}, fmt.Errorf("album lock: %w", err)
	}
	view := albumSummary(album)
	view.Unlisted = album.Unlisted
	view.HasPassword = lock.PasswordHash != nil
	if view.HasPassword && !s.albumUnlocked(ctx, in.AlbumToken, lock) {
		view.Locked = true
		return AlbumPage{Shop: s.shopView(shop), Album: view, Children: []AlbumView{},
			Photos: []PhotoView{}, Page: 1, PerPage: DefaultPhotosPerPage}, nil
	}

	photos, err := s.Repository.AlbumPhotos(ctx, album.ID, int32(in.PerPage), int32((in.Page-1)*in.PerPage))
	if err != nil {
		return AlbumPage{}, fmt.Errorf("list public photos: %w", err)
	}
	total, err := s.Repository.AlbumPhotoCount(ctx, album.ID)
	if err != nil {
		return AlbumPage{}, fmt.Errorf("count public photos: %w", err)
	}
	view.Description = album.Description
	view.UpdatedAt = album.UpdatedAt

	children, err := s.Repository.AlbumChildren(ctx, album.ID)
	if err != nil {
		return AlbumPage{}, fmt.Errorf("list child albums: %w", err)
	}
	outChildren := make([]AlbumView, 0, len(children))
	for _, child := range children {
		childView := albumSummary(child)
		childView.ParentID = nil
		cover := child.CoverID.UUID
		if !child.CoverID.Valid && !child.HasPassword {
			cover = s.firstReadyPhoto(ctx, child.ID)
		}
		if cover != uuid.Nil && !child.HasPassword {
			childView.CoverUrls = s.mediaURLs(shop.MediaRev, shop.ID, cover)
		}
		outChildren = append(outChildren, childView)
	}

	return AlbumPage{Shop: s.shopView(shop), Album: view, Children: outChildren,
		Photos: s.photoViews(photos, shop.MediaRev), Page: in.Page, PerPage: in.PerPage, Total: total}, nil
}

func (s *Service) firstReadyPhoto(ctx context.Context, albumID uuid.UUID) uuid.UUID {
	photos, err := s.Repository.AlbumPhotos(ctx, albumID, 1, 0)
	if err != nil || len(photos) == 0 {
		s.Log.Debug("no cover for child album", "album_id", albumID)
		return uuid.Nil
	}
	return photos[0].ID
}

type PhotoInput struct {
	ShopSlug   string
	AlbumKey   string
	PhotoKey   string
	AlbumToken string
}

func (s *Service) GetPhoto(ctx context.Context, in PhotoInput) (PhotoResult, error) {
	shop, err := s.findShop(ctx, in.ShopSlug)
	if err != nil {
		return PhotoResult{}, err
	}
	albumID, err := uuid.Parse(in.AlbumKey)
	if err != nil {
		return PhotoResult{}, notFound("photo")
	}
	photoID, err := uuid.Parse(in.PhotoKey)
	if err != nil {
		return PhotoResult{}, notFound("photo")
	}
	album, err := s.Repository.AlbumByID(ctx, shop.ID, albumID)
	if errors.Is(err, application.ErrNotFound) {
		return PhotoResult{}, notFound("photo")
	}
	if err != nil {
		return PhotoResult{}, fmt.Errorf("load public album: %w", err)
	}
	lock, err := s.albumLock(ctx, shop.ID, album)
	if err != nil {
		return PhotoResult{}, fmt.Errorf("album lock: %w", err)
	}
	out := PhotoResult{Private: lock.PasswordHash != nil}
	if out.Private && !s.albumUnlocked(ctx, in.AlbumToken, lock) {
		return out, notFound("photo")
	}

	photo, err := s.Repository.PublicPhoto(ctx, shop.ID, album.ID, photoID)
	if errors.Is(err, application.ErrNotFound) {
		return out, notFound("photo")
	}
	if err != nil {
		return out, fmt.Errorf("load public photo: %w", err)
	}
	out.Photo = s.photoView(photo, shop.MediaRev)
	return out, nil
}

// albumLock allows a parent's pass to open a child without its own password.
func (s *Service) albumLock(ctx context.Context, shopID uuid.UUID, album Album) (Album, error) {
	if album.PasswordHash != nil || !album.ParentID.Valid {
		return album, nil
	}
	parent, err := s.Repository.AlbumByID(ctx, shopID, album.ParentID.UUID)
	if errors.Is(err, application.ErrNotFound) {
		return album, nil
	}
	if err != nil {
		return Album{}, fmt.Errorf("load parent album: %w", err)
	}
	if parent.PasswordHash != nil {
		return parent, nil
	}
	return album, nil
}
