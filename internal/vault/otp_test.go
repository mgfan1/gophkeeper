package vault

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mgfan1/gophkeeper/internal/otp"
)

const (
	exampleKey = "JBSWY3DPEHPK3PXP"
	brokenKey  = "JBSWY3DPEHPK3PX1"
)

func TestOTPDefaults(t *testing.T) {
	t.Parallel()

	record := Record{Type: TypeOTP, Name: "почта", OTP: &OTP{Secret: exampleKey}}
	data, err := Marshal(record)
	require.NoError(t, err)
	got, err := Unmarshal(data, TypeOTP)
	require.NoError(t, err)
	assert.Equal(t, otp.Params{Digits: 6, Period: 30, Algorithm: otp.SHA1}, got.OTP.Params())
}

func TestOTPRejects(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		otp  OTP
		want error
	}{
		"секрет не в base32": {OTP{Secret: brokenKey}, otp.ErrSecret},
		"пустой секрет":      {OTP{}, otp.ErrSecret},
		"7 цифр":             {OTP{Secret: exampleKey, Digits: 7}, otp.ErrDigits},
		"период 10":          {OTP{Secret: exampleKey, Period: 10}, otp.ErrPeriod},
		"алгоритм MD5":       {OTP{Secret: exampleKey, Algorithm: "MD5"}, otp.ErrAlgorithm},
	}
	for name, tt := range tests {
		_, err := Marshal(Record{Type: TypeOTP, Name: "почта", OTP: &tt.otp})
		require.ErrorIs(t, err, tt.want, name)
	}
}
