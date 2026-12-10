# gir

CLI для работы с набором git-репозиториев как с единой системой.
Статус: спринт 5, доступны `init` (в т. ч. `--compose`), `status`, `doctor`, `sync` (в т. ч. `--locked`), `pull`, `fetch`, `push`, `branch`, `checkout`, `commit`, `exec`, `up`, `down`, `ps`, `logs`, `lock`, `bundle`.

    make vendor  # один раз: go.sum и vendor/, результат закоммитить
    make check   # lint, test, build
    make hooks   # включить pre-commit

Поведение описано в [docs/spec.md](docs/spec.md), офлайн-перенос между компьютерами — в [docs/bundle.md](docs/bundle.md), план — в [docs/ROADMAP.md](docs/ROADMAP.md).
