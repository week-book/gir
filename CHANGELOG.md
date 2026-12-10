# Changelog

Формат: [Keep a Changelog](https://keepachangelog.com/ru/1.1.0/), версии по SemVer.

## [Unreleased]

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
