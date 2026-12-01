package handlers

import "time"

// LoginRequest is the JSON body accepted by POST /auth/login. It is deliberately
// separate from models.User so clients cannot bind database or password-hash fields.
type LoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// LoginResponse is the JSON response from POST /auth/login.
// ExpiresInSeconds is serialized as expires_in and is measured in seconds.
type LoginResponse struct {
	AccessToken      string `json:"access_token"`
	TokenType        string `json:"token_type"`
	ExpiresInSeconds int    `json:"expires_in"`
}

// CurrentUserResponse exposes only the public profile returned by GET /api/v1/me.
type CurrentUserResponse struct {
	ID        string    `json:"id"`
	Username  string    `json:"username"`
	CreatedAt time.Time `json:"created_at"`
}
