package services

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/abdul-manaf-2/maas-lite/models"
	"github.com/abdul-manaf-2/maas-lite/stores"
	"github.com/abdul-manaf-2/maas-lite/utils"
	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
)

const (
	PasswordCost  = 12
	TokenLifetime = 30 * time.Minute
	tokenIssuer   = "maas-lite"
	tokenAudience = "maas-lite-api"
)

var (
	ErrInvalidCredentials = errors.New("invalid credentials")
	ErrInvalidToken       = errors.New("invalid token")
	dummyPasswordHash     = sync.OnceValues(func() ([]byte, error) {
		return bcrypt.GenerateFromPassword([]byte("unused-dummy-password"), PasswordCost)
	})
)

type AuthService struct {
	users     stores.UserStore
	key       []byte
	dummyHash []byte
	now       func() time.Time
}

// LoginResult contains the service output. HTTP response types live in handlers.
type LoginResult struct {
	AccessToken      string
	TokenType        string
	ExpiresInSeconds int
}

func NewAuthService(users stores.UserStore, key []byte) (*AuthService, error) {
	if users == nil || len(key) < 32 {
		return nil, errors.New("invalid authentication configuration")
	}
	dummy, err := dummyPasswordHash()
	if err != nil {
		return nil, errors.New("failed to initialize authentication")
	}
	return &AuthService{users: users, key: append([]byte(nil), key...), dummyHash: dummy, now: time.Now}, nil
}

func HashPassword(password string) (string, error) {
	if len(password) < 12 || len(password) > 72 {
		return "", errors.New("password must contain 12–72 bytes")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), PasswordCost)
	if err != nil {
		return "", errors.New("failed to hash password")
	}
	return string(hash), nil
}

func (s *AuthService) Authenticate(ctx context.Context, username, password string) (*LoginResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	username = models.NormalizeUsername(username)
	if !models.ValidUsername(username) || len(password) == 0 || len(password) > 72 {
		return nil, ErrInvalidCredentials
	}
	user, err := s.users.GetByUsername(ctx, username)
	missing := errors.Is(err, stores.ErrNotFound)
	if err != nil && !missing {
		return nil, fmt.Errorf("authenticate user: %w", err)
	}
	hash := s.dummyHash
	if !missing {
		hash = []byte(user.PasswordHash)
	}
	compareErr := bcrypt.CompareHashAndPassword(hash, []byte(password))
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if missing || errors.Is(compareErr, bcrypt.ErrMismatchedHashAndPassword) {
		return nil, ErrInvalidCredentials
	}
	if compareErr != nil {
		return nil, errors.New("failed to verify password")
	}
	now := s.now().UTC()
	claims := jwt.RegisteredClaims{Subject: user.ID, Issuer: tokenIssuer, Audience: jwt.ClaimStrings{tokenAudience},
		IssuedAt: jwt.NewNumericDate(now), NotBefore: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(now.Add(TokenLifetime))}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(s.key)
	if err != nil {
		return nil, errors.New("failed to issue access token")
	}
	return &LoginResult{
		AccessToken:      token,
		TokenType:        "Bearer",
		ExpiresInSeconds: int(TokenLifetime.Seconds()),
	}, nil
}

func (s *AuthService) ValidateToken(token string) (string, error) {
	claims := &jwt.RegisteredClaims{}
	parsed, err := jwt.ParseWithClaims(token, claims, func(*jwt.Token) (any, error) { return s.key, nil },
		jwt.WithValidMethods([]string{"HS256"}), jwt.WithIssuer(tokenIssuer), jwt.WithAudience(tokenAudience),
		jwt.WithExpirationRequired(), jwt.WithIssuedAt(), jwt.WithLeeway(30*time.Second), jwt.WithTimeFunc(s.now))
	if err != nil || !parsed.Valid || claims.IssuedAt == nil || claims.NotBefore == nil {
		return "", ErrInvalidToken
	}
	id, err := utils.CanonicalUUID(claims.Subject)
	if err != nil {
		return "", ErrInvalidToken
	}
	return id, nil
}

func (s *AuthService) GetUser(ctx context.Context, id string) (*models.User, error) {
	return s.users.Get(ctx, id)
}
