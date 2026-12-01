package services

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/abdul-manaf-2/maas-lite/models"
	"github.com/abdul-manaf-2/maas-lite/stores"
	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
)

type authTestUsers struct {
	user *models.User
	err  error
}

func (s *authTestUsers) Create(context.Context, models.CreateUser) (*models.User, error) {
	panic("unused")
}
func (s *authTestUsers) Get(context.Context, string) (*models.User, error) { return s.user, s.err }
func (s *authTestUsers) GetByUsername(_ context.Context, name string) (*models.User, error) {
	if s.err != nil {
		return nil, s.err
	}
	if s.user == nil || s.user.Username != name {
		return nil, stores.ErrNotFound
	}
	return s.user, nil
}

func TestPasswordHashing(t *testing.T) {
	password := "  Exact password!  "
	hash, err := HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	cost, err := bcrypt.Cost([]byte(hash))
	if err != nil || cost != 12 || bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil || bcrypt.CompareHashAndPassword([]byte(hash), []byte(strings.TrimSpace(password))) == nil {
		t.Fatal("hash cost or exact password preservation incorrect")
	}
	for _, password := range []string{"", strings.Repeat("a", 11), strings.Repeat("a", 73), strings.Repeat("é", 37)} {
		if _, err := HashPassword(password); err == nil {
			t.Fatal("invalid password length accepted")
		}
	}
	if _, err := HashPassword(strings.Repeat("a", 72)); err != nil {
		t.Fatal("72-byte password rejected")
	}
}

func TestAuthServiceLoginAndClaims(t *testing.T) {
	hash, _ := bcrypt.GenerateFromPassword([]byte(" exact password "), bcrypt.MinCost)
	users := &authTestUsers{user: &models.User{ID: "00000000-0000-4000-8000-000000abcdef", Username: "operator", PasswordHash: string(hash)}}
	key := []byte(strings.Repeat("k", 32))
	s, err := NewAuthService(users, key)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	key[0] = 'x' // Construction must copy the signing key.
	token, err := s.Authenticate(context.Background(), " OPERATOR ", " exact password ")
	if err != nil || token.TokenType != "Bearer" || token.ExpiresInSeconds != 1800 {
		t.Fatal("login failed", err)
	}
	id, err := s.ValidateToken(token.AccessToken)
	if err != nil || id != users.user.ID {
		t.Fatal("issued token not valid", err)
	}
	claims := &jwt.RegisteredClaims{}
	_, err = jwt.ParseWithClaims(token.AccessToken, claims, func(*jwt.Token) (any, error) { return []byte(strings.Repeat("k", 32)), nil }, jwt.WithTimeFunc(s.now))
	if err != nil || claims.Subject != id || claims.Issuer != tokenIssuer || len(claims.Audience) != 1 || claims.Audience[0] != tokenAudience || !claims.IssuedAt.Equal(now) || !claims.NotBefore.Equal(now) || !claims.ExpiresAt.Equal(now.Add(TokenLifetime)) {
		t.Fatal("incorrect issued claims", err)
	}
	for _, input := range [][2]string{{"operator", "wrong"}, {"missing", "unused-dummy-password"}, {"operator", "exact password"}, {"bad/name", "password"}} {
		if _, err := s.Authenticate(context.Background(), input[0], input[1]); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatal("invalid credentials accepted", err)
		}
	}
	users.err = context.DeadlineExceeded
	if _, err := s.Authenticate(context.Background(), "operator", "pw"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("store deadline lost", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.Authenticate(ctx, "operator", "pw"); !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation lost", err)
	}
	users.err = nil
	users.user.PasswordHash = "corrupt"
	if _, err := s.Authenticate(context.Background(), "operator", "pw"); err == nil || errors.Is(err, ErrInvalidCredentials) {
		t.Fatal("corrupt hash did not yield internal failure")
	}
}

func TestAuthServiceRejectsInvalidTokens(t *testing.T) {
	s, err := NewAuthService(&authTestUsers{}, []byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	valid := func() jwt.RegisteredClaims {
		return jwt.RegisteredClaims{Subject: "00000000-0000-4000-8000-000000abcdef", Issuer: tokenIssuer, Audience: jwt.ClaimStrings{tokenAudience}, IssuedAt: jwt.NewNumericDate(now), NotBefore: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(now.Add(TokenLifetime))}
	}
	for name, mutate := range map[string]func(*jwt.RegisteredClaims){
		"issuer":           func(c *jwt.RegisteredClaims) { c.Issuer = "other" },
		"audience":         func(c *jwt.RegisteredClaims) { c.Audience = jwt.ClaimStrings{"other"} },
		"subject":          func(c *jwt.RegisteredClaims) { c.Subject = "not-a-uuid" },
		"missing subject":  func(c *jwt.RegisteredClaims) { c.Subject = "" },
		"missing issuer":   func(c *jwt.RegisteredClaims) { c.Issuer = "" },
		"missing audience": func(c *jwt.RegisteredClaims) { c.Audience = nil },
		"missing expiry":   func(c *jwt.RegisteredClaims) { c.ExpiresAt = nil },
		"missing iat":      func(c *jwt.RegisteredClaims) { c.IssuedAt = nil },
		"missing nbf":      func(c *jwt.RegisteredClaims) { c.NotBefore = nil },
		"expired":          func(c *jwt.RegisteredClaims) { c.ExpiresAt = jwt.NewNumericDate(now.Add(-31 * time.Second)) },
		"future iat":       func(c *jwt.RegisteredClaims) { c.IssuedAt = jwt.NewNumericDate(now.Add(31 * time.Second)) },
		"future nbf":       func(c *jwt.RegisteredClaims) { c.NotBefore = jwt.NewNumericDate(now.Add(31 * time.Second)) },
	} {
		t.Run(name, func(t *testing.T) {
			claims := valid()
			mutate(&claims)
			token, _ := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(s.key)
			if _, err := s.ValidateToken(token); !errors.Is(err, ErrInvalidToken) {
				t.Fatal("invalid token accepted", err)
			}
		})
	}
	for _, method := range []jwt.SigningMethod{jwt.SigningMethodHS384, jwt.SigningMethodHS512, jwt.SigningMethodNone} {
		var key any = s.key
		if method == jwt.SigningMethodNone {
			key = jwt.UnsafeAllowNoneSignatureType
		}
		token, _ := jwt.NewWithClaims(method, valid()).SignedString(key)
		if _, err := s.ValidateToken(token); !errors.Is(err, ErrInvalidToken) {
			t.Fatal("wrong algorithm accepted")
		}
	}
	wrongKey, _ := jwt.NewWithClaims(jwt.SigningMethodHS256, valid()).SignedString([]byte(strings.Repeat("x", 32)))
	for _, token := range []string{"", "not.jwt", wrongKey} {
		if _, err := s.ValidateToken(token); !errors.Is(err, ErrInvalidToken) {
			t.Fatal("malformed or tampered token accepted")
		}
	}
	claims := valid()
	claims.ExpiresAt = jwt.NewNumericDate(now.Add(-29 * time.Second))
	token, _ := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(s.key)
	if _, err := s.ValidateToken(token); err != nil {
		t.Fatal("30-second clock tolerance not applied", err)
	}
	for _, key := range [][]byte{nil, []byte("short")} {
		if _, err := NewAuthService(&authTestUsers{}, key); err == nil {
			t.Fatal("short signing key accepted")
		}
	}
}
