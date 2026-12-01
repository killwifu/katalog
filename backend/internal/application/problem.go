// Package application defines shared application errors.
package application

import "errors"

type Kind uint8

const (
	Invalid Kind = iota + 1
	NotFound
	Forbidden
	Unauthorized
	Conflict
	Gone
	Unavailable
	BadGateway
	TooManyRequests
)

type Problem struct {
	Kind    Kind
	Code    string
	Message string
}

func (e *Problem) Error() string { return e.Message }

var ErrNotFound = errors.New("no rows in result set")
