package storefront

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"katalog/backend/internal/application"
	"katalog/backend/internal/domain"
)

const (
	albumUnlockTTL   = 12 * time.Hour
	albumFailMax     = 5
	albumFailLockout = 15 * time.Minute
)

type UnlockChallenge struct {
	shopID uuid.UUID
	album  Album
}

type AlbumPass struct {
	Token     string
	ExpiresIn int
}

type Lockout struct {
	RetryAfter int
}

func (e *Lockout) Error() string { return "too many wrong passwords, try later" }

// PrepareUnlock resolves the album before the transport reads the password.
func (s *Service) PrepareUnlock(ctx context.Context, shopSlug, albumKey string) (UnlockChallenge, error) {
	shop, err := s.findShop(ctx, shopSlug)
	if err != nil {
		return UnlockChallenge{}, err
	}
	albumID, err := uuid.Parse(albumKey)
	if err != nil {
		return UnlockChallenge{}, notFound("album")
	}
	album, err := s.Repository.AlbumByID(ctx, shop.ID, albumID)
	if errors.Is(err, application.ErrNotFound) {
		return UnlockChallenge{}, notFound("album")
	}
	if err != nil {
		return UnlockChallenge{}, fmt.Errorf("load public album: %w", err)
	}
	return UnlockChallenge{shopID: shop.ID, album: album}, nil
}

func (s *Service) Unlock(ctx context.Context, challenge UnlockChallenge, password, ip string) (AlbumPass, error) {
	lock, err := s.albumLock(ctx, challenge.shopID, challenge.album)
	if err != nil {
		return AlbumPass{}, fmt.Errorf("album lock: %w", err)
	}
	if lock.PasswordHash == nil {
		return AlbumPass{}, invalid("not_protected", "album has no password")
	}
	if s.Passes.FailureCount(ctx, lock.ID, ip) >= albumFailMax {
		return AlbumPass{}, s.lockout(ctx, lock.ID, ip)
	}
	match := false
	if password != "" && len([]rune(password)) <= domain.MaxAlbumPassword {
		match, err = s.VerifyPassword(password, *lock.PasswordHash)
		if err != nil {
			return AlbumPass{}, fmt.Errorf("verify album password: %w", err)
		}
	}
	if !match {
		if s.Passes.RecordFailure(ctx, lock.ID, ip, albumFailLockout) >= albumFailMax {
			return AlbumPass{}, s.lockout(ctx, lock.ID, ip)
		}
		return AlbumPass{}, &application.Problem{Kind: application.Forbidden, Code: "wrong_password", Message: "wrong password"}
	}

	s.Passes.ClearFailures(ctx, lock.ID, ip)
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return AlbumPass{}, fmt.Errorf("album token: %w", err)
	}
	token := hex.EncodeToString(raw)
	if err := s.Passes.Save(ctx, token, albumPassFingerprint(lock), albumUnlockTTL); err != nil {
		return AlbumPass{}, fmt.Errorf("store album token: %w", err)
	}
	return AlbumPass{Token: token, ExpiresIn: int(albumUnlockTTL.Seconds())}, nil
}

func (s *Service) lockout(ctx context.Context, albumID uuid.UUID, ip string) *Lockout {
	ttl, err := s.Passes.FailureTTL(ctx, albumID, ip)
	if err != nil || ttl <= 0 {
		ttl = albumFailLockout
	}
	return &Lockout{RetryAfter: int(ttl.Seconds())}
}

func (s *Service) albumUnlocked(ctx context.Context, token string, album Album) bool {
	if len(token) != 64 {
		return false
	}
	got, err := s.Passes.Fingerprint(ctx, token)
	return err == nil && got == albumPassFingerprint(album)
}

// A password change invalidates passes issued for the previous password.
func albumPassFingerprint(album Album) string {
	sum := sha256.Sum256([]byte(*album.PasswordHash))
	return album.ID.String() + ":" + hex.EncodeToString(sum[:8])
}
