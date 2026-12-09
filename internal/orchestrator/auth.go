package orchestrator

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

const tokenLifetime = 8 * time.Hour

type tokenClaims struct {
	Subject  string   `json:"sub"`
	TenantID string   `json:"tenant_id"`
	Roles    []string `json:"roles"`
	Expires  int64    `json:"exp"`
	Issued   int64    `json:"iat"`
}

type TokenRequest struct {
	TenantID string   `json:"tenant_id"`
	ActorID  string   `json:"actor_id"`
	Roles    []string `json:"roles"`
}

type TokenResponse struct {
	Token     string   `json:"token"`
	TokenType string   `json:"token_type"`
	ExpiresIn int      `json:"expires_in"`
	TenantID  string   `json:"tenant_id"`
	ActorID   string   `json:"actor_id"`
	Roles     []string `json:"roles"`
}

func (o *Orchestrator) SetJWTSecret(secret string) {
	o.jwtSecret = strings.TrimSpace(secret)
}

func (o *Orchestrator) MintLocalToken(req TokenRequest) (TokenResponse, error) {
	if o.jwtSecret == "" {
		return TokenResponse{}, errUnauthorizedToken()
	}
	actor, err := normalizeActor(Actor{TenantID: req.TenantID, UserID: req.ActorID, Roles: req.Roles})
	if err != nil {
		return TokenResponse{}, err
	}
	now := time.Now().UTC()
	claims := tokenClaims{
		Subject: actor.UserID, TenantID: actor.TenantID, Roles: actor.Roles,
		Issued: now.Unix(), Expires: now.Add(tokenLifetime).Unix(),
	}
	token, err := signJWT(o.jwtSecret, claims)
	if err != nil {
		return TokenResponse{}, err
	}
	return TokenResponse{
		Token: token, TokenType: "Bearer", ExpiresIn: int(tokenLifetime.Seconds()),
		TenantID: actor.TenantID, ActorID: actor.UserID, Roles: actor.Roles,
	}, nil
}

func (o *Orchestrator) ParseBearer(header string) (Actor, error) {
	if o.jwtSecret == "" {
		return Actor{}, errUnauthorizedToken()
	}
	raw := strings.TrimSpace(header)
	if raw == "" {
		return Actor{}, errUnauthorizedToken()
	}
	const prefix = "Bearer "
	if !strings.HasPrefix(raw, prefix) {
		return Actor{}, errUnauthorizedToken()
	}
	claims, err := parseJWT(o.jwtSecret, strings.TrimSpace(strings.TrimPrefix(raw, prefix)))
	if err != nil {
		return Actor{}, errUnauthorizedToken()
	}
	return normalizeActor(Actor{TenantID: claims.TenantID, UserID: claims.Subject, Roles: claims.Roles})
}

func signJWT(secret string, claims tokenClaims) (string, error) {
	header, err := json.Marshal(map[string]string{"alg": "HS256", "typ": "JWT"})
	if err != nil {
		return "", err
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	unsigned := b64(header) + "." + b64(payload)
	return unsigned + "." + b64(hmacSHA256(secret, unsigned)), nil
}

func parseJWT(secret, token string) (tokenClaims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return tokenClaims{}, errors.New("invalid token")
	}
	unsigned := parts[0] + "." + parts[1]
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return tokenClaims{}, err
	}
	if !hmac.Equal(sig, hmacSHA256(secret, unsigned)) {
		return tokenClaims{}, errors.New("invalid token")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return tokenClaims{}, err
	}
	var claims tokenClaims
	if err := json.Unmarshal(payload, &claims); err != nil {
		return tokenClaims{}, err
	}
	if claims.Expires > 0 && time.Now().UTC().Unix() > claims.Expires {
		return tokenClaims{}, errors.New("expired token")
	}
	return claims, nil
}

func hmacSHA256(secret, unsigned string) []byte {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(unsigned))
	return mac.Sum(nil)
}

func b64(raw []byte) string {
	return base64.RawURLEncoding.EncodeToString(raw)
}
