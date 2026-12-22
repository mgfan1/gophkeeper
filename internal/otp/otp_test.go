package otp

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	key20 = []byte("12345678901234567890")
	key32 = []byte("12345678901234567890123456789012")
	key64 = []byte("1234567890123456789012345678901234567890123456789012345678901234")
)

func TestHOTPVectors(t *testing.T) {
	t.Parallel()

	want := []string{"755224", "287082", "359152", "969429", "338314", "254676", "287922", "162583", "399871", "520489"}
	for counter, code := range want {
		got, err := HOTP(key20, uint64(counter), 6, SHA1)
		require.NoError(t, err)
		assert.Equal(t, code, got, "счётчик %d", counter)
	}
}

func TestTOTPVectors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		unix   int64
		sha1   string
		sha256 string
		sha512 string
	}{
		{59, "94287082", "46119246", "90693936"},
		{1111111109, "07081804", "68084774", "25091201"},
		{1111111111, "14050471", "67062674", "99943326"},
		{1234567890, "89005924", "91819424", "93441116"},
		{2000000000, "69279037", "90698825", "38618901"},
		{20000000000, "65353130", "77737706", "47863826"},
	}
	for _, tt := range tests {
		now := time.Unix(tt.unix, 0)
		for alg, c := range map[Algorithm]struct {
			key  []byte
			want string
		}{SHA1: {key20, tt.sha1}, SHA256: {key32, tt.sha256}, SHA512: {key64, tt.sha512}} {
			code, err := TOTP(c.key, now, Params{Digits: 8, Period: 30, Algorithm: alg})
			require.NoError(t, err)
			assert.Equal(t, c.want, code.Value, "%s на T=%d", alg, tt.unix)
		}
	}
}

func TestTOTPRemaining(t *testing.T) {
	t.Parallel()

	code, err := TOTP(key20, time.Unix(59, 0), Default)
	require.NoError(t, err)
	assert.Equal(t, 1, code.Remaining)
	assert.Len(t, code.Value, 6)

	code, err = TOTP(key20, time.Unix(60, 0), Default)
	require.NoError(t, err)
	assert.Equal(t, 30, code.Remaining)

	_, err = TOTP(key20, time.Unix(-1, 0), Default)
	require.Error(t, err)
}

func TestParamsLimits(t *testing.T) {
	t.Parallel()

	require.NoError(t, Default.Validate())
	require.NoError(t, Params{Digits: 8, Period: 15, Algorithm: SHA512}.Validate())
	require.NoError(t, Params{Digits: 6, Period: 120, Algorithm: SHA256}.Validate())

	tests := map[string]struct {
		params Params
		want   error
	}{
		"7 цифр":       {Params{Digits: 7, Period: 30, Algorithm: SHA1}, ErrDigits},
		"9 цифр":       {Params{Digits: 9, Period: 30, Algorithm: SHA1}, ErrDigits},
		"период 14":    {Params{Digits: 6, Period: 14, Algorithm: SHA1}, ErrPeriod},
		"период 121":   {Params{Digits: 6, Period: 121, Algorithm: SHA1}, ErrPeriod},
		"период 0":     {Params{Digits: 6, Period: 0, Algorithm: SHA1}, ErrPeriod},
		"алгоритм MD5": {Params{Digits: 6, Period: 30, Algorithm: "MD5"}, ErrAlgorithm},
	}
	for name, tt := range tests {
		require.ErrorIs(t, tt.params.Validate(), tt.want, name)
		_, err := TOTP(key20, time.Unix(59, 0), tt.params)
		require.ErrorIs(t, err, tt.want, name)
	}
	_, err := HOTP(key20, 0, 7, SHA1)
	require.ErrorIs(t, err, ErrDigits)
	_, err = HOTP(key20, 0, 6, "MD5")
	require.ErrorIs(t, err, ErrAlgorithm)
}

func TestParseAlgorithm(t *testing.T) {
	t.Parallel()

	for name, want := range map[string]Algorithm{"sha1": SHA1, "Sha256": SHA256, "SHA512": SHA512} {
		got, err := ParseAlgorithm(name)
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}
	_, err := ParseAlgorithm("md5")
	require.ErrorIs(t, err, ErrAlgorithm)
}

func TestNormalizeSecret(t *testing.T) {
	t.Parallel()

	ok := map[string]string{
		"jbsw y3dp ehpk 3pxp":                       "JBSWY3DPEHPK3PXP",
		"JBSWY3DPEHPK3PXP====":                      "JBSWY3DPEHPK3PXP",
		" gezd gnbv gy3t qojq gezd gnbv gy3t qojq ": "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ",
	}
	for in, want := range ok {
		got, err := NormalizeSecret(in)
		require.NoError(t, err, in)
		assert.Equal(t, want, got)
	}

	for _, bad := range []string{"JBSWY3DPEHPK3PX1", "JBSWY3DPEHPK3PX0", "JBSWY3DPEHPK3PX8", "", "   ", "====",
		"JBSWY3DPEHPK3PXPA", "JBSWY3DPEHPK3PXPAB", "JBSWY3DPEHPK3PXPABC"} {
		_, err := NormalizeSecret(bad)
		require.ErrorIs(t, err, ErrSecret, bad)
		assert.Equal(t, "секрет OTP не в base32", err.Error())
	}

	key, err := DecodeSecret("GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ")
	require.NoError(t, err)
	assert.Equal(t, key20, key)
}
