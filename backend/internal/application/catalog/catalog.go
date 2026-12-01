// Package catalog implements management of a seller's catalog.
package catalog

import (
	"regexp"

	"github.com/google/uuid"

	"katalog/backend/internal/application"
)

var slugPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9]|-[a-z0-9]){2,62}$`)

func ValidSlug(slug string) bool { return slugPattern.MatchString(slug) }

type ShopRef struct {
	ID   uuid.UUID
	Slug string
}

type Notifier interface{ Shop(string) }

func invalid(code, message string) error {
	return &application.Problem{Kind: application.Invalid, Code: code, Message: message}
}

func notFound(message string) error {
	return &application.Problem{Kind: application.NotFound, Code: "not_found", Message: message}
}

func forbidden(code, message string) error {
	return &application.Problem{Kind: application.Forbidden, Code: code, Message: message}
}

func conflict(code, message string) error {
	return &application.Problem{Kind: application.Conflict, Code: code, Message: message}
}
