# gir

`gir` — консольная утилита для работы с набором git-репозиториев как с единой системой: одной командой
клонировать и безопасно обновить всё, вести ветку фичи сразу в нескольких репозиториях, поднять систему
в Docker и перенести рабочий набор между компьютерами без сети (`git bundle`).

Один статический бинарник, из внешних программ нужен только системный `git` (≥ 2.30) и, для `gir up`,
Docker Compose v2. SSH-ключи, credential helper и прокси работают как обычно: токены `gir` не хранит.

## Установка

Готовые бинарники (linux, macOS; amd64 и arm64) — на странице релизов. Распакуйте архив и положите `gir`
в каталог из `PATH`:

```sh
tar xzf gir_0.1.0_linux_amd64.tar.gz
install -m 0755 gir ~/.local/bin/gir
gir --version
```

Из исходников (нужен Go ≥ 1.24):

```sh
make build              # bin/gir
CGO_ENABLED=0 go install ./cmd/gir
```

Автодополнение: `source <(gir completion bash)` или `gir completion zsh > "${fpath[1]}/_gir"`
(подробнее — `gir completion --help`).

## Быстрый старт

Workspace — каталог с манифестом `gir.yaml`, в котором перечислены репозитории. Клоны лежат в `repos/`.

```sh
mkdir ~/share && cd ~/share
gir init --url 'git@github.com:week-book/{repo}.git' --repo share-api,share-app,them
gir doctor                         # git, docker, доступ к remote
gir sync                           # клонировать недостающие, безопасно обновить остальные
gir status                         # ветка, ahead/behind, изменения по всем репозиториям
```

Ветка фичи в нескольких репозиториях:

```sh
gir branch feature-x --tag backend,frontend   # создать ветку от базовой и переключиться
# ...правки в репозиториях...
gir commit -m "Добавить экспорт"              # покажет, что закоммитит, и спросит подтверждение
gir push -u                                   # покажет план, спросит подтверждение, отправит
gir checkout --base                           # вернуться на базовые ветки
```

Запуск системы и перенос:

```sh
gir up                                        # docker compose up --build -d
gir down
gir bundle create -o share.tar.gz             # офлайн-перенос на другой компьютер
```

Каждая команда, которая что-то меняет, понимает `--dry-run`; фильтры `--repo a,b` и `--tag x` есть у всех
массовых команд; `--json` даёт машиночитаемый вывод. Цвет включается только в терминале, `NO_COLOR` его отключает.
Коды возврата: `0` — успех, `1` — ошибка хотя бы в одном репозитории (остальные обработаны), `2` — неверные
аргументы или конфигурация (ничего не выполнялось).

## Документация

| Документ | О чём |
|---|---|
| [docs/guide-setup.md](docs/guide-setup.md) | Поднять систему с нуля: от пустого каталога до `gir up` |
| [docs/guide-offline.md](docs/guide-offline.md) | Перенос в закрытый контур и обратно |
| [docs/manifest.md](docs/manifest.md) | Манифест `gir.yaml` и локальный конфиг: все поля |
| [docs/commands.md](docs/commands.md) | Справочник команд и флагов (создаётся из `--help`) |
| [docs/faq.md](docs/faq.md) | FAQ и решение проблем |
| [docs/spec.md](docs/spec.md) | Точное поведение команд, коды возврата, форматы вывода |
| [docs/bundle.md](docs/bundle.md) | Подробности `gir lock` и `gir bundle` |
| [docs/artifacts.md](docs/artifacts.md) | Закрытые npm/Maven-библиотеки в образах |
| [examples/share](examples/share) | Пример workspace |
| [CHANGELOG.md](CHANGELOG.md) | История изменений |

## Разработка

```sh
make check        # golangci-lint, go test, сборка
make test-docker  # интеграционный тест up/down (нужен docker compose v2)
make docs         # перегенерировать docs/commands.md
make hooks        # включить pre-commit
make vendor       # go mod tidy && go mod vendor
```

Зависимости лежат в `vendor/`, сборка работает без сети. План работ и результаты спринтов — [docs/ROADMAP.md](docs/ROADMAP.md).
Лицензия — MIT.
