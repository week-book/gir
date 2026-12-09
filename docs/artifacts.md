# npm/Maven-библиотеки в образах и локальная сборка артефактов

Раздел спринта 4. Автоматизации в MVP **нет**: ниже описаны текущая схема, ручной рецепт для дома
и решение, которое заложено для v0.2 (`gir artifacts`). Dockerfile'ы сервисов `share` в этом
репозитории отсутствуют, поэтому фрагменты ниже — шаблоны, их нужно сверить с реальными файлами
(версии Node/JDK, имена модулей, наличие lock-файла).

## 1. Постановка

Сервисы `share-app` (npm) и `share-api` (Maven) зависят от закрытых библиотек:

| Библиотека | Тип | Откуда зависимость берётся на работе |
|---|---|---|
| `them`, `components` (`@portal/*`) | npm | корпоративный npm-реестр |
| `share-wrapper` | Maven | корпоративный Maven-репозиторий |

Дома доступа к этим реестрам **нет**, зато у всех библиотек есть исходники — это репозитории
workspace. Публичные зависимости (npmjs, Maven Central) дома доступны.

Вывод: закрытые библиотеки дома собираются из исходников workspace и кладутся в **локальное
хранилище артефактов**; образы сервисов берут их оттуда, а не из реестра.

## 2. Как это работает на работе (без изменений)

Dockerfile сервиса ставит зависимости из корпоративного реестра. Логин/токен реестра нельзя
запекать в образ: передавайте их через BuildKit-секрет (`RUN --mount=type=secret,id=npmrc ...`)
или `.npmrc`/`settings.xml` вне контекста сборки. `gir up` ничего об этом не знает: он только
вызывает `docker compose up --build`. Если сборка падает на загрузке зависимости, это проблема
доступа к реестру, а не `gir`.

## 3. Хранилище артефактов

Один каталог, не попадающий в git (`.gir/` уже в `.gitignore`):

```
.gir/artifacts/
├── npm/        portal-them-1.4.0.tgz, portal-components-2.1.0.tgz   # результат npm pack
├── maven/      ru/.../share-wrapper/1.0.0/share-wrapper-1.0.0.{jar,pom}   # обычный layout репозитория
└── index.yaml  # что собрано: имя, версия, репо, SHA исходников, время (для воспроизводимости)
```

Причины выбора «каталог с файлами», а не поднятый реестр (Verdaccio/Nexus):
- работает полностью офлайн и без запущенных сервисов;
- одинаково для npm и Maven;
- хранилище можно положить в архив рядом с bundle (кандидат на `bundle create --with-artifacts`,
  не MVP) или собрать заново из SHA в `index.yaml`.

Единственное неудобство — lock-файлы (см. §5); если оно окажется критичным, запасной вариант —
Verdaccio в compose-профиле, куда те же `.tgz` публикуются `npm publish`.

## 4. Сборка библиотек (ручной рецепт для MVP)

Сборка идёт в контейнерах, поэтому на домашнем компьютере нужен только docker. Команды
выполняются из корня workspace; `gir exec` не нужен, так как контейнер сам монтирует клон.

npm (повторить для каждой библиотеки; Node подставьте ту, что в `.nvmrc`/`engines` библиотеки):

```sh
mkdir -p .gir/artifacts/npm
docker run --rm -v "$PWD/repos/them:/src" -v "$PWD/.gir/artifacts/npm:/out" -w /src node:20 \
  sh -c 'npm ci && npm run build --if-present && npm pack --pack-destination /out'
```

Maven (кэш зависимостей — в именованном томе, чтобы не качать каждый раз):

```sh
mkdir -p .gir/artifacts/maven
docker run --rm -v "$PWD/repos/share-wrapper:/src" -v "$PWD/.gir/artifacts/maven:/out" \
  -v gir-m2:/root/.m2 -w /src maven:3-eclipse-temurin-17 \
  mvn -B -DskipTests deploy -DaltDeploymentRepository=local::file:/out
```

Порядок: сначала библиотеки, от которых зависят другие (`them` → `components`, если
`components` зависит от `them`). Если библиотека сама тянет закрытую зависимость, её надо собрать
раньше, а в сборку добавить уже готовый артефакт (смонтировав `.gir/artifacts`).

После правок в клоне библиотеки сборку повторяют и пересобирают образ: `gir up --build` уже
пересобирает образы, но не библиотеки. Версия артефакта должна меняться или кэш должен
сбрасываться: проще всего собирать с версией `X.Y.Z-local` (`npm version --no-git-tag-version`,
`mvn versions:set`) и не править эту версию в коммитах.

## 5. Как образ берёт артефакты из хранилища

Через дополнительный build-контекст compose (нужен Compose ≥ 2.17, у вас v5) — хранилище не
копируется в контекст сервиса и не попадает в git. Отдельный файл
`docker-compose.artifacts.yml`, подключаемый только дома (`compose.files` в
`.gir/config.yaml` или `gir.yaml`):

```yaml
services:
  share-app:
    build:
      additional_contexts:
        artifacts: ./.gir/artifacts
      args:
        LOCAL_ARTIFACTS: "1"
  share-api:
    build:
      additional_contexts:
        artifacts: ./.gir/artifacts
      args:
        LOCAL_ARTIFACTS: "1"
```

Скрипт подмены кладётся в хранилище как `.gir/artifacts/use-local.js` (проверен на пробном
пакете: `npm install --no-package-lock` ставит локальный тарболл вместо `@portal/*` из реестра):

```js
// Заменяет в package.json зависимости, для которых есть тарболл в /artifacts/npm, на file:-ссылки.
const fs = require("fs"), cp = require("child_process");
const dir = "/artifacts/npm";
const pkg = JSON.parse(fs.readFileSync("package.json"));
for (const f of fs.readdirSync(dir)) {
  const name = JSON.parse(cp.execSync(`tar -xzOf ${dir}/${f} package/package.json`)).name;
  for (const kind of ["dependencies", "devDependencies"]) {
    if (pkg[kind] && pkg[kind][name]) pkg[kind][name] = `file:${dir}/${f}`;
  }
}
fs.writeFileSync("package.json", JSON.stringify(pkg, null, 2));
```

Фрагмент Dockerfile `share-app` (без `LOCAL_ARTIFACTS` работает как раньше, через реестр):

```dockerfile
FROM node:20 AS build
ARG LOCAL_ARTIFACTS=0
WORKDIR /app
COPY package.json package-lock.json ./
COPY --from=artifacts . /artifacts/
RUN if [ "$LOCAL_ARTIFACTS" = 1 ]; then \
      node /artifacts/use-local.js && npm install --no-package-lock; \
    else npm ci; fi
```

Фрагмент для `share-api` (Maven; репозиторий подключается профилем в `settings.xml`, лежащем
в образе только при `LOCAL_ARTIFACTS=1`):

```dockerfile
ARG LOCAL_ARTIFACTS=0
COPY --from=artifacts maven/ /artifacts/maven/
RUN if [ "$LOCAL_ARTIFACTS" = 1 ]; then mvn -B -Dmaven.repo.local=/root/.m2/repository \
      -Dlocal.repo=file:///artifacts/maven -P local-artifacts package; else mvn -B package; fi
```

(профиль `local-artifacts` в `pom.xml`/`settings.xml` добавляет `<repository>` с `${local.repo}`; Maven-часть, в отличие от npm, не проверялась).

Известные ограничения, которые нужно проверить на реальных проектах:
- `COPY --from=artifacts` требует, чтобы каталог существовал: дома хотя бы пустые `npm/` и
  `maven/`; на работе файл `docker-compose.artifacts.yml` не подключается вовсе.
- В `package-lock.json` закрытых пакетов стоят `resolved`-адреса корпоративного реестра, поэтому
  дома `npm ci` не сработает: нужен `npm install --no-package-lock` (версии могут отличаться от
  lock-файла) либо Verdaccio с `replace-registry-host=always`.
- Мультимодульный Maven и родительские POM собираются теми же командами, но порядок установки
  важен.

## 6. План автоматизации (после MVP, v0.2)

- `gir artifacts build [--repo ...]` — выполняет §4 по описанию в манифесте (поле вида
  `build: {type: npm|maven, image: ...}` у репозитория-библиотеки) и обновляет `index.yaml`;
- `gir artifacts list|clean`;
- генерация `docker-compose.artifacts.yml` из `gir init --compose`, если в манифесте есть
  библиотеки;
- порядок сборки по графу зависимостей между репо (сейчас вне рамок MVP);
- `bundle create --with-artifacts`.

## 7. Что нужно уточнить

1. Реальные Dockerfile `share-app` и `share-api` (многоступенчатые ли, откуда берут реестр).
2. Есть ли в `share-app` lock-файл и закреплены ли в нём `resolved`-адреса.
3. Версии Node и JDK/Maven и есть ли у `share-api` собственный `settings.xml` с зеркалом.
4. Зависят ли `components` от `them`, а `share-api` — только от `share-wrapper`.
