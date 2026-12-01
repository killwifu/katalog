package catalog

import (
	"encoding/json"
	"testing"
)

func TestValidateContacts(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		wantErr bool
	}{
		{"ники", `{"telegram":"shop","whatsapp":"79990000000","vk":"shop","max":"shop"}`, false},
		{"пустые значения — снятие канала", `{"telegram":"","vk":""}`, false},
		{"полная ссылка на свой хост", `{"max":"https://max.ru/shop"}`, false},
		{"vk.com тоже свой", `{"vk":"https://vk.com/shop"}`, false},

		{"чужой хост в vk", `{"vk":"https://evil.example/phish"}`, true},
		{"чужой хост в max", `{"max":"http://attacker.tld"}`, true},
		{"похожий, но чужой хост", `{"vk":"https://vk.me.evil.example/x"}`, true},
		{"слишком длинное значение", `{"telegram":"` + str(201) + `"}`, true},
		{"перенос строки", `{"telegram":"shop\nother"}`, true},
		{"не объект строк", `{"telegram":123}`, true},

		// Номер WhatsApp: витрина строит wa.me/<цифры>, поэтому всё, что
		// не превращается в номер, даёт ссылку без получателя.
		{"whatsapp ником", `{"whatsapp":"@myshop"}`, true},
		{"whatsapp почтой", `{"whatsapp":"shop@example.com"}`, true},
		{"whatsapp слишком короткий", `{"whatsapp":"12345"}`, true},
		{"whatsapp с российской восьмёркой", `{"whatsapp":"8 999 123-45-67"}`, true},
		{"whatsapp международный", `{"whatsapp":"79991234567"}`, false},
		{"whatsapp с разделителями", `{"whatsapp":"+7 999 123-45-67"}`, false},

		// Telegram: ник, @ник, ссылка t.me (её подсказывает кабинет) или
		// номер; чужие ссылки и мусор — отказ, иначе кнопка на витрине битая.
		{"telegram @ником", `{"telegram":"@demo_shop"}`, false},
		{"telegram ссылкой t.me", `{"telegram":"https://t.me/demo_shop"}`, false},
		{"telegram ссылкой без схемы", `{"telegram":"t.me/demo_shop/"}`, false},
		{"telegram по номеру", `{"telegram":"t.me/+79991234567"}`, false},
		{"telegram чужой ссылкой", `{"telegram":"https://evil.example"}`, true},
		{"telegram с пробелом", `{"telegram":"demo shop"}`, true},
		{"telegram слишком короткий", `{"telegram":"abc"}`, true},
		{"telegram ник с цифры", `{"telegram":"1shop"}`, true},
		{"telegram кириллицей", `{"telegram":"@сеулвеар"}`, true},

		// Авито (макет 16): только ссылка на профиль или магазин.
		{"avito магазин без схемы", `{"avito":"avito.ru/brands/seoulwear"}`, false},
		{"avito профиль со схемой", `{"avito":"https://www.avito.ru/user/abc123/profile"}`, false},
		{"avito ником", `{"avito":"seoulwear"}`, true},
		{"avito объявление", `{"avito":"avito.ru/moskva/odezhda/kurtka_123"}`, true},
		{"avito чужой хост", `{"avito":"https://avito.ru.evil.example/user/x"}`, true},

		{"max со схемой javascript", `{"max":"javascript:alert(1)"}`, true},
		{"vk ником с точкой", `{"vk":"id12345.shop"}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, msg := validateContacts(json.RawMessage(tt.raw))
			if (code != "") != tt.wantErr {
				t.Fatalf("validateContacts(%s) = %q (%q), wantErr %v", tt.raw, code, msg, tt.wantErr)
			}
		})
	}
}

func str(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = 'a'
	}
	return string(b)
}

func TestValidateSettings(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		wantErr bool
	}{
		{"знак с амперсандом", `{"watermark":{"enabled":true,"text":"Обувь & сумки","opacity":0.5}}`, false},
		{"пустые настройки", `{}`, false},
		{"без водяного знака", `{"msg_template":"привет"}`, false},

		{"слишком длинный знак", `{"watermark":{"text":"` + str(65) + `"}}`, true},
		{"перенос строки в знаке", `{"watermark":{"text":"верх\nниз"}}`, true},
		{"прозрачность больше единицы", `{"watermark":{"text":"x","opacity":5}}`, true},
		{"отрицательная прозрачность", `{"watermark":{"text":"x","opacity":-1}}`, true},
		{"положение из сетки", `{"watermark":{"text":"x","position":"tl"}}`, false},
		{"положение не задано", `{"watermark":{"text":"x","position":""}}`, false},
		{"положение вне сетки", `{"watermark":{"text":"x","position":"left"}}`, true},
		{"цвет знака", `{"watermark":{"color":"#1A1A1A"}}`, false},
		{"цвет знака не hex", `{"watermark":{"color":"red"}}`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := validateSettings(json.RawMessage(tt.raw))
			if (got != "") != tt.wantErr {
				t.Fatalf("validateSettings(%s) = %q, wantErr %v", tt.raw, got, tt.wantErr)
			}
		})
	}
}
