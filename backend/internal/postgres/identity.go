package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"katalog/backend/internal/application/identity"
	"katalog/backend/internal/db"
)

type Identity struct {
	identityQueries
	pool *pgxpool.Pool
}

type identityQueries struct{ q *db.Queries }

func NewIdentity(pool *pgxpool.Pool) *Identity {
	return &Identity{identityQueries{db.New(pool)}, pool}
}

func identityUser(row db.User) identity.User {
	return identity.User{
		ID: row.ID, Email: row.Email, Role: string(row.Role), EmailVerified: row.EmailVerifiedAt.Valid,
		PasswordHash: row.PasswordHash, Phone: row.Phone,
	}
}

func (s identityQueries) FindUser(ctx context.Context, id uuid.UUID) (identity.User, error) {
	row, err := s.q.GetUserByID(ctx, id)
	return identityUser(row), repoError(err)
}

func (s identityQueries) FindUserByEmail(ctx context.Context, email string) (identity.User, error) {
	row, err := s.q.GetUserByEmail(ctx, &email)
	return identityUser(row), repoError(err)
}

func (s identityQueries) FindOAuthUserByEmail(ctx context.Context, email string) (identity.User, error) {
	row, err := s.q.GetOAuthUserByEmail(ctx, &email)
	return identityUser(row), repoError(err)
}

func (s identityQueries) CreateUser(ctx context.Context, email, passwordHash string, receipt identity.RegistrationReceipt, presentationPro bool) (identity.User, error) {
	data, err := json.Marshal(receipt)
	if err != nil {
		return identity.User{}, fmt.Errorf("encode registration consents: %w", err)
	}
	row, err := s.q.CreateUser(ctx, db.CreateUserParams{Email: &email, PasswordHash: &passwordHash, RegistrationConsents: data, PresentationPro: presentationPro})
	return identityUser(row), identityEmailError(err)
}

func (s identityQueries) CreateOAuthUser(ctx context.Context, email *string, receipt identity.RegistrationReceipt, presentationPro bool) (identity.User, error) {
	data, err := json.Marshal(receipt)
	if err != nil {
		return identity.User{}, fmt.Errorf("encode registration consents: %w", err)
	}
	row, err := s.q.CreateOAuthUser(ctx, db.CreateOAuthUserParams{Email: email, RegistrationConsents: data, PresentationPro: presentationPro})
	return identityUser(row), err
}

func (s identityQueries) VerifyUserDropPassword(ctx context.Context, id uuid.UUID, receipt identity.RegistrationReceipt) error {
	data, err := json.Marshal(receipt)
	if err != nil {
		return fmt.Errorf("encode registration consents: %w", err)
	}
	return s.q.VerifyUserDropPassword(ctx, db.VerifyUserDropPasswordParams{ID: id, RegistrationConsents: data})
}

func (s identityQueries) FindIdentity(ctx context.Context, provider, subject string) (uuid.UUID, error) {
	id, err := s.q.GetUserIdentity(ctx, db.GetUserIdentityParams{Provider: provider, Subject: subject})
	return id, repoError(err)
}

func (s identityQueries) AddIdentity(ctx context.Context, provider string, profile identity.OAuthProfile, userID uuid.UUID) error {
	var label *string
	if profile.Label != "" {
		label = &profile.Label
	}
	return s.q.CreateUserIdentity(ctx, db.CreateUserIdentityParams{
		Provider: provider, Subject: profile.Subject, UserID: userID, Label: label,
	})
}

func (s identityQueries) ListIdentities(ctx context.Context, userID uuid.UUID) ([]identity.ProviderIdentity, error) {
	rows, err := s.q.ListUserIdentities(ctx, userID)
	return projectRows(rows, err, func(row db.ListUserIdentitiesRow) identity.ProviderIdentity {
		return identity.ProviderIdentity{Provider: row.Provider, Label: row.Label}
	})
}

func (s identityQueries) ListOwnerShops(ctx context.Context, userID uuid.UUID) ([]identity.AccountShop, error) {
	rows, err := s.q.ListShopsByOwner(ctx, userID)
	return projectRows(rows, err, func(row db.Shop) identity.AccountShop {
		return identity.AccountShop{ID: row.ID, Name: row.Name, Slug: row.Slug}
	})
}

func (s identityQueries) CountOwnerShops(ctx context.Context, userID uuid.UUID) (int64, error) {
	return s.q.CountShopsByOwner(ctx, userID)
}

func (s identityQueries) UpdatePhone(ctx context.Context, userID uuid.UUID, phone *string) error {
	return s.q.UpdateUserPhone(ctx, db.UpdateUserPhoneParams{ID: userID, Phone: phone})
}

func (s identityQueries) UpdatePassword(ctx context.Context, userID uuid.UUID, passwordHash string) error {
	return s.q.UpdateUserPassword(ctx, db.UpdateUserPasswordParams{ID: userID, PasswordHash: &passwordHash})
}

func (s identityQueries) VerifyEmail(ctx context.Context, userID uuid.UUID) error {
	return s.q.SetUserEmailVerified(ctx, userID)
}

func (s identityQueries) UpdateEmail(ctx context.Context, userID uuid.UUID, email string, expectedPasswordHash *string) (bool, error) {
	rows, err := s.q.UpdateUserEmail(ctx, db.UpdateUserEmailParams{
		ID: userID, Email: &email, ExpectedPasswordHash: expectedPasswordHash,
	})
	return rows > 0, identityEmailError(err)
}

func identityEmailError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return identity.ErrEmailTaken
	}
	return err
}

func (s identityQueries) CheckShopPayment(ctx context.Context, shopID uuid.UUID) error {
	return CheckBillingBeforeDeletion(ctx, s.q, shopID)
}

func (s identityQueries) DeleteUser(ctx context.Context, userID uuid.UUID) error {
	if err := s.q.DeleteUser(ctx, userID); err != nil {
		return fmt.Errorf("delete user: %w", err)
	}
	return nil
}

func (s *Identity) WithOwnerShops(ctx context.Context, userID uuid.UUID, change func(identity.OwnerShops) error) error {
	return s.withTx(ctx, "owner shops", func(q identityQueries) error {
		if err := q.q.LockShopForUpload(ctx, "shops:"+userID.String()); err != nil {
			return fmt.Errorf("lock owner shops: %w", err)
		}
		return change(q)
	})
}

func (s *Identity) WithOAuthSignup(ctx context.Context, change func(identity.OAuthSignup) error) error {
	return s.withTx(ctx, "OAuth signup", func(q identityQueries) error { return change(q) })
}

func (s *Identity) withTx(ctx context.Context, purpose string, change func(identityQueries) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin %s: %w", purpose, err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := change(identityQueries{s.q.WithTx(tx)}); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit %s: %w", purpose, err)
	}
	return nil
}
