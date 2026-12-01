package imagingmeta

import "errors"

var (
	ErrObjectNotFound   = errors.New("object not found")
	ErrOriginalTooLarge = errors.New("original exceeds file size limit")
)

// Код причины отказа. Хранится у фотографии и переводится в кабинете:
// продавцу нужно понять, что чинить, а не читать английскую диагностику.
type FailCode string

const (
	FailUnsupportedFormat FailCode = "unsupported_format"
	FailCorrupt           FailCode = "corrupt"
	FailTooLarge          FailCode = "too_large"
	FailEmpty             FailCode = "empty"
)

// ValidationError — постоянная ошибка контента: ретраи бессмысленны,
// фото помечается failed. Reason — техническая диагностика для логов,
// Code — то, по чему кабинет выбирает объяснение продавцу.
type ValidationError struct {
	Code   FailCode
	Reason string
}

func (e *ValidationError) Error() string { return "imaging: " + e.Reason }

type Result struct {
	Width       int
	Height      int
	PHash       int64
	Derivatives map[int][]byte // size px -> webp bytes
}

// Watermark — текстовая подпись поверх деривативов. Накладывается при
// обработке, а не на лету: смена знака альбома перерисовывает его фото
// отдельной задачей (worker.HandleAlbumRewatermark).
//
// Только текст. Логотип-картинка — отдельная загрузка файла и хранение,
// заводить их ради одного тарифа рано.
type Watermark struct {
	Text    string
	Opacity float64 // 0..1; 0 или пусто — знака нет
	// Position — точки сетки 3×3 через запятую или «tile» — по всему кадру
	// (imagingmeta.WatermarkCells). Пусто — правый нижний угол.
	Position string
	// Color — цвет подписи #RRGGBB (макет 17: белый, чёрный, серый или
	// свой). Пусто — белый.
	Color string
}
