package identity

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"katalog/backend/internal/application"
)

var phonePattern = regexp.MustCompile(`^\+?[0-9 ()\-]{10,24}$`)

func (s *Service) UpdateMe(ctx context.Context, userID uuid.UUID, rawPhone *string) (UserView, error) {
	if rawPhone != nil {
		phone := strings.TrimSpace(*rawPhone)
		digits := 0
		for _, c := range phone {
			if c >= '0' && c <= '9' {
				digits++
			}
		}
		if phone != "" && (!phonePattern.MatchString(phone) || digits < 10 || digits > 15) {
			return UserView{}, &application.Problem{Kind: application.Invalid, Code: "invalid_phone", Message: "phone must be 10-15 digits"}
		}
		var value *string
		if phone != "" {
			value = &phone
		}
		if err := s.Repository.UpdatePhone(ctx, userID, value); err != nil {
			return UserView{}, fmt.Errorf("update phone: %w", err)
		}
	}
	return s.Me(ctx, userID)
}

// DeleteAccount removes the shops under their billing locks before scheduling storage cleanup.
func (s *Service) DeleteAccount(ctx context.Context, userID uuid.UUID, password string) error {
	user, err := s.Repository.FindUser(ctx, userID)
	if err != nil {
		return fmt.Errorf("load user: %w", err)
	}
	if err := s.passwordMatches(user, password); err != nil {
		return err
	}
	var shops []AccountShop
	err = s.Repository.WithOwnerShops(ctx, user.ID, func(tx OwnerShops) error {
		var err error
		shops, err = tx.ListOwnerShops(ctx, user.ID)
		if err != nil {
			return fmt.Errorf("list shops: %w", err)
		}
		for _, shop := range shops {
			if err := tx.CheckShopPayment(ctx, shop.ID); err != nil {
				return err
			}
		}
		return tx.DeleteUser(ctx, user.ID)
	})
	if err != nil {
		return err
	}
	for _, shop := range shops {
		if err := s.Cleanup.PurgeStorage(ctx, shop.ID, nil); err != nil {
			s.Log.Error("purge: enqueue failed", "shop_id", shop.ID, "error", err)
		}
		s.Notifier.Shop(shop.Slug)
	}
	if err := s.Sessions.DeleteUserSessions(ctx, user.ID); err != nil {
		s.Log.Error("delete account: revoke sessions", "user_id", user.ID, "error", err)
	}
	return nil
}

// CancelRegistration is only available while the email is unverified and the
// account owns no shop.
func (s *Service) CancelRegistration(ctx context.Context, userID uuid.UUID) error {
	err := s.Repository.WithOwnerShops(ctx, userID, func(tx OwnerShops) error {
		user, err := tx.FindUser(ctx, userID)
		if err != nil {
			return fmt.Errorf("load user: %w", err)
		}
		shops, err := tx.CountOwnerShops(ctx, user.ID)
		if err != nil {
			return fmt.Errorf("count shops: %w", err)
		}
		if user.EmailVerified || shops > 0 {
			return &application.Problem{Kind: application.Conflict, Code: "already_verified", Message: "account is already confirmed"}
		}
		return tx.DeleteUser(ctx, user.ID)
	})
	if err != nil {
		return err
	}
	if err := s.Sessions.DeleteUserSessions(ctx, userID); err != nil {
		s.Log.Error("cancel registration: revoke sessions failed", "error", err)
	}
	_ = s.Security.RevokeTokens(ctx, tokenPurposeVerify, userID)
	return nil
}

func (s *Service) ChangePassword(ctx context.Context, userID uuid.UUID, current, next string) (string, error) {
	if err := validNewPassword(next); err != nil {
		return "", err
	}
	user, err := s.Repository.FindUser(ctx, userID)
	if err != nil {
		return "", fmt.Errorf("load user: %w", err)
	}
	// OAuth accounts may set their first password without an existing one.
	if user.PasswordHash != nil {
		if err := s.passwordMatches(user, current); err != nil {
			return "", err
		}
	}
	if err := s.updatePassword(ctx, user.ID, next, "change password"); err != nil {
		return "", err
	}
	return s.createSession(ctx, user.ID)
}

func (s *Service) passwordMatches(user User, password string) error {
	wrongPassword := &application.Problem{Kind: application.Invalid, Code: "wrong_password", Message: "password is wrong"}
	if user.PasswordHash == nil || utf8.RuneCountInString(password) > maxAccountPassword {
		return wrongPassword
	}
	ok, err := s.Credentials.Verify(password, *user.PasswordHash)
	if err != nil {
		return fmt.Errorf("verify password: %w", err)
	}
	if !ok {
		return wrongPassword
	}
	return nil
}

func (s *Service) updatePassword(ctx context.Context, userID uuid.UUID, password, operation string) error {
	hash, err := s.Credentials.Hash(password)
	if err != nil {
		return fmt.Errorf("hash password: %w", err)
	}
	if err := s.Repository.UpdatePassword(ctx, userID, hash); err != nil {
		return fmt.Errorf("update password: %w", err)
	}
	if err := s.Security.ClearPendingEmail(ctx, userID); err != nil {
		s.Log.Error("clear pending email change", "user_id", userID, "error", err)
	}
	if err := s.Sessions.DeleteUserSessions(ctx, userID); err != nil {
		s.Log.Error(operation+": revoke sessions failed", "user_id", userID, "error", err)
	}
	if err := s.Security.RevokeTokens(ctx, tokenPurposeReset, userID); err != nil {
		s.Log.Error(operation+": revoke reset tokens failed", "user_id", userID, "error", err)
	}
	return nil
}
