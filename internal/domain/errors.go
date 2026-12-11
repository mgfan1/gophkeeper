package domain

import "errors"

// ErrInvalidArgument - запрос не прошёл проверку ввода, подробности добавляются через %w.
var ErrInvalidArgument = errors.New("неверный запрос")
