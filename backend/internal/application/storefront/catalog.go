package storefront

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/google/uuid"

	"katalog/backend/internal/application"
	"katalog/backend/internal/imagingmeta"
	"katalog/backend/internal/notification"
)

const (
	DefaultPhotosPerPage = 60
	MaxPhotosPerPage     = 100
	searchLimit          = 50
)

type Service struct {
	Repository     Repository
	Passes         AlbumPassStore
	VerifyPassword func(password, hash string) (bool, error)
	Notify         notification.Sender
	AdminEmail     string
	MediaBaseURL   string
	SiteURL        string
	ConsentText    string
	Log            *slog.Logger
}

type ShopUnavailable struct {
	Name     string
	Contacts map[string]string
}

func (e *ShopUnavailable) Error() string { return "shop is temporarily unavailable" }

func notFound(resource string) *application.Problem {
	return &application.Problem{Kind: application.NotFound, Code: "not_found", Message: resource + " not found"}
}

func invalid(code, message string) *application.Problem {
	return &application.Problem{Kind: application.Invalid, Code: code, Message: message}
}

func (s *Service) findShop(ctx context.Context, slug string) (Shop, error) {
	shop, err := s.Repository.ShopBySlug(ctx, slug)
	if errors.Is(err, application.ErrNotFound) || (err == nil && !shop.Active) {
		return Shop{}, notFound("shop")
	}
	if err != nil {
		return Shop{}, fmt.Errorf("load public shop: %w", err)
	}
	if shop.Suspended {
		return Shop{}, &ShopUnavailable{Name: shop.Name, Contacts: s.contacts(shop)}
	}
	return shop, nil
}

func (s *Service) GetHome(ctx context.Context, slug string) (HomeView, error) {
	shop, err := s.findShop(ctx, slug)
	if err != nil {
		return HomeView{}, err
	}
	albums, err := s.Repository.ShopAlbums(ctx, shop.ID)
	if err != nil {
		return HomeView{}, fmt.Errorf("list public albums: %w", err)
	}
	firstPhotos, err := s.Repository.FirstReadyPhotos(ctx, shop.ID)
	if err != nil {
		return HomeView{}, fmt.Errorf("list first photos: %w", err)
	}
	categories, err := s.Repository.AlbumCategories(ctx, shop.ID)
	if err != nil {
		return HomeView{}, fmt.Errorf("list album category slugs: %w", err)
	}
	slugsOf := make(map[uuid.UUID][]string, len(categories))
	slugPos := make(map[uuid.UUID]map[string]int32, len(categories))
	for _, row := range categories {
		slugsOf[row.AlbumID] = append(slugsOf[row.AlbumID], row.Slug)
		if slugPos[row.AlbumID] == nil {
			slugPos[row.AlbumID] = map[string]int32{}
		}
		slugPos[row.AlbumID][row.Slug] = row.Position
	}
	out := make([]AlbumView, 0, len(albums))
	for _, album := range albums {
		view := albumSummary(album)
		view.CategorySlugs = slugsOf[album.ID]
		view.CategoryPos = slugPos[album.ID]
		view.CreatedAt = album.CreatedAt
		view.CoverUrls = s.albumCover(shop, album, firstPhotos)
		out = append(out, view)
	}

	tabs, err := s.Repository.Tabs(ctx, shop.ID)
	if err != nil {
		return HomeView{}, fmt.Errorf("list tabs: %w", err)
	}
	filled, err := s.Repository.TabIDsWithAlbums(ctx, shop.ID)
	if err != nil {
		return HomeView{}, fmt.Errorf("list filled tabs: %w", err)
	}
	hasAlbums := make(map[uuid.UUID]bool, len(filled))
	for _, id := range filled {
		hasAlbums[id] = true
	}
	navTabs := make([]TabView, 0, len(tabs))
	for _, tab := range tabs {
		navTabs = append(navTabs, TabView{
			Title: tab.Title,
			Slug:  tab.Slug,
			Empty: !tab.System && !hasAlbums[tab.ID],
		})
	}
	sections, err := s.sections(ctx, shop, "home", firstPhotos)
	if err != nil {
		return HomeView{}, fmt.Errorf("list home sections: %w", err)
	}
	return HomeView{Shop: s.shopView(shop), Albums: out, Tabs: navTabs, Sections: sections}, nil
}

func (s *Service) Search(ctx context.Context, slug, query string) (SearchResult, error) {
	shop, err := s.findShop(ctx, slug)
	if err != nil {
		return SearchResult{}, err
	}
	q := strings.TrimSpace(query)
	if q == "" || len([]rune(q)) > 100 {
		return SearchResult{}, invalid("invalid_query", "q must be 1-100 characters")
	}

	rows, err := s.Repository.SearchFTS(ctx, shop.ID, q, searchLimit)
	if err != nil {
		return SearchResult{}, fmt.Errorf("search photos fts: %w", err)
	}
	if len(rows) == 0 {
		rows, err = s.Repository.SearchTrigram(ctx, shop.ID, q, searchLimit)
		if err != nil {
			return SearchResult{}, fmt.Errorf("search photos trgm: %w", err)
		}
	}

	return SearchResult{Query: q, Photos: s.photoViews(rows, shop.MediaRev)}, nil
}

func (s *Service) ListSitemap(ctx context.Context) ([]SitemapEntry, error) {
	entries, err := s.Repository.Sitemap(ctx)
	if err != nil {
		return nil, fmt.Errorf("list shop slugs: %w", err)
	}
	return entries, nil
}

func (s *Service) shopView(shop Shop) ShopView {
	contacts := s.contacts(shop)
	var settings struct {
		MsgTemplate string `json:"msg_template"`
	}
	if len(contacts) > 0 {
		_ = json.Unmarshal(shop.Settings, &settings)
	}
	view := ShopView{
		ID: shop.ID.String(), Slug: shop.Slug, Name: shop.Name, Description: shop.Description,
		Contacts: contacts, MsgTemplate: settings.MsgTemplate,
	}
	if shop.LogoID.Valid {
		view.LogoURL = s.mediaURLs(0, shop.ID, shop.LogoID.UUID)["small"]
	}
	return view
}

func (s *Service) mediaURLs(rev int32, shopID, photoID uuid.UUID) map[string]string {
	return imagingmeta.MediaURLs(s.MediaBaseURL, rev, shopID, photoID)
}

func (s *Service) photoView(p Photo, rev int32) PhotoView {
	return PhotoView{ID: p.ID.String(), AlbumID: p.AlbumID.String(), Caption: p.Caption,
		Width: p.Width, Height: p.Height, Urls: s.mediaURLs(rev, p.ShopID, p.ID)}
}

func (s *Service) photoViews(photos []Photo, rev int32) []PhotoView {
	out := make([]PhotoView, 0, len(photos))
	for _, photo := range photos {
		out = append(out, s.photoView(photo, rev))
	}
	return out
}

func (s *Service) albumCover(shop Shop, album Album, firstPhotos map[uuid.UUID]uuid.UUID) map[string]string {
	if album.HasPassword {
		return nil
	}
	cover := album.CoverID.UUID
	if !album.CoverID.Valid {
		cover = firstPhotos[album.ID]
	}
	if cover == uuid.Nil {
		return nil
	}
	return s.mediaURLs(shop.MediaRev, shop.ID, cover)
}

func albumSummary(album Album) AlbumView {
	view := AlbumView{
		ID: album.ID.String(), Slug: album.Slug, Title: album.Title,
		PhotoCount: album.PhotoCount, HasPassword: album.HasPassword,
	}
	if album.ParentID.Valid {
		parentID := album.ParentID.UUID.String()
		view.ParentID = &parentID
	}
	return view
}
