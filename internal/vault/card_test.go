package vault

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func luhnCheckDigit(body string) byte {
	sum := 0
	double := true
	for i := len(body) - 1; i >= 0; i-- {
		d := int(body[i] - '0')
		if double {
			d *= 2
			if d > 9 {
				d -= 9
			}
		}
		sum += d
		double = !double
	}
	return byte('0' + (10-sum%10)%10)
}

func TestCheckCardNumber(t *testing.T) {
	t.Parallel()

	tests := map[string]error{
		"4111111111111111":     nil,
		"378282246310005":      nil,
		"4111111111111112":     ErrCardLuhn,
		"411111111111111a":     ErrCardNumber,
		"":                     ErrCardNumber,
		"41111111111":          ErrCardNumber,
		"41111111111111111111": ErrCardNumber,
		"4111 1111 1111 1111":  ErrCardNumber,
	}
	for number, want := range tests {
		err := CheckCardNumber(number)
		if want == nil {
			require.NoError(t, err, number)
			continue
		}
		require.ErrorIs(t, err, want, number)
	}
}

func TestCheckCardNumberGenerated(t *testing.T) {
	t.Parallel()

	for _, body := range []string{"12345678901", "400000000000000", "222100000000000001", "6011000990139424"[:15]} {
		number := body + string(luhnCheckDigit(body))
		require.NoError(t, CheckCardNumber(number), number)
		wrong := []byte(number)
		wrong[len(wrong)-1] = '0' + (wrong[len(wrong)-1]-'0'+1)%10
		require.ErrorIs(t, CheckCardNumber(string(wrong)), ErrCardLuhn, number)
	}
}

func TestNormalizeCardNumber(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "378282246310005", NormalizeCardNumber("3782 822463 10005"))
	assert.Equal(t, "4111111111111111", NormalizeCardNumber("4111-1111-1111-1111"))
}

func TestCheckExpiry(t *testing.T) {
	t.Parallel()

	for _, expiry := range []string{"12/29", "01/00", "05/21"} {
		require.NoError(t, CheckExpiry(expiry), expiry)
	}
	for _, expiry := range []string{"13/29", "00/29", "1/29", "12/2029", "12-29", "ab/cd", ""} {
		require.ErrorIs(t, CheckExpiry(expiry), ErrCardExpiry, expiry)
	}
}

func TestCheckCVV(t *testing.T) {
	t.Parallel()

	for _, cvv := range []string{"", "123", "1234"} {
		require.NoError(t, CheckCVV(cvv), cvv)
	}
	for _, cvv := range []string{"12", "12345", "12a"} {
		require.ErrorIs(t, CheckCVV(cvv), ErrCardCVV, cvv)
	}
}

func TestCardValidate(t *testing.T) {
	t.Parallel()

	card := Card{Number: "4111111111111111", Holder: "IVAN PETROV", Expiry: "12/29"}
	require.NoError(t, card.Validate())

	card.CVV = "12"
	require.ErrorIs(t, card.Validate(), ErrCardCVV)
	card.Expiry = "13/29"
	require.ErrorIs(t, card.Validate(), ErrCardExpiry)
}
