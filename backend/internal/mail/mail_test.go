package mail

import (
	"strings"
	"testing"

	"katalog/backend/internal/notification"
)

func TestBuildRFC822Multipart(t *testing.T) {
	raw := string(buildRFC822(`"ВУАД" <noreply@vuad.example>`, notification.Message{To: "a@b.ru", Subject: "Тема", Text: "t", HTML: "<p>h</p>"}))
	for _, want := range []string{"multipart/alternative", "text/plain; charset=utf-8", "text/html; charset=utf-8", "--" + mimeBoundary + "--"} {
		if !strings.Contains(raw, want) {
			t.Errorf("нет %q в письме:\n%s", want, raw)
		}
	}
	if strings.Contains(string(buildRFC822("x", notification.Message{Text: "t"})), "multipart") {
		t.Error("письмо без HTML должно остаться text/plain")
	}
}
