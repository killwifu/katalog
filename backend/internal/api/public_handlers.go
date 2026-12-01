package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"katalog/backend/internal/application/catalog"
	"katalog/backend/internal/application/storefront"
	"katalog/backend/internal/imagingmeta"
)

const (
	// visitorCookie — анонимный идентификатор покупателя для visitor_hash
	// (уникальные посетители, антифрод лидов). Имя знает и Next (/t).
	visitorCookie    = "kv"
	visitorCookieTTL = 365 * 24 * time.Hour
)

type publicShopResponse struct {
	ID          string            `json:"id"`
	Slug        string            `json:"slug"`
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Contacts    map[string]string `json:"contacts"`
	MsgTemplate string            `json:"msg_template"`
	// LogoURL — логотип витрины (Настройки · «Витрина»); пусто — инициалы.
	LogoURL string `json:"logo_url,omitempty"`
}

type publicAlbumResponse struct {
	ID string `json:"id"`
	// Slug — адрес альбома на витрине: /{shop}/{slug}.
	Slug     string  `json:"slug"`
	ParentID *string `json:"parent_id"`
	Title    string  `json:"title"`
	// Description отдаётся только на странице альбома: в сетке он не нужен,
	// а ответ витрины ISR кеширует целиком — незачем его раздувать.
	Description string            `json:"description,omitempty"`
	PhotoCount  int32             `json:"photo_count"`
	CoverUrls   map[string]string `json:"cover_urls,omitempty"`
	// Unlisted — альбом «по ссылке»: витрина ставит ему noindex, чтобы
	// он не попадал в поиск, раз продавец убрал его из списков.
	Unlisted bool `json:"unlisted,omitempty"`
	// CategorySlugs — категории альбома (только в сетке магазина и только
	// нескрытые): по ним главная витрины собирает блоки категорий.
	CategorySlugs []string `json:"category_slugs,omitempty"`
	// CategoryPos — место альбома в каждой из категорий (слаг → номер):
	// в этом порядке альбомы стоят в разделе категории на главной.
	CategoryPos map[string]int32 `json:"category_pos,omitempty"`
	// CreatedAt — только в сетке магазина: раздел «Альбомы» витрины
	// показывает их от новых к старым.
	CreatedAt *time.Time `json:"created_at,omitempty"`
	// HasPassword — альбом закрыт паролем: в сетке у него замок вместо
	// обложки (обложка выдала бы содержимое).
	HasPassword bool `json:"has_password,omitempty"`
	// UpdatedAt — только на странице альбома: «обновлён 27 сентября».
	UpdatedAt *time.Time `json:"updated_at,omitempty"`
	// Locked — содержимое не отдано: пароль не введён или пропуск истёк.
	// Витрина показывает форму ввода пароля.
	Locked bool `json:"locked,omitempty"`
}

type publicPhotoResponse struct {
	ID      string            `json:"id"`
	AlbumID string            `json:"album_id"`
	Caption string            `json:"caption"`
	Width   int32             `json:"width"`
	Height  int32             `json:"height"`
	Urls    map[string]string `json:"urls"`
}

func (a *API) mediaURLs(rev int32, shopID, photoID uuid.UUID) map[string]string {
	return imagingmeta.MediaURLs(a.Cfg.MediaBaseURL, rev, shopID, photoID)
}

// logoURL — адрес логотипа витрины (дериватив small); пусто, если его нет.
func (a *API) logoURL(s catalog.Shop) string {
	if !s.LogoID.Valid {
		return ""
	}
	return a.mediaURLs(0, s.ID, s.LogoID.UUID)["small"]
}

func (a *API) writeStorefrontProblem(w http.ResponseWriter, operation string, err error) {
	var unavailable *storefront.ShopUnavailable
	if errors.As(err, &unavailable) {
		writeJSON(w, http.StatusGone, map[string]any{
			"error":   "shop_unavailable",
			"message": unavailable.Error(),
			"shop":    map[string]any{"name": unavailable.Name, "contacts": unavailable.Contacts},
		})
		return
	}
	var lockout *storefront.Lockout
	if errors.As(err, &lockout) {
		w.Header().Set("Retry-After", strconv.Itoa(lockout.RetryAfter))
		writeJSON(w, http.StatusTooManyRequests, map[string]any{
			"error": "too_many_attempts", "message": lockout.Error(), "retry_after": lockout.RetryAfter,
		})
		return
	}
	a.writeProblem(w, operation, err)
}

func (a *API) handlePublicShop(w http.ResponseWriter, r *http.Request) {
	home, err := a.Storefront.GetHome(r.Context(), chi.URLParam(r, "slug"))
	if err != nil {
		a.writeStorefrontProblem(w, "show storefront", err)
		return
	}
	tabs := make([]publicTabResponse, 0, len(home.Tabs))
	for _, tab := range home.Tabs {
		tabs = append(tabs, publicTabResponse(tab))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"shop": publicShopResponse(home.Shop), "albums": publicAlbumResponses(home.Albums),
		"tabs": tabs, "sections": publicSectionResponses(home.Sections),
	})
}

func (a *API) handlePublicAlbum(w http.ResponseWriter, r *http.Request) {
	page, err := a.Storefront.GetAlbum(r.Context(), storefront.AlbumInput{
		ShopSlug: chi.URLParam(r, "slug"), AlbumKey: chi.URLParam(r, "albumID"),
		AlbumToken: r.Header.Get(albumTokenHeader),
		Page:       queryInt(r, "page", 1, 1, 1_000_000),
		PerPage:    queryInt(r, "per_page", storefront.DefaultPhotosPerPage, 1, storefront.MaxPhotosPerPage),
	})
	if err != nil {
		a.writeStorefrontProblem(w, "show public album", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"shop": publicShopResponse(page.Shop), "album": publicAlbumResponse(page.Album),
		"children": publicAlbumResponses(page.Children), "photos": publicPhotoResponses(page.Photos),
		"page": page.Page, "per_page": page.PerPage, "total": page.Total,
	})
}

func (a *API) handlePublicSearch(w http.ResponseWriter, r *http.Request) {
	result, err := a.Storefront.Search(r.Context(), chi.URLParam(r, "slug"), r.URL.Query().Get("q"))
	if err != nil {
		a.writeStorefrontProblem(w, "search storefront", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"query": result.Query, "photos": publicPhotoResponses(result.Photos)})
}

func publicAlbumResponses(views []storefront.AlbumView) []publicAlbumResponse {
	out := make([]publicAlbumResponse, 0, len(views))
	for _, view := range views {
		out = append(out, publicAlbumResponse(view))
	}
	return out
}

func publicPhotoResponses(views []storefront.PhotoView) []publicPhotoResponse {
	out := make([]publicPhotoResponse, 0, len(views))
	for _, view := range views {
		out = append(out, publicPhotoResponse(view))
	}
	return out
}

type leadClickRequest struct {
	ShopID  string `json:"shop_id"`
	PhotoID string `json:"photo_id,omitempty"`
	Channel string `json:"channel"`
}

func (a *API) handleLeadClick(w http.ResponseWriter, r *http.Request) {
	var req leadClickRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	var visitorID string
	if c, err := r.Cookie(visitorCookie); err == nil {
		visitorID = c.Value
	}
	newID, err := a.Storefront.RecordLead(r.Context(), storefront.LeadInput{
		ShopKey: req.ShopID, PhotoKey: req.PhotoID, Channel: req.Channel,
		VisitorID: visitorID, ClientIP: clientIP(r),
	})
	if newID != "" {
		http.SetCookie(w, &http.Cookie{
			Name: visitorCookie, Value: newID, Path: "/", MaxAge: int(visitorCookieTTL.Seconds()),
			HttpOnly: true, Secure: a.Cfg.CookieSecure, SameSite: http.SameSiteLaxMode,
		})
	}
	if err != nil {
		a.writeStorefrontProblem(w, "record public lead", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) handlePublicSitemap(w http.ResponseWriter, r *http.Request) {
	entries, err := a.Storefront.ListSitemap(r.Context())
	if err != nil {
		a.writeStorefrontProblem(w, "show sitemap", err)
		return
	}
	type entry struct {
		Slug      string    `json:"slug"`
		UpdatedAt time.Time `json:"updated_at"`
	}
	out := make([]entry, 0, len(entries))
	for _, e := range entries {
		out = append(out, entry(e))
	}
	writeJSON(w, http.StatusOK, map[string]any{"shops": out})
}

// queryInt парсит числовой query-параметр с дефолтом и границами.
func queryInt(r *http.Request, name string, def, minV, maxV int) int {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < minV {
		return def
	}
	if n > maxV {
		return maxV
	}
	return n
}

// handlePublicConfig — настройки фронтов, известные только в рантайме.
// Кабинет и витрина запрашивают его лишь при первой JS-ошибке, так что
// обычный просмотр витрины лишнего запроса не делает.
func (a *API) handlePublicConfig(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "public, max-age=300")
	writeJSON(w, http.StatusOK, map[string]string{"sentry_dsn": a.Cfg.SentryDSN})
}
