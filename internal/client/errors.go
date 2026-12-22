package client

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "github.com/mgfan1/gophkeeper/internal/proto"
)

const maxServerText = 200

var (
	// ErrBadCredentials - неверный логин или мастер-пароль при входе.
	ErrBadCredentials = errors.New("неверный логин или мастер-пароль")
	// ErrSessionInvalid - сервер не принял токен сессии.
	ErrSessionInvalid = errors.New("сессия недействительна, выполните gophkeeper login")
	// ErrLoginTaken - логин при регистрации занят.
	ErrLoginTaken = errors.New("логин занят")
	// ErrItemExists - id новой записи уже занят.
	ErrItemExists = errors.New("запись с таким id уже есть")
	// ErrNotFound - записи нет на сервере.
	ErrNotFound = errors.New("запись не найдена")
	// ErrConflict - запись изменили на другом устройстве.
	ErrConflict = errors.New("запись изменили на другом устройстве, повторите команду")
	// ErrBusy - запись в этот момент меняет другое устройство.
	ErrBusy = errors.New(pb.BusyMessage)
	// ErrTooManyUploads - сервер уже принимает слишком много файлов.
	ErrTooManyUploads = errors.New(pb.UploadsMessage)
	// ErrTooLarge - размер больше допустимого на сервере.
	ErrTooLarge = errors.New("размер больше допустимого")
	// ErrTimeout - сервер не ответил за срок вызова.
	ErrTimeout = errors.New("сервер не ответил вовремя")
	// ErrCanceled - вызов отменён.
	ErrCanceled = errors.New("запрос отменён")
	// ErrUnavailable - сервер недоступен, к тексту добавляется очищенная причина.
	ErrUnavailable = errors.New("сервер недоступен")
	// ErrRejected - сервер отклонил запрос, к тексту добавляется очищенный текст проверки.
	ErrRejected = errors.New("сервер отклонил запрос")
	// ErrInternal - любая другая ошибка сервера, её текст не показывается.
	ErrInternal = errors.New("внутренняя ошибка сервера")
	// ErrBadID - сервер вернул id записи не в канонической форме UUID.
	ErrBadID = errors.New("сервер вернул неверный id записи")
	// ErrForeignItem - сервер вернул запись с другим id.
	ErrForeignItem = errors.New("сервер вернул чужую запись")
)

func fromStatus(method string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) {
		return ErrCanceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return ErrTimeout
	}
	st, ok := status.FromError(err)
	if !ok {
		return unavailable(err.Error())
	}
	switch st.Code() {
	case codes.Unauthenticated:
		if method == pb.Auth_Login_FullMethodName || method == pb.Auth_Register_FullMethodName {
			return ErrBadCredentials
		}
		return ErrSessionInvalid
	case codes.AlreadyExists:
		if method == pb.Auth_Register_FullMethodName {
			return ErrLoginTaken
		}
		return ErrItemExists
	case codes.NotFound:
		return ErrNotFound
	case codes.Aborted:
		if st.Message() == pb.BusyMessage {
			return ErrBusy
		}
		return ErrConflict
	case codes.ResourceExhausted:
		if st.Message() == pb.UploadsMessage {
			return ErrTooManyUploads
		}
		return ErrTooLarge
	case codes.DeadlineExceeded:
		return ErrTimeout
	case codes.Canceled:
		return ErrCanceled
	case codes.Unavailable:
		return unavailable(st.Message())
	case codes.InvalidArgument:
		return fmt.Errorf("%w: %s", ErrRejected, sanitize(st.Message()))
	default:
		return ErrInternal
	}
}

var unavailableCauses = []struct {
	marker string
	text   string
}{
	{marker: "x509", text: "сертификат сервера не прошёл проверку, проверьте файл CA и адрес сервера"},
	{marker: "tls:", text: "не удалось установить соединение TLS"},
	{marker: "refused", text: "сервер отклонил соединение, проверьте адрес и что сервер запущен"},
	{marker: "no such host", text: "адрес сервера не найден"},
	{marker: "i/o timeout", text: "сервер не отвечает по этому адресу"},
}

func unavailable(text string) error {
	for _, c := range unavailableCauses {
		if strings.Contains(text, c.marker) {
			return fmt.Errorf("%w: %s", ErrUnavailable, c.text)
		}
	}
	return fmt.Errorf("%w: %s", ErrUnavailable, sanitize(text))
}

// MaybeApplied сообщает, что по ошибке нельзя понять, применил ли сервер вызов: ответ мог не дойти.
func MaybeApplied(err error) bool {
	return errors.Is(err, ErrTimeout) || errors.Is(err, ErrUnavailable) || errors.Is(err, ErrCanceled)
}

func sanitize(s string) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		if !unicode.IsPrint(r) {
			continue
		}
		if n == maxServerText {
			break
		}
		b.WriteRune(r)
		n++
	}
	return b.String()
}
