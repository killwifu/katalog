package catalog

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/google/uuid"

	"katalog/backend/internal/imagingmeta"
)

type DeletedPhoto struct {
	Photo
	AlbumTitle string
	Bytes      int64
}

type DeletedAlbum struct {
	Album
	Photos        int64
	Bytes         int64
	FallbackCover *uuid.UUID
}

type TrashUsage struct {
	Photos int64
	Bytes  int64
}

type PurgedPhoto struct {
	ID    uuid.UUID
	Bytes int64
}

type TrashRepository interface {
	ListDeletedPhotos(ctx context.Context, shopID uuid.UUID, limit, offset int32) ([]DeletedPhoto, error)
	CountDeletedPhotos(context.Context, uuid.UUID) (int64, error)
	TrashUsage(context.Context, uuid.UUID) (TrashUsage, error)
	ListDeletedAlbums(context.Context, uuid.UUID) ([]DeletedAlbum, error)
	FirstReadyDeletedAlbumPhoto(context.Context, uuid.UUID) (uuid.UUID, error)
	RestorePhoto(ctx context.Context, shopID, photoID uuid.UUID) (Photo, error)
	RecountAlbumPhotos(context.Context, uuid.UUID) error
	PurgePhoto(ctx context.Context, shopID, photoID uuid.UUID) (PurgedPhoto, error)
	GetDeletedAlbum(ctx context.Context, shopID, albumID uuid.UUID) (Album, error)
	RestoreAlbumTree(ctx context.Context, shopID uuid.UUID, album Album) error
	GetAlbum(ctx context.Context, shopID, albumID uuid.UUID) (Album, error)
	ListAlbumTreePhotos(context.Context, uuid.UUID) ([]PurgedPhoto, error)
	PurgeAlbum(ctx context.Context, shopID, albumID uuid.UUID) error
	PurgeShopTrash(context.Context, uuid.UUID) ([]PurgedPhoto, error)
	PurgeDeletedAlbums(context.Context, uuid.UUID) error
	AddShopStorage(ctx context.Context, shopID uuid.UUID, delta int64) error
}

type Trash struct {
	Repository TrashRepository
	Store      PhotoStore
	Notifier   Notifier
	Log        *slog.Logger
}

const TrashPerPage = 60

type TrashList struct {
	Photos []DeletedPhoto
	Albums []DeletedAlbum
	Total  int64
	Usage  TrashUsage
}

func (s *Trash) List(ctx context.Context, shopID uuid.UUID, page int) (TrashList, error) {
	out := TrashList{}
	var err error
	out.Photos, err = s.Repository.ListDeletedPhotos(ctx, shopID, TrashPerPage, int32((page-1)*TrashPerPage))
	if err != nil {
		return TrashList{}, err
	}
	out.Total, err = s.Repository.CountDeletedPhotos(ctx, shopID)
	if err != nil {
		return TrashList{}, fmt.Errorf("count trash: %w", err)
	}
	out.Usage, err = s.Repository.TrashUsage(ctx, shopID)
	if err != nil {
		return TrashList{}, fmt.Errorf("trash usage: %w", err)
	}
	if page != 1 {
		return out, nil
	}
	out.Albums, err = s.Repository.ListDeletedAlbums(ctx, shopID)
	if err != nil {
		return TrashList{}, fmt.Errorf("list deleted albums: %w", err)
	}
	for i, album := range out.Albums {
		if !album.CoverPhotoID.Valid {
			if first, err := s.Repository.FirstReadyDeletedAlbumPhoto(ctx, album.ID); err == nil {
				out.Albums[i].FallbackCover = &first
			}
		}
	}
	return out, nil
}

func (s *Trash) RestorePhoto(ctx context.Context, shop ShopRef, photoID uuid.UUID) (Photo, error) {
	photo, err := s.Repository.RestorePhoto(ctx, shop.ID, photoID)
	if err != nil {
		return Photo{}, notFound("photo not found in trash")
	}
	if err := s.Repository.RecountAlbumPhotos(ctx, photo.AlbumID); err != nil {
		s.Log.Error("restore: recount album photos failed", "error", err)
	}
	s.Notifier.Shop(shop.Slug)
	return photo, nil
}

func (s *Trash) PurgePhoto(ctx context.Context, shopID, photoID uuid.UUID) error {
	photo, err := s.Repository.PurgePhoto(ctx, shopID, photoID)
	if err != nil {
		return notFound("photo not found in trash")
	}
	s.release(ctx, shopID, []PurgedPhoto{photo})
	return nil
}

func (s *Trash) GetAlbum(ctx context.Context, shopID, albumID uuid.UUID) (Album, error) {
	album, err := s.Repository.GetDeletedAlbum(ctx, shopID, albumID)
	if err != nil {
		return Album{}, notFound("album not found in trash")
	}
	return album, nil
}

func (s *Trash) RestoreAlbum(ctx context.Context, shop ShopRef, album Album) (Album, error) {
	if err := s.Repository.RestoreAlbumTree(ctx, shop.ID, album); err != nil {
		return Album{}, err
	}
	s.Notifier.Shop(shop.Slug)
	out, err := s.Repository.GetAlbum(ctx, shop.ID, album.ID)
	if err != nil {
		return Album{}, fmt.Errorf("load restored album: %w", err)
	}
	return out, nil
}

func (s *Trash) PurgeAlbum(ctx context.Context, shopID, albumID uuid.UUID) error {
	photos, err := s.Repository.ListAlbumTreePhotos(ctx, albumID)
	if err != nil {
		return fmt.Errorf("list album photos: %w", err)
	}
	if err := s.Repository.PurgeAlbum(ctx, shopID, albumID); err != nil {
		return err
	}
	s.release(ctx, shopID, photos)
	return nil
}

func (s *Trash) Empty(ctx context.Context, shopID uuid.UUID) error {
	photos, err := s.Repository.PurgeShopTrash(ctx, shopID)
	if err != nil {
		return err
	}
	s.release(ctx, shopID, photos)
	if err := s.Repository.PurgeDeletedAlbums(ctx, shopID); err != nil {
		s.Log.Error("empty trash: purge albums failed", "error", err)
	}
	return nil
}

func (s *Trash) release(ctx context.Context, shopID uuid.UUID, photos []PurgedPhoto) {
	if len(photos) == 0 {
		return
	}
	var bytes int64
	for _, photo := range photos {
		bytes += photo.Bytes
	}
	// Release metered bytes even if an object later needs orphan cleanup.
	if err := s.Repository.AddShopStorage(ctx, shopID, -bytes); err != nil {
		s.Log.Error("purge: release storage failed", "error", err)
	}
	for _, photo := range photos {
		if err := s.Store.RemovePhoto(ctx, shopID, photo.ID, imagingmeta.DerivativeSizes()); err != nil {
			s.Log.Error("purge: remove s3 objects failed", "error", err, "photo", photo.ID)
		}
	}
}
