package cli

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/encoding/charmap"

	"github.com/mgfan1/gophkeeper/internal/client"
	"github.com/mgfan1/gophkeeper/internal/vault"
)

const (
	rfcKey     = "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	exampleKey = "JBSWY3DPEHPK3PXP"
)

func otpItem(id string) client.Item {
	return client.Item{
		ID: id, Type: vault.TypeOTP, Version: 3, UpdatedAt: testNow,
		Record: vault.Record{
			Type: vault.TypeOTP, Name: "почта",
			OTP: &vault.OTP{
				Secret: rfcKey, Issuer: "Почта", Account: "alice",
				Digits: 8, Period: 30, Algorithm: "SHA1",
			},
		},
	}
}

func TestAddOTP(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	keys := h.loggedIn()
	var got vault.Record
	h.expectCreate(keys, &got)

	code := h.run(testPassword+"\njbsw y3dp ehpk 3pxp\n", "add", "otp", "-name", "почта", "-issuer", "Почта", "-account", "alice")

	require.Equal(t, 0, code, h.stderr.String())
	assert.Equal(t, idA+"\n", h.stdout.String())
	assert.Contains(t, h.stderr.String(), "Секрет OTP: ")
	assert.Equal(t, vault.Record{
		Type: vault.TypeOTP, Name: "почта",
		OTP: &vault.OTP{
			Secret: exampleKey, Issuer: "Почта", Account: "alice", Digits: 6, Period: 30, Algorithm: "SHA1",
		},
	}, got)
}

func TestAddOTPRejects(t *testing.T) {
	t.Parallel()

	cp1251, err := charmap.Windows1251.NewEncoder().String("Почта")
	require.NoError(t, err)
	tests := []struct {
		name string
		args []string
		want string
	}{
		{name: "7 цифр", args: []string{"-digits", "7"}, want: "число цифр кода должно быть 6 или 8"},
		{name: "период 10", args: []string{"-period", "10"}, want: "период кода должен быть от 15 до 120 сек"},
		{name: "алгоритм MD5", args: []string{"-algorithm", "MD5"}, want: "-algorithm: алгоритм должен быть SHA1, SHA256 или SHA512"},
		{name: "цифры не числом", args: []string{"-digits", "abc"}, want: `неверное значение "abc" у флага -digits`},
		{name: "секрет флагом", args: []string{"-secret", exampleKey}, want: "-secret"},
		{name: "издатель не в UTF-8", args: []string{"-issuer", cp1251}, want: "флаг -issuer не в UTF-8"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newHarness(t)
			code := h.run(testPassword+"\nJBSWY3DPEHPK3PXP\n", append([]string{"add", "otp", "-name", "почта"}, tt.args...)...)

			assert.Equal(t, 2, code)
			assert.Contains(t, h.stderr.String(), tt.want)
			assert.Contains(t, h.stderr.String(), "Использование")
			assert.NotContains(t, h.stderr.String(), "Мастер-пароль")
		})
	}

	t.Run("недопустимый символ", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		h.loggedIn()

		assert.Equal(t, 1, h.run(testPassword+"\nJBSWY3DPEHPK3PX1\n", "add", "otp", "-name", "почта"))
		assert.Contains(t, h.stderr.String(), "секрет OTP не в base32")
	})
}

func TestOTPCode(t *testing.T) {
	t.Parallel()

	t.Run("код по вектору RFC", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		h.loggedIn()
		h.now = time.Unix(59, 0)
		h.client.EXPECT().GetRecord(mock.Anything, mock.Anything, idA).Return(otpItem(idA), nil)

		require.Equal(t, 0, h.run(testPassword+"\n", "otp", idA), h.stderr.String())
		assert.Equal(t, "94287082\n", h.stdout.String())
		assert.Contains(t, h.stderr.String(), "код действует ещё 1 сек")
	})

	t.Run("запись не OTP", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		h.loggedIn()
		h.client.EXPECT().ListRecords(mock.Anything, mock.Anything, vault.Type("")).
			Return(itemsOf([]client.Item{loginItem(idA, "почта")}, nil))

		assert.Equal(t, 1, h.run(testPassword+"\n", "otp", "3f2a9"))
		assert.Contains(t, h.stderr.String(), "запись 3f2a9c10 не OTP")
		assert.Empty(t, h.stdout.String())
	})
}

func TestOTPRecords(t *testing.T) {
	t.Parallel()

	t.Run("список записей OTP", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		keys := h.loggedIn()
		h.client.EXPECT().ListRecords(mock.Anything, keys.RecordKey, vault.TypeOTP).
			Return(itemsOf([]client.Item{otpItem(idA)}, nil))

		require.Equal(t, 0, h.run(testPassword+"\n", "list", "-type", "otp"))
		lines := strings.Split(strings.TrimSpace(h.stdout.String()), "\n")
		require.Len(t, lines, 2)
		assert.Equal(t, []string{"3f2a9c10", "otp", "почта"}, strings.Fields(lines[1])[:3])
	})

	t.Run("секрет скрыт", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		h.loggedIn()
		h.client.EXPECT().GetRecord(mock.Anything, mock.Anything, idA).Return(otpItem(idA), nil)

		require.Equal(t, 0, h.run(testPassword+"\n", "show", idA))
		assert.Contains(t, h.stdout.String(), "секрет: ********\n")
		assert.Contains(t, h.stdout.String(), "издатель: Почта\n")
		assert.Contains(t, h.stdout.String(), "период: 30 сек\n")
		assert.NotContains(t, h.stdout.String(), "GEZDGNBV")

		require.Equal(t, 0, h.run(testPassword+"\n", "show", "-reveal", idA))
		assert.Contains(t, h.stdout.String(), "секрет: "+rfcKey+"\n")
	})

	t.Run("новый период", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		keys := h.loggedIn()
		item := otpItem(idA)
		h.client.EXPECT().GetRecord(mock.Anything, keys.RecordKey, idA).Return(item, nil)
		want := item.Record
		changed := *want.OTP
		changed.Period = 60
		want.OTP = &changed
		h.client.EXPECT().UpdateRecord(mock.Anything, keys.RecordKey, idA, int64(3), want).Return(4, nil)

		require.Equal(t, 0, h.run(testPassword+"\n", "edit", idA, "-period", "60"), h.stderr.String())
	})

	t.Run("новый секрет", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		h.loggedIn()
		h.client.EXPECT().GetRecord(mock.Anything, mock.Anything, idA).Return(otpItem(idA), nil)
		h.client.EXPECT().UpdateRecord(mock.Anything, mock.Anything, idA, int64(3), mock.MatchedBy(func(r vault.Record) bool {
			return r.OTP.Secret == exampleKey && r.OTP.Digits == 8
		})).Return(4, nil)

		require.Equal(t, 0, h.run(testPassword+"\njbsw y3dp ehpk 3pxp\n", "edit", idA, "-new-secret"), h.stderr.String())
		assert.Contains(t, h.stderr.String(), "Секрет OTP: ")
	})

	t.Run("флаг OTP у записи другого типа", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		h.loggedIn()
		h.client.EXPECT().GetRecord(mock.Anything, mock.Anything, idA).Return(loginItem(idA, "почта"), nil)

		assert.Equal(t, 1, h.run(testPassword+"\n", "edit", idA, "-period", "60"))
		assert.Contains(t, h.stderr.String(), "флаг -period не подходит к записи типа login")
	})

	t.Run("неверный период в edit", func(t *testing.T) {
		t.Parallel()

		h := newHarness(t)
		assert.Equal(t, 2, h.run(testPassword+"\n", "edit", idA, "-period", "10"))
		assert.NotContains(t, h.stderr.String(), "Мастер-пароль")
	})
}

func TestOTPHelp(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	require.Equal(t, 0, h.run("", "help", "add"))
	assert.Contains(t, h.stdout.String(), "Флаги add otp:")
	assert.Contains(t, h.stdout.String(), "-issuer")
	require.Equal(t, 0, h.run("", "help", "otp"))
	assert.True(t, strings.HasPrefix(h.stdout.String(), "Использование: gophkeeper otp <id>"), h.stdout.String())
}
