# Пример workspace: share

Готовый пример манифеста для системы из пяти репозиториев: бэкенд `share-api`, библиотека
`share-wrapper`, фронтенд `share-app` и две фронтенд-библиотеки `them` и `components`.
Адреса — условные (GitHub-организация `week-book`); подставьте свои.

| Файл | Назначение |
|---|---|
| `gir.yaml` | манифест: репозитории, группы, теги, базовые ветки, compose |
| `docker-compose.yml` | общий запуск; контексты сборки указывают на `repos/<имя>` |
| `.env.example` | шаблон переменных compose; `gir up` создаёт из него `.env` |
| `local-config.example.yaml` | образец `.gir/config.yaml` с другими адресами (например, для закрытого контура) |
| `.gitignore` | `repos/`, `.gir/`, `.env` |

## Попробовать

```sh
cp -r examples/share ~/share && cd ~/share
git init && git add . && git commit -m "workspace share"   # манифест лежит в git

gir doctor        # git, docker и доступ к remote
gir sync          # клонировать все репозитории в repos/
gir status        # ветки, ahead/behind, изменения
gir up            # собрать образы и запустить (нужны Dockerfile в share-api и share-app)
```

Для другого набора репозиториев начните с `gir init --url 'git@host:org/{repo}.git' --repo имя1,имя2` в пустом каталоге и
отредактируйте `gir.yaml`. Руководства: [Поднять систему с нуля](../../docs/guide-setup.md),
[Перенос в закрытый контур](../../docs/guide-offline.md), описание манифеста — [manifest.md](../../docs/manifest.md).
