package storefront

import "time"

type ShopView struct {
	ID          string
	Slug        string
	Name        string
	Description string
	Contacts    map[string]string
	MsgTemplate string
	LogoURL     string
}

type AlbumView struct {
	ID            string
	Slug          string
	ParentID      *string
	Title         string
	Description   string
	PhotoCount    int32
	CoverUrls     map[string]string
	Unlisted      bool
	CategorySlugs []string
	CategoryPos   map[string]int32
	CreatedAt     *time.Time
	HasPassword   bool
	UpdatedAt     *time.Time
	Locked        bool
}

type PhotoView struct {
	ID      string
	AlbumID string
	Caption string
	Width   int32
	Height  int32
	Urls    map[string]string
}

type TabView struct {
	Title string
	Slug  string
	Empty bool
}

type SectionView struct {
	Title  string
	Albums []AlbumView
}

type CategoryView struct {
	ParentSlug *string
	Title      string
	Slug       string
	AlbumCount int64
	OnHome     bool
}

type HomeView struct {
	Shop     ShopView
	Albums   []AlbumView
	Tabs     []TabView
	Sections []SectionView
}

type AlbumPage struct {
	Shop     ShopView
	Album    AlbumView
	Children []AlbumView
	Photos   []PhotoView
	Page     int
	PerPage  int
	Total    int64
}

type SearchResult struct {
	Query  string
	Photos []PhotoView
}

type PhotoResult struct {
	Photo   PhotoView
	Private bool
}

type SitemapEntry struct {
	Slug      string
	UpdatedAt time.Time
}
