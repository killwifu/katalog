package api

import (
	"context"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"katalog/backend/internal/application/catalog"
)

type ctxKey int

const (
	ctxUserID ctxKey = iota
	ctxShop
)

func userID(r *http.Request) uuid.UUID {
	id, _ := r.Context().Value(ctxUserID).(uuid.UUID)
	return id
}

func shopFromCtx(r *http.Request) catalog.Shop {
	shop, _ := r.Context().Value(ctxShop).(catalog.Shop)
	return shop
}

// requireAuth достаёт сессию из httpOnly cookie и кладёт userID в контекст.
func (a *API) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(sessionCookie)
		if err != nil {
			apiError(w, http.StatusUnauthorized, "unauthorized", "authentication required")
			return
		}
		uid, err := a.Identity.Authenticate(r.Context(), cookie.Value)
		if err != nil {
			a.writeProblem(w, "session lookup", err)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxUserID, uid)))
	})
}

// requireShop проверяет владение магазином из URL (тенант-изоляция):
// чужой или несуществующий магазин — всегда 404.
func (a *API) requireShop(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		shopID, err := uuid.Parse(chi.URLParam(r, "shopID"))
		if err != nil {
			apiError(w, http.StatusNotFound, "not_found", "shop not found")
			return
		}
		shop, err := a.Shops.Owned(r.Context(), shopID, userID(r))
		if err != nil {
			a.writeProblem(w, "load shop", err)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxShop, shop)))
	})
}

// requireAdmin — доступ только для users.role=admin. Не-админам всегда 404,
// чтобы не раскрывать существование админ-зоны.
func (a *API) requireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := a.Identity.RequireAdmin(r.Context(), userID(r)); err != nil {
			a.writeProblem(w, "load user for admin check", err)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// rateLimit — фиксированное окно в Redis: limit запросов в минуту с одного IP.
func (a *API) rateLimit(name string, limit int64) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n, err := a.RateLimits.Increment(r.Context(), name, clientIP(r), time.Now())
			if err != nil {
				// Redis недоступен — пропускаем, а не блокируем весь auth.
				a.Log.Error("rate limit incr failed", "error", err)
				next.ServeHTTP(w, r)
				return
			}
			if n > limit {
				apiError(w, http.StatusTooManyRequests, "rate_limited", "too many requests, slow down")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
