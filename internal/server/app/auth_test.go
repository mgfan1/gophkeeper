package app

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/mgfan1/gophkeeper/internal/domain"
)

var (
	testKey   = bytes.Repeat([]byte{1}, 32)
	testNow   = time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	testToken = domain.Token{Value: "token", ExpiresAt: testNow.Add(24 * time.Hour)}
	errBroken = errors.New("broken")
)

type authMocks struct {
	users  *mockUsers
	hasher *mockHasher
	tokens *mockTokens
	clock  *mockClock
}

func newTestAuth(t *testing.T) (*Auth, authMocks) {
	t.Helper()

	m := authMocks{users: newMockUsers(t), hasher: newMockHasher(t), tokens: newMockTokens(t), clock: newMockClock(t)}
	return NewAuth(m.users, m.hasher, m.tokens, m.clock), m
}

func TestRegister(t *testing.T) {
	t.Parallel()

	a, m := newTestAuth(t)
	var created domain.User
	m.hasher.EXPECT().Hash(mock.Anything, testKey).Return([]byte("hash"), nil)
	m.clock.EXPECT().Now().Return(testNow)
	m.users.EXPECT().CreateUser(mock.Anything, mock.Anything).
		Run(func(_ context.Context, user domain.User) { created = user }).Return(nil)
	m.tokens.EXPECT().Issue(mock.MatchedBy(func(id domain.UserID) bool { return id == created.ID }), testNow).
		Return(testToken, nil)

	got, err := a.Register(t.Context(), "alice", testKey)

	require.NoError(t, err)
	assert.Equal(t, testToken, got)
	assert.Equal(t, "alice", created.Login)
	assert.Equal(t, []byte("hash"), created.AuthHash)
	assert.Equal(t, testNow, created.CreatedAt)
	_, err = domain.ParseUserID(string(created.ID))
	require.NoError(t, err)
}

func TestRegisterLoginTaken(t *testing.T) {
	t.Parallel()

	a, m := newTestAuth(t)
	owner := domain.User{ID: domain.NewUserID(), Login: "alice", AuthHash: []byte("owner-hash")}
	m.hasher.EXPECT().Hash(mock.Anything, testKey).Return([]byte("hash"), nil)
	m.clock.EXPECT().Now().Return(testNow)
	m.users.EXPECT().CreateUser(mock.Anything, mock.Anything).Return(domain.ErrAlreadyExists)
	m.users.EXPECT().UserByLogin(mock.Anything, "alice").Return(owner, nil)
	m.hasher.EXPECT().Compare(mock.Anything, owner.AuthHash, testKey).Return(domain.ErrBadCredentials)

	_, err := a.Register(t.Context(), "alice", testKey)

	require.ErrorIs(t, err, domain.ErrAlreadyExists)
	require.NotErrorIs(t, err, domain.ErrBadCredentials)
}

func TestRegisterRepeatWithSameKey(t *testing.T) {
	t.Parallel()

	a, m := newTestAuth(t)
	owner := domain.User{ID: domain.NewUserID(), Login: "alice", AuthHash: []byte("owner-hash")}
	m.hasher.EXPECT().Hash(mock.Anything, testKey).Return([]byte("hash"), nil)
	m.clock.EXPECT().Now().Return(testNow)
	m.users.EXPECT().CreateUser(mock.Anything, mock.Anything).Return(domain.ErrAlreadyExists)
	m.users.EXPECT().UserByLogin(mock.Anything, "alice").Return(owner, nil)
	m.hasher.EXPECT().Compare(mock.Anything, owner.AuthHash, testKey).Return(nil)
	m.tokens.EXPECT().Issue(owner.ID, testNow).Return(testToken, nil)

	got, err := a.Register(t.Context(), "alice", testKey)

	require.NoError(t, err)
	assert.Equal(t, testToken, got)
}

func TestRegisterRepeatErrors(t *testing.T) {
	t.Parallel()

	owner := domain.User{ID: domain.NewUserID(), Login: "alice", AuthHash: []byte("owner-hash")}
	tests := map[string]func(m authMocks){
		"поиск пользователя": func(m authMocks) {
			m.users.EXPECT().UserByLogin(mock.Anything, "alice").Return(domain.User{}, errBroken)
		},
		"сверка ключа": func(m authMocks) {
			m.users.EXPECT().UserByLogin(mock.Anything, "alice").Return(owner, nil)
			m.hasher.EXPECT().Compare(mock.Anything, mock.Anything, mock.Anything).Return(errBroken)
		},
		"токены": func(m authMocks) {
			m.users.EXPECT().UserByLogin(mock.Anything, "alice").Return(owner, nil)
			m.hasher.EXPECT().Compare(mock.Anything, mock.Anything, mock.Anything).Return(nil)
			m.tokens.EXPECT().Issue(mock.Anything, mock.Anything).Return(domain.Token{}, errBroken)
		},
	}
	for name, setup := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			a, m := newTestAuth(t)
			m.hasher.EXPECT().Hash(mock.Anything, testKey).Return([]byte("hash"), nil)
			m.clock.EXPECT().Now().Return(testNow)
			m.users.EXPECT().CreateUser(mock.Anything, mock.Anything).Return(domain.ErrAlreadyExists)
			setup(m)
			_, err := a.Register(t.Context(), "alice", testKey)
			require.ErrorIs(t, err, errBroken)
		})
	}
}

func TestRegisterErrors(t *testing.T) {
	t.Parallel()

	tests := map[string]func(m authMocks){
		"хешер": func(m authMocks) {
			m.hasher.EXPECT().Hash(mock.Anything, mock.Anything).Return(nil, errBroken)
		},
		"хранилище": func(m authMocks) {
			m.hasher.EXPECT().Hash(mock.Anything, mock.Anything).Return([]byte("hash"), nil)
			m.clock.EXPECT().Now().Return(testNow)
			m.users.EXPECT().CreateUser(mock.Anything, mock.Anything).Return(errBroken)
		},
		"токены": func(m authMocks) {
			m.hasher.EXPECT().Hash(mock.Anything, mock.Anything).Return([]byte("hash"), nil)
			m.clock.EXPECT().Now().Return(testNow)
			m.users.EXPECT().CreateUser(mock.Anything, mock.Anything).Return(nil)
			m.tokens.EXPECT().Issue(mock.Anything, mock.Anything).Return(domain.Token{}, errBroken)
		},
	}
	for name, setup := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			a, m := newTestAuth(t)
			setup(m)
			_, err := a.Register(t.Context(), "alice", testKey)
			require.ErrorIs(t, err, errBroken)
		})
	}
}

func TestLogin(t *testing.T) {
	t.Parallel()

	a, m := newTestAuth(t)
	user := domain.User{ID: domain.NewUserID(), Login: "alice", AuthHash: []byte("hash")}
	m.users.EXPECT().UserByLogin(mock.Anything, "alice").Return(user, nil)
	m.hasher.EXPECT().Compare(mock.Anything, user.AuthHash, testKey).Return(nil)
	m.clock.EXPECT().Now().Return(testNow)
	m.tokens.EXPECT().Issue(user.ID, testNow).Return(testToken, nil)

	got, err := a.Login(t.Context(), "alice", testKey)

	require.NoError(t, err)
	assert.Equal(t, testToken, got)
}

func TestLoginUnknownLogin(t *testing.T) {
	t.Parallel()

	a, m := newTestAuth(t)
	m.users.EXPECT().UserByLogin(mock.Anything, "nobody").Return(domain.User{}, domain.ErrNotFound)
	m.hasher.EXPECT().CompareDummy(mock.Anything, testKey).Return(domain.ErrBadCredentials)

	_, err := a.Login(t.Context(), "nobody", testKey)

	require.ErrorIs(t, err, domain.ErrBadCredentials)
	assert.NotErrorIs(t, err, domain.ErrNotFound)
}

func TestLoginUnknownLoginDeadline(t *testing.T) {
	t.Parallel()

	a, m := newTestAuth(t)
	m.users.EXPECT().UserByLogin(mock.Anything, "nobody").Return(domain.User{}, domain.ErrNotFound)
	m.hasher.EXPECT().CompareDummy(mock.Anything, testKey).Return(context.DeadlineExceeded)

	_, err := a.Login(t.Context(), "nobody", testKey)

	require.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestLoginWrongKey(t *testing.T) {
	t.Parallel()

	a, m := newTestAuth(t)
	user := domain.User{ID: domain.NewUserID(), Login: "alice", AuthHash: []byte("hash")}
	m.users.EXPECT().UserByLogin(mock.Anything, "alice").Return(user, nil)
	m.hasher.EXPECT().Compare(mock.Anything, user.AuthHash, testKey).Return(domain.ErrBadCredentials)

	_, err := a.Login(t.Context(), "alice", testKey)

	require.ErrorIs(t, err, domain.ErrBadCredentials)
}

func TestLoginErrors(t *testing.T) {
	t.Parallel()

	user := domain.User{ID: domain.NewUserID(), Login: "alice", AuthHash: []byte("hash")}
	tests := map[string]func(m authMocks){
		"хранилище": func(m authMocks) {
			m.users.EXPECT().UserByLogin(mock.Anything, mock.Anything).Return(domain.User{}, errBroken)
		},
		"токены": func(m authMocks) {
			m.users.EXPECT().UserByLogin(mock.Anything, mock.Anything).Return(user, nil)
			m.hasher.EXPECT().Compare(mock.Anything, mock.Anything, mock.Anything).Return(nil)
			m.clock.EXPECT().Now().Return(testNow)
			m.tokens.EXPECT().Issue(mock.Anything, mock.Anything).Return(domain.Token{}, errBroken)
		},
	}
	for name, setup := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			a, m := newTestAuth(t)
			setup(m)
			_, err := a.Login(t.Context(), "alice", testKey)
			require.ErrorIs(t, err, errBroken)
		})
	}
}
