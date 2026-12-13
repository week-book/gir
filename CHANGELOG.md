# Changelog

Формат: [Keep a Changelog](https://keepachangelog.com/ru/1.1.0/), версии по SemVer.

## [Unreleased]

## [0.1.0] - 2026-12-10

Первый выпуск (MVP). Ниже — всё, что вошло в него; изменения спринта 6 перечислены первыми.

### Added (стабилизация, спринт 6)

- Цветной вывод (пакет `internal/ui`): таблицы, итоги и ошибки красятся только в терминале; `NO_COLOR` и `TERM=dumb` отключают, `CLICOLOR_FORCE=1` включает принудительно.
- `gir status --json` и `gir doctor --json`.
- Автодополнение bash/zsh: `gir completion`, значения `--repo`, `--tag` и имена веток для `checkout`.
- Справочник команд `docs/commands.md` (`make docs`, генерируется из описаний cobra, актуальность проверяет тест).
- Документация: README с быстрым стартом, `docs/manifest.md`, `docs/guide-setup.md`, `docs/guide-offline.md`, `docs/faq.md`; пример workspace в `examples/share` (compose, `.env.example`, образец локального конфига).
- Сборка релизов: `.goreleaser.yaml` (linux и macOS, amd64 и arm64), workflow `release.yml`, цели `make release-check` и `make snapshot`.

### Changed

- Единые сообщения: все сообщения stderr начинаются с `gir:`, предупреждения — `gir: предупреждение:`; ошибки использования (неизвестная команда или флаг, число аргументов) — по-русски, код 2, с подсказкой и ссылкой на `--help`; для опечатки в команде предлагается похожая.
- Справка и тексты флагов полностью на русском.
- Код 1 («часть репозиториев не удалась») больше не дублируется отдельной строкой в stderr: причины в отчёте.

### Added

- Каркас проекта: CLI на cobra, коды возврата, Makefile, линтер, CI.
- Спецификация `docs/spec.md`.
- Манифест `gir.yaml`: разбор, значения по умолчанию, проверки с файлом, строкой и полем, выбор адреса с учётом `.gir/config.yaml`.
- Слой git (`internal/git`) и тестовые хелперы (`internal/gittest`).
- Команды `gir init`, `gir status`, `gir doctor`; общий флаг `--timeout`.
- Команды `gir sync`, `gir pull`, `gir fetch`, `gir push`; фильтры `--repo` и `--tag`, флаги `--jobs`, `--dry-run`, `--yes`, `--json`; фильтры и `--jobs` также у `status` и `doctor`.
- Пакеты `internal/runner` (worker pool) и `internal/report` (таблица и JSON).
- Ветки фичи: команды `gir branch`, `gir checkout` (`--base`), `gir commit` (`-m`, `-A`), `gir exec -- <команда>`; в отчёте `exec` — вывод команд (поле `output` в `--json`).
- Docker: команды `gir up` (`--build -d`), `gir down` (`--volumes` с подтверждением), `gir ps`, `gir logs` (`-f`, `--tail`); предпроверки (compose-файлы, клонированные репо, Dockerfile, docker и демон), `.env` из `.env.example`; пакет `internal/compose`.
- `gir init --compose`: генерация `docker-compose.yml` и `.env.example` для репо с Dockerfile (порты из `EXPOSE`).
- `gir doctor`: строки `docker daemon` и `compose`.
- Документ `docs/artifacts.md`: закрытые npm/Maven-библиотеки в образах и сборка артефактов без доступа к реестрам.
- Интеграционный тест `up`/`down` на настоящем docker (`make test-docker`, build-тег `docker`).
- `gir lock`: запись веток и SHA репозиториев в локальный `.gir/lock.yaml`; `gir sync --locked` приводит репозитории к зафиксированным коммитам (ветки назад не двигаются, при невозможности fast-forward — detached HEAD).
- Офлайн-перенос: `gir bundle create` (архив tar.gz: bundle'ы всех веток и тегов, `gir.yaml`, `meta.json` с SHA и контрольными суммами), `gir bundle state` и `create --since` (инкрементальные архивы), `gir bundle apply` (проверка архива и `git bundle verify` до изменений; пустой каталог — клонирование, `--config` для адресов этой стороны; существующий workspace — только fast-forward, расхождения и локальные изменения не затираются).
- Пакеты `internal/lock`, `internal/bundle`; документ `docs/bundle.md` со сценариями «дом → работа» и «работа → дом».
