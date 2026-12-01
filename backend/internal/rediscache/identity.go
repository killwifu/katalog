package rediscache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"katalog/backend/internal/application"
	"katalog/backend/internal/application/identity"
	"katalog/backend/internal/auth"
)

type Identity struct {
	client   *redis.Client
	log      *slog.Logger
	sessions *auth.Sessions
	tokens   *auth.Tokens
}

func NewIdentity(client *redis.Client, log *slog.Logger, ttl time.Duration) *Identity {
	return &Identity{client: client, log: log, sessions: auth.NewSessions(client, ttl), tokens: auth.NewTokens(client)}
}

func (s *Identity) CreateSession(ctx context.Context, userID uuid.UUID) (string, error) {
	return s.sessions.Create(ctx, userID)
}

func (s *Identity) FindSession(ctx context.Context, token string) (uuid.UUID, error) {
	id, err := s.sessions.Get(ctx, token)
	if errors.Is(err, auth.ErrNoSession) {
		return uuid.Nil, identity.ErrNoSession
	}
	return id, err
}

func (s *Identity) DeleteSession(ctx context.Context, token string) error {
	return s.sessions.Delete(ctx, token)
}

func (s *Identity) DeleteUserSessions(ctx context.Context, userID uuid.UUID) error {
	return s.sessions.DeleteAllForUser(ctx, userID)
}

func (s *Identity) CreateToken(ctx context.Context, purpose string, userID uuid.UUID, ttl time.Duration) (string, error) {
	return s.tokens.Create(ctx, purpose, userID, ttl)
}

func (s *Identity) ConsumeToken(ctx context.Context, purpose, token string) (uuid.UUID, error) {
	id, err := s.tokens.Consume(ctx, purpose, token)
	if errors.Is(err, auth.ErrNoToken) {
		return uuid.Nil, identity.ErrNoToken
	}
	return id, err
}

func (s *Identity) TokenValid(ctx context.Context, purpose, token string) (bool, error) {
	return s.tokens.Valid(ctx, purpose, token)
}

func (s *Identity) RevokeTokens(ctx context.Context, purpose string, userID uuid.UUID) error {
	return s.tokens.RevokeAll(ctx, purpose, userID)
}

func loginFailKey(email string) string { return "loginfail:" + email }
func loginLockKey(email string) string { return "loginlock:" + email }

func (s *Identity) LoginLocked(ctx context.Context, email string) bool {
	n, _ := s.client.Exists(ctx, loginLockKey(email)).Result()
	return n > 0
}

func (s *Identity) RecordLoginFailure(ctx context.Context, email string, limit int64, ttl time.Duration) bool {
	n, err := s.client.Incr(ctx, loginFailKey(email)).Result()
	if err != nil {
		s.log.Error("login fail counter failed", "error", err)
		return false
	}
	if n == 1 {
		s.client.Expire(ctx, loginFailKey(email), ttl)
	}
	if n < limit {
		return false
	}
	s.client.Set(ctx, loginLockKey(email), 1, ttl)
	s.client.Del(ctx, loginFailKey(email))
	return true
}

func (s *Identity) ClearLoginFailures(ctx context.Context, email string) {
	s.client.Del(ctx, loginFailKey(email))
}

func (s *Identity) ClearLoginLock(ctx context.Context, email string) {
	s.client.Del(ctx, loginFailKey(email), loginLockKey(email))
}

func (s *Identity) AllowResend(ctx context.Context, key string, interval time.Duration) bool {
	ok, err := s.client.SetNX(ctx, "resend:"+key, 1, interval).Result()
	if err != nil {
		s.log.Error("resend limit failed", "error", err)
		return true
	}
	return ok
}

func emailChangeKey(token string) string { return "emchg:" + token }
func emailPendingKey(userID uuid.UUID) string {
	return "empending:" + userID.String()
}

func (s *Identity) PendingEmail(ctx context.Context, userID uuid.UUID) (string, error) {
	return s.client.Get(ctx, emailPendingKey(userID)).Result()
}

func (s *Identity) ClearPendingEmail(ctx context.Context, userID uuid.UUID) error {
	return s.client.Del(ctx, emailPendingKey(userID)).Err()
}

func (s *Identity) StoreEmailChange(ctx context.Context, token string, change identity.EmailChange, ttl time.Duration) error {
	pipe := s.client.TxPipeline()
	pipe.Set(ctx, emailChangeKey(token), change.UserID.String()+" "+change.Email+" "+change.Credential, ttl)
	pipe.Set(ctx, emailPendingKey(change.UserID), change.Email, ttl)
	_, err := pipe.Exec(ctx)
	return err
}

func (s *Identity) ConsumeEmailChange(ctx context.Context, token string) (identity.EmailChange, error) {
	raw, err := s.client.GetDel(ctx, emailChangeKey(token)).Result()
	if errors.Is(err, redis.Nil) {
		return identity.EmailChange{}, application.ErrNotFound
	}
	if err != nil {
		return identity.EmailChange{}, err
	}
	id, rest, _ := strings.Cut(raw, " ")
	email, credential, _ := strings.Cut(rest, " ")
	userID, err := uuid.Parse(id)
	if err != nil {
		return identity.EmailChange{}, fmt.Errorf("parse email change: %w", err)
	}
	return identity.EmailChange{UserID: userID, Email: email, Credential: credential}, nil
}

func (s *Identity) StoreOAuthState(ctx context.Context, token string, state identity.OAuthState, ttl time.Duration) error {
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return s.client.Set(ctx, "oauth:"+token, data, ttl).Err()
}

func (s *Identity) ConsumeOAuthState(ctx context.Context, token string) (identity.OAuthState, error) {
	raw, err := s.client.GetDel(ctx, "oauth:"+token).Bytes()
	if err != nil {
		return identity.OAuthState{}, application.ErrNotFound
	}
	var state identity.OAuthState
	if err := json.Unmarshal(raw, &state); err != nil {
		return identity.OAuthState{}, fmt.Errorf("decode oauth state: %w", err)
	}
	return state, nil
}

func (s *Identity) StoreOAuthSignup(ctx context.Context, token string, pending identity.PendingOAuthSignup, ttl time.Duration) error {
	data, err := json.Marshal(pending)
	if err != nil {
		return err
	}
	return s.client.Set(ctx, "oauth:signup:"+token, data, ttl).Err()
}

func (s *Identity) ConsumeOAuthSignup(ctx context.Context, token string) (identity.PendingOAuthSignup, bool, error) {
	raw, err := s.client.GetDel(ctx, "oauth:signup:"+token).Bytes()
	if errors.Is(err, redis.Nil) {
		return identity.PendingOAuthSignup{}, false, application.ErrNotFound
	}
	if err != nil {
		return identity.PendingOAuthSignup{}, false, err
	}
	var pending identity.PendingOAuthSignup
	if err := json.Unmarshal(raw, &pending); err != nil {
		return identity.PendingOAuthSignup{}, true, fmt.Errorf("decode oauth signup: %w", err)
	}
	return pending, true, nil
}
