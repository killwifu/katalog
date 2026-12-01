package storefront

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"katalog/backend/internal/application"
)

type albumFixture struct {
	Repository
	shop          Shop
	parent, child Album
	photo         Photo
}

func (f albumFixture) ShopBySlug(context.Context, string) (Shop, error) {
	return f.shop, nil
}

func (f albumFixture) AlbumByID(_ context.Context, shopID, id uuid.UUID) (Album, error) {
	if shopID == f.shop.ID {
		switch id {
		case f.parent.ID:
			return f.parent, nil
		case f.child.ID:
			return f.child, nil
		}
	}
	return Album{}, application.ErrNotFound
}

func (f albumFixture) PublicPhoto(_ context.Context, shopID, albumID, photoID uuid.UUID) (Photo, error) {
	if shopID == f.shop.ID && albumID == f.child.ID && photoID == f.photo.ID {
		return f.photo, nil
	}
	return Photo{}, application.ErrNotFound
}

type albumPasses struct {
	AlbumPassStore
	fingerprints map[string]string
}

func (f albumPasses) Fingerprint(_ context.Context, token string) (string, error) {
	return f.fingerprints[token], nil
}

func TestPhotoInheritsParentAlbumPassword(t *testing.T) {
	shopID := uuid.New()
	parentID := uuid.MustParse("7285d012-7057-4e79-98b3-5521aee11111")
	childID, photoID := uuid.New(), uuid.New()
	passwordHash := "abc"
	token := "0000000000000000000000000000000000000000000000000000000000000000"
	service := Service{
		Repository: albumFixture{
			shop:   Shop{ID: shopID, Active: true},
			parent: Album{ID: parentID, PasswordHash: &passwordHash},
			child:  Album{ID: childID, ParentID: uuid.NullUUID{UUID: parentID, Valid: true}},
			photo:  Photo{ID: photoID, AlbumID: childID, ShopID: shopID},
		},
		Passes: albumPasses{fingerprints: map[string]string{token: parentID.String() + ":ba7816bf8f01cfea"}},
	}
	input := PhotoInput{ShopSlug: "shop", AlbumKey: childID.String(), PhotoKey: photoID.String()}

	locked, err := service.GetPhoto(t.Context(), input)
	var problem *application.Problem
	if !errors.As(err, &problem) || problem.Kind != application.NotFound || !locked.Private || locked.Photo.ID != "" {
		t.Fatalf("GetPhoto without album token = %+v, %v", locked, err)
	}

	input.AlbumToken = token
	unlocked, err := service.GetPhoto(t.Context(), input)
	if err != nil || !unlocked.Private || unlocked.Photo.ID != photoID.String() {
		t.Fatalf("GetPhoto with parent album token = %+v, %v", unlocked, err)
	}
}
