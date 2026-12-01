package api

import (
	"errors"
	"net/http"

	"katalog/backend/internal/application"
)

func (a *API) writeProblem(w http.ResponseWriter, operation string, err error) {
	var problem *application.Problem
	if errors.As(err, &problem) {
		status := map[application.Kind]int{
			application.Invalid:         http.StatusBadRequest,
			application.NotFound:        http.StatusNotFound,
			application.Forbidden:       http.StatusForbidden,
			application.Unauthorized:    http.StatusUnauthorized,
			application.Conflict:        http.StatusConflict,
			application.Gone:            http.StatusGone,
			application.Unavailable:     http.StatusServiceUnavailable,
			application.BadGateway:      http.StatusBadGateway,
			application.TooManyRequests: http.StatusTooManyRequests,
		}[problem.Kind]
		if status != 0 {
			apiError(w, status, problem.Code, problem.Message)
			return
		}
	}
	a.internalError(w, operation, err)
}
