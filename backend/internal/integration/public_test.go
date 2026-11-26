package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

type publicShopPage struct {
	Shop struct {
		ID          string          `json:"id"`
		Slug        string          `json:"slug"`
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Contacts    json.RawMessage `json:"contacts"`
		MsgTemplate string          `json:"msg_template"`
	} `json:"shop"`
	Albums []struct {
		ID         string            `json:"id"`
		Title      string            `json:"title"`
		PhotoCount int32             `json:"photo_count"`
		CoverUrls  map[string]string `json:"cover_urls"`
	} `json:"albums"`
}

type publicAlbumPage struct {
	Album struct {
		ID         string `json:"id"`
		Title      string `json:"title"`
		PhotoCount int32  `json:"photo_count"`
	} `json:"album"`
	Photos  []publicPhotoJSON `json:"photos"`
	Page    int               `json:"page"`
	PerPage int               `json:"per_page"`
	Total   int64             `json:"total"`
}

type publicPhotoJSON struct {
	ID      string            `json:"id"`
	AlbumID string            `json:"album_id"`
	Caption string            `json:"caption"`
	Urls    map[string]string `json:"urls"`
}

// setCaption обновляет подпись фото от имени владельца.
func setCaption(c *client, photoID, caption string) {
	c.t.Helper()
	c.mustJSON("PATCH", "/api/v1/photos/"+photoID,
		map[string]string{"caption": caption}, http.StatusOK, nil)
}

// TestPublicShopPage: шапка + альбомы; скрытые альбомы и приватные поля
// не отдаются; обложка подставляется из первого ready-фото.
func TestPublicShopPage(t *testing.T) {
	c := newClient(t)
	registerUser(c)
	shop := createShop(c)
	c.mustJSON("PATCH", "/api/v1/shops/"+shop.ID, map[string]any{
		"description":         "Лучшие кроссовки города",
		"contacts":            map[string]string{"telegram": "test_shop", "whatsapp": "79990000000"},
		"settings":            map[string]string{"msg_template": "Интересует: {caption}"},
		"contact_publication": contactApproval(c, shop.Slug),
	}, http.StatusOK, nil)

	visible := createAlbum(c, shop.ID)
	var hidden albumJSON
	c.mustJSON("POST", "/api/v1/shops/"+shop.ID+"/albums",
		map[string]any{"title": "Скрытый"}, http.StatusCreated, &hidden)
	c.mustJSON("PATCH", "/api/v1/shops/"+shop.ID+"/albums/"+hidden.ID,
		map[string]any{"status": "draft"}, http.StatusOK, nil)

	photoID := uploadPhoto(c, shop.ID, visible.ID, makeJPEG(t, 640, 480))
	waitPhotoStatus(c, shop.ID, visible.ID, photoID, "ready", 60*time.Second)

	status, raw := c.do("GET", "/api/v1/public/shops/"+shop.Slug, nil)
	if status != http.StatusOK {
		t.Fatalf("public shop: status %d: %s", status, raw)
	}

	// Форма ответа: приватные поля не должны утекать наружу.
	for _, forbidden := range []string{
		"email", "storage_used", "storage_max", "owner_id",
		"password_hash", "plan", "status", "phash", "orig_size", "source",
	} {
		if strings.Contains(string(raw), `"`+forbidden+`"`) {
			t.Errorf("public shop response leaks %q: %s", forbidden, raw)
		}
	}

	var page publicShopPage
	if err := json.Unmarshal(raw, &page); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if page.Shop.Slug != shop.Slug || page.Shop.Name != "Test Shop" {
		t.Errorf("shop header mismatch: %+v", page.Shop)
	}
	if page.Shop.MsgTemplate != "Интересует: {caption}" {
		t.Errorf("msg_template = %q", page.Shop.MsgTemplate)
	}
	if !strings.Contains(string(page.Shop.Contacts), "test_shop") {
		t.Errorf("contacts missing telegram: %s", page.Shop.Contacts)
	}
	if len(page.Albums) != 1 {
		t.Fatalf("want 1 visible album, got %d: %+v", len(page.Albums), page.Albums)
	}
	al := page.Albums[0]
	if al.ID != visible.ID || al.PhotoCount != 1 {
		t.Errorf("album mismatch: %+v", al)
	}
	// Обложка не назначалась — берётся первое ready-фото.
	wantCover := fmt.Sprintf("/media/%s/%s/small.webp", shop.ID, photoID)
	if al.CoverUrls["small"] != wantCover {
		t.Errorf("cover small = %q, want %q", al.CoverUrls["small"], wantCover)
	}

	// Скрытый альбом недоступен и напрямую.
	status, _ = c.do("GET", "/api/v1/public/shops/"+shop.Slug+"/albums/"+hidden.ID, nil)
	if status != http.StatusNotFound {
		t.Errorf("hidden album: status %d, want 404", status)
	}
	// Неизвестный slug — 404.
	status, _ = c.do("GET", "/api/v1/public/shops/no-such-shop-xyz", nil)
	if status != http.StatusNotFound {
		t.Errorf("unknown slug: status %d, want 404", status)
	}
}

// TestPublicAlbumPagination: только ready-фото, постраничная выдача.
func TestPublicAlbumPagination(t *testing.T) {
	c := newClient(t)
	registerUser(c)
	shop := createShop(c)
	album := createAlbum(c, shop.ID)

	var ids []string
	for range 3 {
		id := uploadPhoto(c, shop.ID, album.ID, makeJPEG(t, 320, 240))
		ids = append(ids, id)
	}
	for _, id := range ids {
		waitPhotoStatus(c, shop.ID, album.ID, id, "ready", 60*time.Second)
	}

	var page1 publicAlbumPage
	c.mustJSON("GET", "/api/v1/public/shops/"+shop.Slug+"/albums/"+album.ID+"?per_page=2", nil,
		http.StatusOK, &page1)
	if len(page1.Photos) != 2 || page1.Total != 3 || page1.Page != 1 {
		t.Fatalf("page1: %d photos, total %d, page %d", len(page1.Photos), page1.Total, page1.Page)
	}
	for _, p := range page1.Photos {
		if p.Urls["large"] == "" || !strings.Contains(p.Urls["large"], "large.webp") {
			t.Errorf("photo %s: bad urls %+v", p.ID, p.Urls)
		}
	}

	var page2 publicAlbumPage
	c.mustJSON("GET", "/api/v1/public/shops/"+shop.Slug+"/albums/"+album.ID+"?per_page=2&page=2", nil,
		http.StatusOK, &page2)
	if len(page2.Photos) != 1 || page2.Page != 2 {
		t.Fatalf("page2: %d photos, page %d", len(page2.Photos), page2.Page)
	}
	if page1.Photos[0].ID == page2.Photos[0].ID {
		t.Error("pagination returned duplicate photo")
	}
}

// TestPublicSearch: FTS по-русски (со стеммингом), латиница, trgm-fallback
// на опечатки; фото скрытых альбомов не находятся.
func TestPublicSearch(t *testing.T) {
	c := newClient(t)
	registerUser(c)
	shop := createShop(c)
	album := createAlbum(c, shop.ID)

	sneakers := uploadPhoto(c, shop.ID, album.ID, makeJPEG(t, 320, 240))
	tshirt := uploadPhoto(c, shop.ID, album.ID, makeJPEG(t, 320, 240))
	waitPhotoStatus(c, shop.ID, album.ID, sneakers, "ready", 60*time.Second)
	waitPhotoStatus(c, shop.ID, album.ID, tshirt, "ready", 60*time.Second)
	setCaption(c, sneakers, "Красные кроссовки Nike Air, арт. SN-42")
	setCaption(c, tshirt, "Синяя футболка Adidas, арт. TS-07")

	// Фото в скрытом альбоме не должно попадать в выдачу.
	var hidden albumJSON
	c.mustJSON("POST", "/api/v1/shops/"+shop.ID+"/albums",
		map[string]any{"title": "Архив"}, http.StatusCreated, &hidden)
	hiddenPhoto := uploadPhoto(c, shop.ID, hidden.ID, makeJPEG(t, 320, 240))
	waitPhotoStatus(c, shop.ID, hidden.ID, hiddenPhoto, "ready", 60*time.Second)
	setCaption(c, hiddenPhoto, "Кроссовки из архива")
	c.mustJSON("PATCH", "/api/v1/shops/"+shop.ID+"/albums/"+hidden.ID,
		map[string]any{"status": "draft"}, http.StatusOK, nil)

	search := func(q string) []publicPhotoJSON {
		t.Helper()
		var resp struct {
			Photos []publicPhotoJSON `json:"photos"`
		}
		c.mustJSON("GET", "/api/v1/public/shops/"+shop.Slug+"/search?q="+url.QueryEscape(q), nil,
			http.StatusOK, &resp)
		return resp.Photos
	}

	// FTS: точная словоформа и стемминг ("кроссовкам" -> кроссовк).
	for _, q := range []string{"кроссовки", "кроссовкам", "nike"} {
		got := search(q)
		if len(got) != 1 || got[0].ID != sneakers {
			t.Errorf("search %q: got %+v, want only sneakers %s", q, got, sneakers)
		}
	}

	// Опечатка: FTS промахнётся, trgm-fallback должен найти.
	got := search("красовки")
	if len(got) != 1 || got[0].ID != sneakers {
		t.Errorf("typo search: got %+v, want sneakers via trgm fallback", got)
	}

	// Ничего не найдено — пустой список, не ошибка.
	if got := search("несуществующийтовар"); len(got) != 0 {
		t.Errorf("empty search: got %+v", got)
	}

	// Пустой q — 400.
	status, _ := c.do("GET", "/api/v1/public/shops/"+shop.Slug+"/search?q=", nil)
	if status != http.StatusBadRequest {
		t.Errorf("empty q: status %d, want 400", status)
	}
}

// TestLeadClick: фиксация лида, visitor_hash стабилен для одного
// посетителя (cookie+IP), канал валидируется.
func TestLeadClick(t *testing.T) {
	c := newClient(t)
	registerUser(c)
	shop := createShop(c)
	album := createAlbum(c, shop.ID)
	photoID := uploadPhoto(c, shop.ID, album.ID, makeJPEG(t, 320, 240))
	waitPhotoStatus(c, shop.ID, album.ID, photoID, "ready", 60*time.Second)

	click := func(body map[string]any) int {
		t.Helper()
		status, _ := c.do("POST", "/api/v1/public/lead-click", body)
		return status
	}

	if s := click(map[string]any{"shop_id": shop.ID, "photo_id": photoID, "channel": "telegram"}); s != http.StatusNoContent {
		t.Fatalf("lead click: status %d, want 204", s)
	}
	// Cookie посетителя установлена и переиспользуется.
	srvURL, _ := url.Parse(env.srv.URL)
	var visitorCookie string
	for _, ck := range c.http.Jar.Cookies(srvURL) {
		if ck.Name == "kv" {
			visitorCookie = ck.Value
		}
	}
	if visitorCookie == "" {
		t.Fatal("visitor cookie kv not set")
	}
	if s := click(map[string]any{"shop_id": shop.ID, "channel": "whatsapp"}); s != http.StatusNoContent {
		t.Fatalf("second lead click: status %d", s)
	}

	var total, distinct int
	err := env.pool.QueryRow(t.Context(),
		"SELECT count(*), count(DISTINCT visitor_hash) FROM lead_clicks WHERE shop_id = $1",
		uuid.MustParse(shop.ID)).Scan(&total, &distinct)
	if err != nil {
		t.Fatalf("query lead_clicks: %v", err)
	}
	if total != 2 || distinct != 1 {
		t.Errorf("lead_clicks: total %d (want 2), distinct visitors %d (want 1)", total, distinct)
	}

	if s := click(map[string]any{"shop_id": shop.ID, "channel": "icq"}); s != http.StatusBadRequest {
		t.Errorf("invalid channel: status %d, want 400", s)
	}
	if s := click(map[string]any{"shop_id": uuid.NewString(), "channel": "vk"}); s != http.StatusNotFound {
		t.Errorf("unknown shop: status %d, want 404", s)
	}
}

// TestPublicSitemap: активные магазины присутствуют в выдаче.
func TestPublicSitemap(t *testing.T) {
	c := newClient(t)
	registerUser(c)
	shop := createShop(c)

	var resp struct {
		Shops []struct {
			Slug string `json:"slug"`
		} `json:"shops"`
	}
	c.mustJSON("GET", "/api/v1/public/sitemap", nil, http.StatusOK, &resp)
	found := false
	for _, s := range resp.Shops {
		if s.Slug == shop.Slug {
			found = true
		}
	}
	if !found {
		t.Errorf("sitemap does not contain %s", shop.Slug)
	}
}

// TestSettingsVisibility: из settings покупателю уходит только шаблон
// сообщения, если контакты опубликованы. «Когда отвечаете» убрано из кабинета (макет 16) и наружу не
// отдаётся; остальное содержимое settings не утекает.
func TestSettingsVisibility(t *testing.T) {
	c := newClient(t)
	registerUser(c)
	shop := createShop(c)
	makePaid(t, shop.ID)

	c.mustJSON("PATCH", "/api/v1/shops/"+shop.ID, map[string]any{
		"contacts":            map[string]string{"telegram": "test_shop"},
		"contact_publication": contactApproval(c, shop.Slug),
		"settings": map[string]any{
			"reply_time":   "Отвечаю с 10:00 до 22:00",
			"msg_template": "Интересует {caption}",
			"watermark":    map[string]any{"enabled": true, "text": "@secret"},
		},
	}, http.StatusOK, &struct{}{})

	var page struct {
		Shop map[string]any `json:"shop"`
	}
	c.mustJSON("GET", "/api/v1/public/shops/"+shop.Slug, nil, http.StatusOK, &page)

	if page.Shop["msg_template"] != "Интересует {caption}" {
		t.Errorf("шаблон сообщения не доехал: %v", page.Shop["msg_template"])
	}
	// Водяной знак — внутренняя настройка продавца, наружу ей нечего делать.
	for _, leaked := range []string{"watermark", "settings", "reply_time"} {
		if _, ok := page.Shop[leaked]; ok {
			t.Errorf("наружу утекло %q: %v", leaked, page.Shop)
		}
	}
}

// TestPublicAlbumChildren: подальбомы видны на странице родителя.
// Покупатель приходит по прямой ссылке на родительскую категорию, а
// вложенные альбомы показывались только на главной магазина — по ссылке
// он попадал на пустую страницу.
func TestPublicAlbumChildren(t *testing.T) {
	c := newClient(t)
	registerUser(c)
	shop := createShop(c)

	var parent albumJSON
	c.mustJSON("POST", "/api/v1/shops/"+shop.ID+"/albums",
		map[string]any{"title": "Обувь"}, http.StatusCreated, &parent)
	var child albumJSON
	c.mustJSON("POST", "/api/v1/shops/"+shop.ID+"/albums",
		map[string]any{"title": "Кроссовки", "parent_id": parent.ID}, http.StatusCreated, &child)
	// Фото в подальбоме обязательно: пустые альбомы витрина не показывает,
	// и без него проверка «дети отдаются» прошла бы вхолостую.
	uploadReadyPhoto(t, c, shop.ID, child.ID, makeJPEG(t, 320, 240))

	var page struct {
		Children []albumJSON `json:"children"`
		Photos   []photoJSON `json:"photos"`
	}
	c.mustJSON("GET", "/api/v1/public/shops/"+shop.Slug+"/albums/"+parent.ID,
		nil, http.StatusOK, &page)
	if len(page.Children) != 1 || page.Children[0].ID != child.ID {
		t.Fatalf("подальбом не отдан: %+v", page.Children)
	}

	// У обычного альбома детей нет — поле пустое, а не отсутствует.
	c.mustJSON("GET", "/api/v1/public/shops/"+shop.Slug+"/albums/"+child.ID,
		nil, http.StatusOK, &page)
	if len(page.Children) != 0 {
		t.Fatalf("у листового альбома нашлись дети: %+v", page.Children)
	}
}

// TestUnlistedAlbumNotIndexed: альбом «по ссылке» помечен для витрины как
// не подлежащий индексации. Продавец убрал его из списков — значит и в
// поисковой выдаче ему не место, иначе «по ссылке» перестаёт что-либо
// значить: достаточно, чтобы ссылку однажды опубликовали.
func TestUnlistedAlbumNotIndexed(t *testing.T) {
	ctx := context.Background()
	c := newClient(t)
	registerUser(c)
	shop := createShop(c)
	album := createAlbum(c, shop.ID)

	var page struct {
		Album struct {
			Unlisted bool `json:"unlisted"`
		} `json:"album"`
	}
	c.mustJSON("GET", "/api/v1/public/shops/"+shop.Slug+"/albums/"+album.ID, nil, http.StatusOK, &page)
	if page.Album.Unlisted {
		t.Fatal("обычный альбом помечен как «по ссылке»")
	}

	if _, err := env.pool.Exec(ctx,
		`UPDATE albums SET status = 'unlisted' WHERE id = $1`, album.ID); err != nil {
		t.Fatalf("set unlisted: %v", err)
	}
	c.mustJSON("GET", "/api/v1/public/shops/"+shop.Slug+"/albums/"+album.ID, nil, http.StatusOK, &page)
	if !page.Album.Unlisted {
		t.Fatal("альбом «по ссылке» не помечен — витрина не поставит noindex")
	}
}

// TestPublicSearchQueryLengthInRunes: лимит длины запроса — в символах.
// По len() русский запрос обрывался на 50 символах вместо обещанных 100,
// а витрина, обрезающая ровно по 100 символам, получала на такой запрос
// 400 и отдавала покупателю страницу ошибки вместо результатов.
func TestPublicSearchQueryLengthInRunes(t *testing.T) {
	c := newClient(t)
	registerUser(c)
	shop := createShop(c)

	// 72 символа, 135 байт — обычная фраза, которую покупатель наберёт руками.
	long := "женские зимние ботинки на натуральном меху чёрные размер тридцать девять"
	status, raw := c.do("GET",
		"/api/v1/public/shops/"+shop.Slug+"/search?q="+url.QueryEscape(long), nil)
	if status != http.StatusOK {
		t.Fatalf("русский запрос из %d символов: status %d, want 200; body: %s",
			len([]rune(long)), status, raw)
	}

	// Ровно 100 символов проходит, 101 — нет: граница считается одинаково
	// для любого алфавита.
	c.mustJSON("GET", "/api/v1/public/shops/"+shop.Slug+"/search?q="+
		url.QueryEscape(strings.Repeat("я", 100)), nil, http.StatusOK, nil)
	status, raw = c.do("GET", "/api/v1/public/shops/"+shop.Slug+"/search?q="+
		url.QueryEscape(strings.Repeat("я", 101)), nil)
	if status != http.StatusBadRequest {
		t.Fatalf("запрос из 101 символа принят: status %d, want 400; body: %s", status, raw)
	}
}

// TestEmptyAlbumsHiddenFromStorefront: альбом без фотографий покупателю
// не показывается — тап по нему упирается в «здесь пока нет фото».
// Родитель, чьи фотографии лежат в подальбомах, при этом остаётся видимым:
// иначе с витрины исчезает целая ветка каталога.
func TestEmptyAlbumsHiddenFromStorefront(t *testing.T) {
	c := newClient(t)
	registerUser(c)
	shop := createShop(c)

	full := createAlbum(c, shop.ID)
	empty := createAlbum(c, shop.ID)
	parent := createAlbum(c, shop.ID)      // своих фото нет, но есть подальбом с фото
	emptyParent := createAlbum(c, shop.ID) // и он, и подальбом пусты

	child := createChildAlbum(t, c, shop.ID, parent.ID)
	emptyChild := createChildAlbum(t, c, shop.ID, emptyParent.ID)

	p1 := uploadPhoto(c, shop.ID, full.ID, makeJPEG(t, 320, 240))
	p2 := uploadPhoto(c, shop.ID, child.ID, makeJPEG(t, 320, 241))
	waitPhotoStatus(c, shop.ID, full.ID, p1, "ready", 60*time.Second)
	waitPhotoStatus(c, shop.ID, child.ID, p2, "ready", 60*time.Second)

	var page struct {
		Albums []struct {
			ID string `json:"id"`
		} `json:"albums"`
	}
	c.mustJSON("GET", "/api/v1/public/shops/"+shop.Slug, nil, http.StatusOK, &page)
	shown := map[string]bool{}
	for _, a := range page.Albums {
		shown[a.ID] = true
	}

	for _, want := range []struct {
		id   string
		name string
	}{{full.ID, "альбом с фото"}, {parent.ID, "родитель с непустым подальбомом"}, {child.ID, "непустой подальбом"}} {
		if !shown[want.id] {
			t.Errorf("%s пропал с витрины", want.name)
		}
	}
	for _, gone := range []struct {
		id   string
		name string
	}{{empty.ID, "пустой альбом"}, {emptyParent.ID, "пустой родитель"}, {emptyChild.ID, "пустой подальбом"}} {
		if shown[gone.id] {
			t.Errorf("%s показан покупателю", gone.name)
		}
	}

	// В кабинете продавец по-прежнему видит все шесть: скрытие — только
	// на витрине, ничего не удаляется и не меняется.
	var own []struct {
		ID string `json:"id"`
	}
	c.mustJSON("GET", "/api/v1/shops/"+shop.ID+"/albums", nil, http.StatusOK, &own)
	if len(own) != 6 {
		t.Fatalf("в кабинете альбомов %d, want 6", len(own))
	}
}

// createChildAlbum — альбом второго уровня внутри родителя.
func createChildAlbum(t *testing.T, c *client, shopID, parentID string) albumJSON {
	t.Helper()
	var a albumJSON
	c.mustJSON("POST", "/api/v1/shops/"+shopID+"/albums",
		map[string]any{"title": "Подальбом", "parent_id": parentID}, http.StatusCreated, &a)
	return a
}
