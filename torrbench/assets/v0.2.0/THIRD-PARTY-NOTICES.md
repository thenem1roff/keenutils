# Лицензии и происхождение

TorrBench 0.2.0-core-candidate — отдельная тестовая адаптация, собранная с фактическим кодом TorrServer. Исходники адаптации расположены в source/server/cmd/torrbench-local; инструментальные изменения официального кода указаны в UPSTREAM-INSTRUMENTATION.diff и отдельном benchmark_hooks.go. В кандидат включены только используемые пакеты с исходниками (включая соответствующие платформенные файлы) и полным vendor-деревом сборки.

- TorrServer: YouROK и его contributors, MatriX.151, commit d8ff8c76984e9998b7b1b22ee2280ca2a23ee76d, https://github.com/YouROK/TorrServer/tree/d8ff8c76984e9998b7b1b22ee2280ca2a23ee76d. GNU GPL version 3, полный исходный текст LICENSE-GPL-3.0. Изменения адаптера предоставлены на совместимых условиях GPL-3.0.
- Torrent: upstream go.mod заменяет github.com/anacrolix/torrent v1.59.1 на github.com/tsynik/torrent v1.2.34, https://github.com/tsynik/torrent/tree/v1.2.34, Mozilla Public License 2.0. Код в vendor/github.com/anacrolix/torrent, LICENSE внутри.
- UPnP: upstream go.mod заменяет github.com/anacrolix/upnp v0.1.4 на github.com/tsynik/upnp v0.1.5, https://github.com/tsynik/upnp/tree/v0.1.5, Mozilla Public License 2.0; LICENCE и сохранённые авторские уведомления внутри vendor/github.com/anacrolix/upnp. UPnP в тестовом клиенте отключён.
- Другие модули: точные версии/replacements сохранены в source/server/go.mod, go.sum и vendor/modules.txt; исходники и оригинальные LICENSE/LICENCE/NOTICE сохранены в vendor. Их индивидуальные лицензии и авторство не заменяются лицензией адаптера.

При дальнейшей публикации бинарника этого кандидата сохранять соответствующие исходники, инструкции сборки и лицензионную информацию. Текущая публикация KeenUtils содержит отдельно бинарные gzip-ассеты и полный архив соответствующего исходника TorrBench-0.2.0-source.tar.gz в этом же каталоге.
