package storage

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"katalog/backend/internal/imagingmeta"
)

func (c *Client) DownloadOriginal(ctx context.Context, shopID, photoID uuid.UUID) ([]byte, error) {
	data, err := c.Download(ctx, OrigKey(shopID, photoID))
	switch {
	case IsNotFound(err):
		err = errors.Join(imagingmeta.ErrObjectNotFound, err)
	}
	return data, err
}

func (c *Client) DeleteOriginal(ctx context.Context, shopID, photoID uuid.UUID) error {
	return c.Delete(ctx, OrigKey(shopID, photoID))
}

func (c *Client) DownloadDerivative(ctx context.Context, shopID, photoID uuid.UUID, size int) ([]byte, error) {
	return c.Download(ctx, DerivativeKey(shopID, photoID, size))
}

func (c *Client) UploadDerivative(ctx context.Context, shopID, photoID uuid.UUID, size int, data []byte) error {
	return c.Upload(ctx, DerivativeKey(shopID, photoID, size), data, "image/webp")
}

func (c *Client) PresignOriginal(ctx context.Context, shopID, photoID uuid.UUID, size int64, expiry time.Duration) (string, error) {
	return c.PresignPut(ctx, OrigKey(shopID, photoID), size, expiry)
}

func (c *Client) StatOriginal(ctx context.Context, shopID, photoID uuid.UUID) (int64, bool, error) {
	return c.StatSize(ctx, OrigKey(shopID, photoID))
}
