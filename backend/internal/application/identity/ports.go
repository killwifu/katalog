// Package identity implements account, session and registration use cases.
package identity

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"katalog/backend/internal/notification"
)

var (
	ErrEmailTaken    = errors.New("email exists")
	ErrNoSession     = errors.New("session not found")
	ErrNoToken       = errors.New("token not found or already used")
	errConsentNeeded = errors.New("oauth signup requires consent")
	ErrIdentityTaken = errors.New("oauth identity belongs to another account")
)

type User struct {
	ID            uuid.UUID
	Email         *string
	Role          string
	EmailVerified bool
	PasswordHash  *string
	Phone         *string
}

type UserView struct {
	ID            uuid.UUID
	Email         *string
	Role          string
	EmailVerified bool
	HasPassword   bool
	Phone         *string
	PendingEmail  *string
	Identities    []ProviderIdentity
}

type ProviderIdentity struct {
	Provider string
	Label    *string
}

type AccountShop struct {
	ID   uuid.UUID
	Name string
	Slug string
}

type IdentityLinks interface {
	FindIdentity(ctx context.Context, provider, subject string) (uuid.UUID, error)
	AddIdentity(ctx context.Context, provider string, profile OAuthProfile, userID uuid.UUID) error
}

type Repository interface {
	IdentityLinks
	FindUser(ctx context.Context, id uuid.UUID) (User, error)
	FindUserByEmail(ctx context.Context, email string) (User, error)
	CreateUser(ctx context.Context, email, passwordHash string, receipt RegistrationReceipt, presentationPro bool) (User, error)
	ListIdentities(ctx context.Context, userID uuid.UUID) ([]ProviderIdentity, error)
	ListOwnerShops(ctx context.Context, userID uuid.UUID) ([]AccountShop, error)
	UpdatePhone(ctx context.Context, userID uuid.UUID, phone *string) error
	UpdatePassword(ctx context.Context, userID uuid.UUID, passwordHash string) error
	VerifyEmail(ctx context.Context, userID uuid.UUID) error
	UpdateEmail(ctx context.Context, userID uuid.UUID, email string, expectedPasswordHash *string) (bool, error)
	WithOwnerShops(ctx context.Context, userID uuid.UUID, change func(OwnerShops) error) error
	WithOAuthSignup(ctx context.Context, change func(OAuthSignup) error) error
}

type OwnerShops interface {
	FindUser(ctx context.Context, id uuid.UUID) (User, error)
	ListOwnerShops(ctx context.Context, userID uuid.UUID) ([]AccountShop, error)
	CountOwnerShops(ctx context.Context, userID uuid.UUID) (int64, error)
	CheckShopPayment(ctx context.Context, shopID uuid.UUID) error
	DeleteUser(ctx context.Context, userID uuid.UUID) error
}

type OAuthSignup interface {
	IdentityLinks
	FindUser(ctx context.Context, id uuid.UUID) (User, error)
	FindOAuthUserByEmail(ctx context.Context, email string) (User, error)
	CreateOAuthUser(ctx context.Context, email *string, receipt RegistrationReceipt, presentationPro bool) (User, error)
	VerifyUserDropPassword(ctx context.Context, userID uuid.UUID, receipt RegistrationReceipt) error
}

type Credentials interface {
	Hash(string) (string, error)
	Verify(password, hash string) (bool, error)
	VerifyDummy(password string)
	NewToken() (string, error)
}

type Sessions interface {
	CreateSession(context.Context, uuid.UUID) (string, error)
	FindSession(context.Context, string) (uuid.UUID, error)
	DeleteSession(context.Context, string) error
	DeleteUserSessions(context.Context, uuid.UUID) error
}

type Security interface {
	LoginLocked(ctx context.Context, email string) bool
	RecordLoginFailure(ctx context.Context, email string, limit int64, ttl time.Duration) bool
	ClearLoginFailures(ctx context.Context, email string)
	ClearLoginLock(ctx context.Context, email string)
	AllowResend(ctx context.Context, key string, interval time.Duration) bool
	CreateToken(ctx context.Context, purpose string, userID uuid.UUID, ttl time.Duration) (string, error)
	ConsumeToken(ctx context.Context, purpose, token string) (uuid.UUID, error)
	TokenValid(ctx context.Context, purpose, token string) (bool, error)
	RevokeTokens(ctx context.Context, purpose string, userID uuid.UUID) error
	PendingEmail(ctx context.Context, userID uuid.UUID) (string, error)
	ClearPendingEmail(ctx context.Context, userID uuid.UUID) error
	StoreEmailChange(ctx context.Context, token string, change EmailChange, ttl time.Duration) error
	ConsumeEmailChange(ctx context.Context, token string) (EmailChange, error)
	StoreOAuthState(ctx context.Context, token string, state OAuthState, ttl time.Duration) error
	ConsumeOAuthState(ctx context.Context, token string) (OAuthState, error)
	StoreOAuthSignup(ctx context.Context, token string, pending PendingOAuthSignup, ttl time.Duration) error
	ConsumeOAuthSignup(ctx context.Context, token string) (PendingOAuthSignup, bool, error)
}

type StorageCleanup interface {
	PurgeStorage(context.Context, uuid.UUID, []uuid.UUID) error
}

type Notifier interface {
	Shop(slug string)
}

type Service struct {
	Repository        Repository
	Credentials       Credentials
	Sessions          Sessions
	Security          Security
	OAuth             OAuthProvider
	Mail              notification.Sender
	Cleanup           StorageCleanup
	Notifier          Notifier
	RegistrationPrice func(plan string, year bool) int64
	SiteURL           string
	Log               *slog.Logger
}
