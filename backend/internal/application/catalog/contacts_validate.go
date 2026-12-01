package catalog

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"katalog/backend/internal/imagingmeta"
)

// Полную ссылку продавец вставить может — у MAX это обычный сценарий, — но
// только на сам мессенджер. Иначе кнопка «VK» на витрине уводит куда угодно:
// своих ссылок в каталоге продавцу больше поставить негде, и поле контактов
// становится готовым каналом для фишинга под именем площадки.
var contactHosts = map[string][]string{
	"vk":  {"vk.me", "vk.com", "m.vk.com"},
	"max": {"max.ru", "m.max.ru"},
}

// Telegram: ник (можно с @) или ссылка t.me / telegram.me на ник либо на
// номер (t.me/+79991234567). Кабинет подсказывает «ссылка вида t.me/ник», и
// продавцы вставляют её целиком — раньше она сохранялась «ником», и кнопка
// на витрине вела на t.me/https%3A… Чужие ссылки отклоняем.
// Ник — как в макете 16 («Ошибка формата»): латиница, цифры и _,
// начинается с буквы, 4–32 символа.
var telegramContact = regexp.MustCompile(`^(?i:(?:https?://)?(?:www\.)?(?:t\.me|telegram\.me)/)?@?(?:[A-Za-z][A-Za-z0-9_]{3,31}|\+[0-9]{10,15})/?$`)

// Авито — только ссылка на профиль (/user/…) или магазин (/brands/…)
// продавца, https:// можно не писать (макет 16).
var avitoContact = regexp.MustCompile(`^(?i:(?:https?://)?(?:www\.|m\.)?avito\.ru/(?:user|brands)/)[A-Za-z0-9_.\-]+(?:[/?#][^\s]*)?$`)

// watermarkColor — цвет знака: #RRGGBB (белый, чёрный, серый или свой).
var watermarkColor = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)

// plainHandle — ник VK или MAX без ссылки.
var plainHandle = regexp.MustCompile(`^@?[A-Za-z0-9_.\-]{2,64}$`)

// maxContactValue — ник или ссылка; всё длиннее — мусор либо попытка
// раздуть публичную выдачу магазина.
const maxContactValue = 200

// maxWatermarkText — знак должен помещаться поперёк кадра; всё длиннее
// нечитаемо и только тормозит отрисовку.
const maxWatermarkText = 64

// validateSettings проверяет настройки магазина. Пока это только водяной
// знак — единственное поле settings, которое доезжает до обработки фото.
func validateSettings(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var settings struct {
		Watermark struct {
			Text     string  `json:"text"`
			Opacity  float64 `json:"opacity"`
			Position string  `json:"position"`
			Color    string  `json:"color"`
		} `json:"watermark"`
	}
	if err := json.Unmarshal(raw, &settings); err != nil {
		return "settings must be an object"
	}
	wm := settings.Watermark
	if len([]rune(wm.Text)) > maxWatermarkText {
		return fmt.Sprintf("watermark.text must be at most %d characters", maxWatermarkText)
	}
	if strings.ContainsAny(wm.Text, "\n\r") {
		return "watermark.text must be a single line"
	}
	if wm.Opacity < 0 || wm.Opacity > 1 {
		return "watermark.opacity must be between 0 and 1"
	}
	if wm.Color != "" && !watermarkColor.MatchString(wm.Color) {
		return "watermark.color must be #RRGGBB"
	}
	if !imagingmeta.ValidWatermarkPosition(wm.Position) {
		return "watermark.position must be \"tile\" or comma-separated distinct cells of " + strings.Join(imagingmeta.WatermarkPositions, ", ")
	}
	return ""
}

// validateContacts проверяет каналы связи магазина. Пустая строка в коде
// означает «всё в порядке». Пустое значение канала допустимо: так продавец
// его убирает.
func validateContacts(raw json.RawMessage) (code, msg string) {
	if len(raw) == 0 {
		return "", ""
	}
	var contacts map[string]string
	if err := json.Unmarshal(raw, &contacts); err != nil {
		return "invalid_contacts", "contacts must be an object of channel -> string"
	}
	for channel, value := range contacts {
		v := strings.TrimSpace(value)
		if v == "" {
			continue
		}
		if len(v) > maxContactValue {
			return "invalid_contacts", fmt.Sprintf("%s: value must be at most %d characters", channel, maxContactValue)
		}
		if strings.ContainsAny(v, "\n\r") {
			return "invalid_contacts", fmt.Sprintf("%s: value must be a single line", channel)
		}
		if channel == "telegram" {
			if !telegramContact.MatchString(v) {
				return "invalid_telegram", "telegram: username (4-32 latin letters, digits, _, starts with a letter) or a t.me link"
			}
			continue
		}
		if channel == "avito" {
			if !avitoContact.MatchString(v) {
				return "invalid_avito", "avito: link to avito.ru/user/… or avito.ru/brands/…"
			}
			continue
		}
		if channel == "whatsapp" {
			if m := validateWhatsApp(v); m != "" {
				return "invalid_whatsapp", m
			}
			continue
		}
		hosts, restricted := contactHosts[channel]
		if !restricted {
			continue
		}
		lower := strings.ToLower(v)
		if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
			// Обычный ник. «javascript:…» и прочие схемы раньше проходили
			// как ник и давали на витрине битую кнопку.
			if !plainHandle.MatchString(v) {
				return "invalid_contacts", fmt.Sprintf("%s: nickname of letters, digits, _ . - or a link", channel)
			}
			continue
		}
		u, err := url.Parse(v)
		if err != nil {
			return "invalid_contacts", fmt.Sprintf("%s: invalid link", channel)
		}
		host := strings.ToLower(u.Hostname())
		if !contains(hosts, host) {
			return "invalid_contacts", fmt.Sprintf("%s: link must point to %s", channel, strings.Join(hosts, ", "))
		}
	}
	return "", ""
}

// validateWhatsApp: ссылка строится как wa.me/<цифры>, и всё, что не цифра,
// витрина выбрасывает. Значит ник или адрес почты превращаются в ссылку
// вообще без получателя — покупатель жмёт «WhatsApp» и попадает в пустоту,
// а продавец об этом не узнаёт: у себя на телефоне ссылка откроется.
// Кабинет и так пишет «только цифры», но до сих пор ничто это не проверяло.
func validateWhatsApp(v string) string {
	digits := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, v)
	// 8 999… — привычная запись внутри России, но для wa.me это номер
	// в стране с кодом 8, которой не существует. Ловим отдельно: без
	// подсказки продавец не поймёт, что не так с «правильным» номером.
	if len(digits) == 11 && strings.HasPrefix(digits, "8") {
		return "whatsapp: use international format (7XXXXXXXXXX), not the Russian 8 prefix"
	}
	if len(digits) < 10 || len(digits) > 15 {
		return "whatsapp: must be a phone number in international format, digits only"
	}
	return ""
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
