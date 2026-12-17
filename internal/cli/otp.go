package cli

import (
	"context"
	"flag"
	"fmt"

	"github.com/mgfan1/gophkeeper/internal/otp"
	"github.com/mgfan1/gophkeeper/internal/vault"
)

func (f *recordFlags) otpParams(set map[string]bool, base otp.Params) (otp.Params, error) {
	p := base
	if set["digits"] {
		p.Digits = *f.digits
	}
	if set["period"] {
		p.Period = *f.period
	}
	if set["algorithm"] {
		alg, err := otp.ParseAlgorithm(*f.algorithm)
		if err != nil {
			return otp.Params{}, usageErrorf("-algorithm: %v", err)
		}
		p.Algorithm = alg
	}
	if err := p.Validate(); err != nil {
		return otp.Params{}, usageErrorf("%v", err)
	}
	return p, nil
}

func (a *app) otpSecret(ctx context.Context) (string, error) {
	secret, err := a.secretField(ctx, "Секрет OTP: ", "secret")
	if err != nil {
		return "", err
	}
	return otp.NormalizeSecret(secret)
}

func (a *app) otpCommand() *command {
	return &command{
		name:    "otp",
		args:    "<id>",
		summary: "текущий одноразовый код записи otp, срок кода печатается в stderr",
		help:    "В stdout идёт только код, его можно подставить в скрипт: code=$(gophkeeper otp 3f2a9).",
		setup: func(*flag.FlagSet) action {
			return func(ctx context.Context, args []string) error {
				id, err := idArg(args)
				if err != nil {
					return err
				}
				v, err := a.openVault(ctx)
				if err != nil {
					return err
				}
				defer v.close()
				item, err := v.find(ctx, id)
				if err != nil {
					return err
				}
				if item.Type != vault.TypeOTP {
					return fmt.Errorf("запись %s не OTP", item.ID[:idPrefixLen])
				}
				key, err := otp.DecodeSecret(item.Record.OTP.Secret)
				if err != nil {
					return err
				}
				code, err := otp.TOTP(key, a.deps.now(), item.Record.OTP.Params())
				if err != nil {
					return err
				}
				fmt.Fprintln(a.stdout, code.Value)
				fmt.Fprintf(a.stderr, "код действует ещё %d сек\n", code.Remaining)
				return nil
			}
		},
	}
}
