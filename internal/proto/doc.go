// Package proto содержит контракт gRPC GophKeeper и код, сгенерированный из gophkeeper.proto.
//
// Правила полей записаны в gophkeeper.proto и видны в godoc сгенерированных типов. Коды ответов: InvalidArgument
// при неверных данных запроса, Unauthenticated без действующего токена или при неверном логине и ключе входа,
// AlreadyExists при занятом логине или id, NotFound при отсутствии записи у владельца, Aborted при чужой версии или
// пока запись меняется на другом устройстве, Unavailable при перегрузке сервера, ResourceExhausted при размере
// больше допустимого или занятых местах загрузок, Canceled и DeadlineExceeded при отмене и истёкшем сроке, Internal
// во всех остальных случаях.
package proto

//go:generate protoc --go_out=. --go_opt=paths=source_relative --go_opt=default_api_level=API_OPAQUE --go-grpc_out=. --go-grpc_opt=paths=source_relative --go-grpc_opt=require_unimplemented_servers=false gophkeeper.proto
