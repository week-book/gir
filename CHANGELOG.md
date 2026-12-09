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
