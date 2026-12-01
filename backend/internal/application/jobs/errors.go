package jobs

import "errors"

// ErrPermanent marks failures for which another attempt cannot succeed.
var ErrPermanent = errors.New("skip retry for the task")
