package api

import (
	"archive/zip"
	"bytes"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// «Скачать все фото» со страницы альбома (макет 13 · меню «Ещё»).
//
// Продавцу отдаются его же оригиналы — те файлы, что он загрузил. Это не
// нарушает правило «покупателю только деривативы»: эндпоинт приватный,
// за сессией и проверкой владения альбомом.
//
// Архив собирается на лету и без сжатия: фотографии уже сжаты, а держать
// альбом в памяти или на диске незачем.

// handleAlbumDownload: с ?check=1 отвечает, сколько фото и байт попадёт в
// архив (кабинет показывает «Готовим архив» и ловит отказ до начала
// скачивания); без него — отдаёт сам zip.
func (a *API) handleAlbumDownload(w http.ResponseWriter, r *http.Request) {
	album, ok := a.albumFromURL(w, r)
	if !ok {
		return
	}
	shop := shopFromCtx(r)

	plan, err := a.Photos.PlanDownload(r.Context(), shop.ID, album.ID, r.URL.Query().Get("ids"))
	if err != nil {
		a.writeProblem(w, "download album", err)
		return
	}
	if r.URL.Query().Get("check") != "" {
		writeJSON(w, http.StatusOK, map[string]any{"photos": len(plan.Photos), "bytes": plan.Bytes})
		return
	}

	name := archiveName(album.Title)
	// Одно выбранное фото уходит файлом, без архива (макет 13: «Одно
	// выбранное фото скачивается сразу файлом»).
	if len(plan.Photos) == 1 && plan.Selected {
		data, err := a.Photos.DownloadOriginal(r.Context(), plan.Photos[0])
		if err != nil {
			a.internalError(w, "download original", err)
			return
		}
		ext := originalExt(data)
		w.Header().Set("Content-Type", http.DetectContentType(data))
		w.Header().Set("Content-Disposition",
			fmt.Sprintf(`attachment; filename="photo%s"; filename*=UTF-8''%s`, ext, url.PathEscape(name+ext)))
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(data)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	// filename* — для кириллицы в названии альбома; простой filename —
	// запасной вариант для клиентов, которые его не понимают.
	w.Header().Set("Content-Disposition",
		fmt.Sprintf(`attachment; filename="album.zip"; filename*=UTF-8''%s`, url.PathEscape(name+".zip")))
	w.Header().Set("Cache-Control", "no-store")

	zw := zip.NewWriter(w)
	defer func() { _ = zw.Close() }()
	width := len(fmt.Sprint(len(plan.Photos)))
	for i, p := range plan.Photos {
		data, err := a.Photos.DownloadOriginal(r.Context(), p)
		if err != nil {
			// Заголовки уже ушли — оборвать ответ нельзя сообщением. Пропускаем
			// файл и пишем в лог: архив без одного снимка лучше обрыва на сотом.
			a.Log.Error("download: read original failed", "photo_id", p.ID, "error", err)
			continue
		}
		header := &zip.FileHeader{
			Name:   fmt.Sprintf("%0*d%s", width, i+1, originalExt(data)),
			Method: zip.Store,
		}
		// Без даты архиватор показывает 1980 год — ставим день загрузки.
		if p.CreatedAt != nil {
			header.Modified = *p.CreatedAt
		}
		fw, err := zw.CreateHeader(header)
		if err != nil {
			a.Log.Error("download: zip entry failed", "error", err)
			return
		}
		if _, err := fw.Write(data); err != nil {
			// Продавец закрыл вкладку или отменил скачивание.
			return
		}
	}
}

// originalExt — расширение по сигнатуре файла: имя оригинала сервер не
// хранит (ключ в S3 — id фотографии).
func originalExt(data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte{0xFF, 0xD8, 0xFF}):
		return ".jpg"
	case bytes.HasPrefix(data, []byte{0x89, 'P', 'N', 'G'}):
		return ".png"
	case len(data) > 12 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return ".webp"
	case len(data) > 12 && string(data[4:8]) == "ftyp":
		return ".heic"
	}
	return ".bin"
}

// archiveName — название альбома, пригодное для имени файла.
func archiveName(title string) string {
	name := strings.Map(func(r rune) rune {
		if strings.ContainsRune(`/\:*?"<>|`, r) || r < 0x20 {
			return '-'
		}
		return r
	}, strings.TrimSpace(title))
	if name == "" {
		return "album"
	}
	return name
}
