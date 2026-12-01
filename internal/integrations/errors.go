// Package integrations defines safe error categories shared by provider clients.
package integrations

import "errors"

// Stable provider errors never contain response bodies or credentials.
var (
	ErrInvalid       = errors.New("invalid input")
	ErrDependency    = errors.New("dependency unavailable")
	ErrCredentials   = errors.New("provider rejected credentials")
	ErrAPIKeyInvalid = errors.New("provider rejected API key")
	ErrIdentityLink  = errors.New("provider identity link requires attention")
	ErrPermission    = errors.New("provider permission denied")
	ErrLimit         = errors.New("configured limit reached")
)
