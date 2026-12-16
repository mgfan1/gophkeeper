// Package crypto выводит ключи из мастер-пароля и шифрует записи и файлы на клиенте.
//
// Ключи. masterKey = Argon2id(пароль в NFC, соль, t=3, m=64 МиБ, p=4, 32 байта), соль равна первым 16 байтам
// SHA-256 от "gophkeeper/v1/" и логина в канонической форме. HKDF-SHA256 с пустой солью выводит из masterKey
// authKey (info "gophkeeper/v1/auth", 32 байта), recordKey ("gophkeeper/v1/record", 32 байта), fileRootKey
// ("gophkeeper/v1/file-root", 32 байта) и verifier ("gophkeeper/v1/verify", 16 байт). На сервер уходит только
// authKey.
//
// Запись. Формат 0x01 | nonce 12 байт | шифротекст AES-256-GCM с тегом 16 байт, ключ recordKey. AAD состоит из
// "gophkeeper/v1/item|", байта формата 0x01, "|", id записи, "|" и имени типа.
//
// Файл. Ключ загрузки равен HKDF-SHA256 от fileRootKey с солью загрузки 16 байт и info "gophkeeper/v1/file:" и id.
// Файл шифруется кусками по 64 КиБ AES-256-GCM этим ключом. Nonce куска состоит из 7 нулевых байт, номера куска 4
// байта big-endian и флага 0x01 у последнего куска или 0x00 у остальных.
package crypto
