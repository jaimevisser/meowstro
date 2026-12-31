// Package coreerr holds the error sentinels shared by core and its service subpackages (vault, issuesync). core
// re-exports them (core.ErrBadRequest == coreerr.ErrBadRequest), so the api and mcp error mapping stays the same.
package coreerr

import (
	"errors"
	"fmt"
)

// ErrBadRequest marks user errors (HTTP 400).
var ErrBadRequest = errors.New("bad request")

// ErrConflict: the request clashes with the current state (HTTP 409).
var ErrConflict = errors.New("conflict")

// ErrForbidden: the caller is authenticated but not allowed to do this.
var ErrForbidden = errors.New("forbidden")

// Badf is an ErrBadRequest with a message.
func Badf(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrBadRequest, fmt.Sprintf(format, a...))
}
