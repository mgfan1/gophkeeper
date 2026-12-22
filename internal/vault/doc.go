// Package vault описывает записи владельца в открытом виде и их формат до шифрования.
//
// Запись хранится как JSON {"v":1,"type":...,"name":...,"note":...,"<тип>":{...}}: v - версия формата, type -
// имя типа (login, text, card, file, otp), name - непустое название, note - заметка, и ровно один блок данных с
// именем типа. Блок login содержит username, password и url, блок text поле text, блок card поля number, holder,
// expiry и cvv, блок file поля filename, size и salt: содержимое файла хранится кусками отдельно от записи. Блок otp
// содержит secret в base32, issuer, account, digits, period и algorithm.
// Каждое строковое поле обязано быть в UTF-8, иначе ошибка называет поле по имени в JSON: «поле text не в UTF-8».
package vault
