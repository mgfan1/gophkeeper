package auth

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mgfan1/gophkeeper/internal/domain"
)

var testSecret = []byte("0123456789abcdef0123456789abcdef")

func newTokens(t *testing.T) *Tokens {
	t.Helper()

	tokens, err := NewTokens(testSecret)
	require.NoError(t, err)
	return tokens
}

func signed(t *testing.T, method jwt.SigningMethod, key any, claims jwt.Claims) string {
	t.Helper()

	s, err := jwt.NewWithClaims(method, claims).SignedString(key)
	require.NoError(t, err)
	return s
}

func TestIssueAndVerify(t *testing.T) {
	t.Parallel()

	tokens := newTokens(t)
	id := domain.NewUserID()
	now := time.Now()

	token, err := tokens.Issue(id, now)
	require.NoError(t, err)
	assert.Equal(t, now.Add(24*time.Hour).Truncate(time.Second), token.ExpiresAt)

	got, err := tokens.Verify(token.Value)
	require.NoError(t, err)
	assert.Equal(t, id, got)
}

func TestTokenHasOnlyThreeFields(t *testing.T) {
	t.Parallel()

	token, err := newTokens(t).Issue(domain.NewUserID(), time.Now())
	require.NoError(t, err)

	parts := strings.Split(token.Value, ".")
	require.Len(t, parts, 3)
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	require.NoError(t, err)
	var fields map[string]any
	require.NoError(t, json.Unmarshal(payload, &fields))

	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	assert.ElementsMatch(t, []string{"sub", "iss", "exp"}, keys)
}

func TestShortSecret(t *testing.T) {
	t.Parallel()

	_, err := NewTokens(testSecret[:31])
	require.Error(t, err)
}

func TestTokenExpiry(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		tokens := newTokens(t)
		token, err := tokens.Issue(domain.NewUserID(), time.Now())
		require.NoError(t, err)

		time.Sleep(24*time.Hour - time.Nanosecond)
		_, err = tokens.Verify(token.Value)
		require.NoError(t, err)

		time.Sleep(time.Nanosecond)
		_, err = tokens.Verify(token.Value)
		require.Error(t, err)
	})
}

func TestVerifyRejects(t *testing.T) {
	t.Parallel()

	tokens := newTokens(t)
	valid := jwt.RegisteredClaims{
		Subject:   string(domain.NewUserID()),
		Issuer:    "gophkeeper",
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
	}
	with := func(change func(c *jwt.RegisteredClaims)) jwt.RegisteredClaims {
		c := valid
		change(&c)
		return c
	}
	good := signed(t, jwt.SigningMethodHS256, testSecret, valid)

	tests := map[string]string{
		"alg none":       signed(t, jwt.SigningMethodNone, jwt.UnsafeAllowNoneSignatureType, valid),
		"HS512":          signed(t, jwt.SigningMethodHS512, testSecret, valid),
		"чужой секрет":   signed(t, jwt.SigningMethodHS256, []byte("another-secret-another-secret-123"), valid),
		"чужой издатель": signed(t, jwt.SigningMethodHS256, testSecret, with(func(c *jwt.RegisteredClaims) { c.Issuer = "other" })),
		"без срока":      signed(t, jwt.SigningMethodHS256, testSecret, with(func(c *jwt.RegisteredClaims) { c.ExpiresAt = nil })),
		"sub abc":        signed(t, jwt.SigningMethodHS256, testSecret, with(func(c *jwt.RegisteredClaims) { c.Subject = "abc" })),
		"sub 7":          signed(t, jwt.SigningMethodHS256, testSecret, with(func(c *jwt.RegisteredClaims) { c.Subject = "7" })),
		"sub в верхнем регистре": signed(t, jwt.SigningMethodHS256, testSecret,
			with(func(c *jwt.RegisteredClaims) { c.Subject = strings.ToUpper(c.Subject) })),
		"мусор вместо подписи": good[:strings.LastIndex(good, ".")+1] + "garbage",
		"пустая строка":        "",
	}
	for name, token := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, err := tokens.Verify(token)
			require.Error(t, err)
		})
	}
}
