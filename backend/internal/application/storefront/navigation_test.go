package storefront

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
)

type sectionsFixture struct {
	Repository
	shop         Shop
	rows         []SectionAlbum
	first        map[uuid.UUID]uuid.UUID
	firstLookups int
}

func (f *sectionsFixture) ShopBySlug(context.Context, string) (Shop, error) {
	return f.shop, nil
}

func (f *sectionsFixture) SectionAlbums(context.Context, uuid.UUID, string) ([]SectionAlbum, error) {
	return f.rows, nil
}

func (f *sectionsFixture) FirstReadyPhotos(context.Context, uuid.UUID) (map[uuid.UUID]uuid.UUID, error) {
	f.firstLookups++
	return f.first, nil
}

func (f *sectionsFixture) ShopAlbums(context.Context, uuid.UUID) ([]Album, error) {
	return []Album{*f.rows[0].Album, *f.rows[1].Album, *f.rows[2].Album}, nil
}

func (*sectionsFixture) AlbumCategories(context.Context, uuid.UUID) ([]AlbumCategory, error) {
	return nil, nil
}

func (*sectionsFixture) Tabs(context.Context, uuid.UUID) ([]Tab, error) {
	return nil, nil
}

func (*sectionsFixture) TabIDsWithAlbums(context.Context, uuid.UUID) ([]uuid.UUID, error) {
	return nil, nil
}

func TestSectionAlbumCovers(t *testing.T) {
	for _, tc := range []struct {
		name string
		list func(Service, context.Context) ([]SectionView, error)
	}{
		{"home", func(s Service, ctx context.Context) ([]SectionView, error) {
			home, err := s.GetHome(ctx, "shop")
			return home.Sections, err
		}},
		{"tab", func(s Service, ctx context.Context) ([]SectionView, error) {
			return s.ListTab(ctx, "shop", "custom")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sectionID := uuid.New()
			chosenPhoto, firstPhoto, lockedPhoto := uuid.New(), uuid.New(), uuid.New()
			chosen := Album{ID: uuid.New(), CoverID: uuid.NullUUID{UUID: chosenPhoto, Valid: true}}
			fallback := Album{ID: uuid.New()}
			locked := Album{ID: uuid.New(), HasPassword: true, CoverID: uuid.NullUUID{UUID: lockedPhoto, Valid: true}}
			fixture := &sectionsFixture{
				shop: Shop{ID: uuid.New(), Active: true, MediaRev: 3},
				rows: []SectionAlbum{
					{SectionID: sectionID, Album: &chosen},
					{SectionID: sectionID, Album: &fallback},
					{SectionID: sectionID, Album: &locked},
					{SectionID: uuid.New(), Title: "Empty section"},
				},
				first: map[uuid.UUID]uuid.UUID{chosen.ID: uuid.New(), fallback.ID: firstPhoto, locked.ID: lockedPhoto},
			}
			sections, err := tc.list(Service{Repository: fixture, MediaBaseURL: "/media"}, t.Context())
			if err != nil {
				t.Fatal(err)
			}
			for i, photo := range []uuid.UUID{chosenPhoto, firstPhoto} {
				if url := sections[0].Albums[i].CoverUrls["small"]; !strings.HasSuffix(url, photo.String()+"/small.webp?v=3") {
					t.Errorf("album %d cover = %q, want photo %s and media revision 3", i, url, photo)
				}
			}
			if album := sections[0].Albums[2]; !album.HasPassword || album.CoverUrls != nil {
				t.Errorf("locked album = %+v, want password flag and no cover", album)
			}
			if len(sections) != 2 || len(sections[1].Albums) != 0 {
				t.Errorf("sections = %+v, want an empty second section", sections)
			}
			if fixture.firstLookups != 1 {
				t.Errorf("first photo lookups = %d, want one bulk lookup", fixture.firstLookups)
			}
		})
	}
}
