package catalog

// reservedSlugs — системные слова, запрещённые как slug магазина.
var reservedSlugs = map[string]struct{}{
	"admin": {}, "api": {}, "app": {}, "www": {}, "static": {}, "assets": {},
	"cdn": {}, "media": {}, "auth": {}, "login": {}, "signup": {}, "register": {},
	"about": {}, "help": {}, "support": {}, "blog": {}, "docs": {}, "status": {},
	"healthz": {}, "metrics": {}, "mail": {}, "billing": {}, "settings": {},
	"terms": {}, "privacy": {}, "abuse": {}, "root": {}, "system": {},
	"content-policy": {}, "legal": {},
	// Публичные страницы витрины: статический сегмент в Next перекрывает
	// /{slug}, поэтому магазин с таким адресом стал бы недоступен.
	"pricing": {}, "faq": {}, "updates": {}, "remove-bg": {},
}

// slugReservationDays — сколько освобождённый адрес держится за прежним
// владельцем. Столько же, сколько нельзя менять адрес повторно: к этому
// сроку разосланные ссылки в основном отживают своё.
const slugReservationDays = 180

// ValidateShopSlug возвращает машинный код и сообщение об ошибке; пустой код
// означает, что адрес годится. Зарезервированное слово — отдельный код:
// с общим invalid_slug кабинет говорил «Адрес: 3–63 символа, латиница»
// человеку, который ввёл совершенно правильный «app», и тот перебирал
// формат вместо того, чтобы придумать другое слово.
func ValidateShopSlug(slug string) (code, msg string) {
	if !ValidSlug(slug) {
		return "invalid_slug", "slug must be 3-63 chars: lowercase latin letters, digits, single hyphens"
	}
	if _, ok := reservedSlugs[slug]; ok {
		return "slug_reserved", "this slug is reserved for the service"
	}
	return "", ""
}
