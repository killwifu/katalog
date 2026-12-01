package imagingmeta

import (
	"fmt"
	"strconv"

	"github.com/google/uuid"
)

// MediaURLs returns the derivative URLs for a photo. Bumping the media revision
// gives regenerated derivatives new URLs for the immutable CDN cache.
func MediaURLs(base string, rev int32, shopID, photoID uuid.UUID) map[string]string {
	if base == "" {
		base = "/media"
	}
	var version string
	if rev > 0 {
		version = "?v=" + strconv.FormatInt(int64(rev), 10)
	}
	urls := make(map[string]string, len(Derivatives))
	for _, d := range Derivatives {
		urls[d.Name] = fmt.Sprintf("%s/%s/%s/%s.webp%s", base, shopID, photoID, d.Name, version)
	}
	return urls
}
