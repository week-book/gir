# Локальные артефакты: npm/Maven-библиотеки без доступа к корпоративным реестрам

Документ описывает схему, которую автоматизирует v0.2 (`gir artifacts`, `gir deps`, профиль `home`). Формат манифеста и правила — в [spec.md](spec.md), §7. Пока автоматизации нет, раздел 4 — ручной рецепт, проверенный на реальной сборке (2026-12-16). Корпоративные адреса здесь, в манифесте и в git не приводятся.

## 1. Постановка

| Репозиторий | Пакет | Тип | Откуда берётся на работе |
|---|---|---|---|
| `theme` | `@portal/theme` (2.1.3) | npm | корпоративный пакетный реестр |
| `components` | `@portal/components` (0.0.2) | npm, pnpm-монорепо | он же |
| `share-wrapper` | `ktg.app:callfunctionwrapper:0.0.1-SNAPSHOT` | Maven | корпоративный Maven-репозиторий |

Потребители: `share-app-vue` (npm: `@portal/theme`, `@portal/components`) и `share-api` (Maven: `callfunctionwrapper`). `components` зависит от `@portal/theme` как от обычной и peer-зависимости.

Дома корпоративных реестров нет, исходники библиотек есть. Поэтому закрытые библиотеки собираются в **локальное хранилище артефактов**, а потребители берут их оттуда. Репозитории остаются такими, какими их ждёт рабочий git: всё домашнее живёт в профиле, в `.gir/generated/` и во временных правках, которые возвращаются.

## 2. Как это работает на работе

Без профиля `gir` ничего не меняет: Dockerfile ставят зависимости из корпоративных реестров, `gir up` вызывает `docker compose up --build`. Токены реестра нельзя запекать в образ (BuildKit-секрет или файл вне контекста). Если сборка падает на загрузке зависимости, это доступ к реестру, а не `gir`.

## 3. Хранилище

```
.gir/artifacts/
├── npm/        portal-theme-2.1.3.tgz, portal-components-0.0.2.tgz
├── maven/      ktg/app/callfunctionwrapper/0.0.1-SNAPSHOT/...   # layout репозитория
└── index.yaml  # пакет, версия, репо, SHA, версии инструментов, sha256, время
```

Каталог с файлами, а не реестр: работает офлайн, одинаково для npm и Maven. Имена и версии берутся из `package.json`, `pom.xml` и индекса.

## 4. Ручной рецепт (проверен; заменяется `gir artifacts build`)

Порядок: `theme` → `components` → `share-app-vue`; `share-wrapper` → `share-api`. Код библиотек дома не правится, пересборка нужна при смене SHA. Все команды из корня workspace (`ROOT=$PWD`). После каждого шага `git status --short` в репо должен быть пуст.

### 4.1. `theme`

В lock все 141 запись `resolved` ведут на корпоративное зеркало, поэтому `npm ci` на оригинале дома не пройдёт. Правим lock, собираем, откатываем:

```sh
cd repos/theme
sed -i 's#https://<хост-зеркала>/npm/#https://registry.npmjs.org/#g' package-lock.json
npm ci && npm run build
npm pack --pack-destination "$ROOT/.gir/artifacts/npm"
git diff package-lock.json > "$ROOT/.gir/experiments/theme-lock.diff"   # содержит адрес, не публиковать
git checkout -- package-lock.json
```

Результат: `portal-theme-2.1.3.tgz` (4.1 МБ).

### 4.2. `components` (pnpm-монорепо, пакет в `packages/components`)

Override на тарболл `theme` (абсолютный путь принят), установка **без** `--frozen-lockfile` (с override он падает), сборка, упаковка, откат двух файлов:

```sh
cd repos/components
printf "\noverrides:\n  '@portal/theme': 'file:%s'\n" "$ROOT/.gir/artifacts/npm/portal-theme-2.1.3.tgz" >> pnpm-workspace.yaml
pnpm install
pnpm run build:components
(cd packages/components && npm pack --pack-destination "$ROOT/.gir/artifacts/npm")
git checkout -- pnpm-workspace.yaml pnpm-lock.yaml
```

Результат: `portal-components-0.0.2.tgz`. Его `package.json` чистый (нет `file:` и `workspace:`, `@portal/theme` — peer `^2.1.3`).

Наблюдения:
- `pnpm install` переписывает `pnpm-lock.yaml` шире, чем нужно (исчезают суффиксы `supports-color`); откат lock обязателен.
- Скрипт `prepare` в `packages/components` обращается к корпоративному адресу за бинарником Cypress; дома `pnpm install` проходит.
- Версия `@portal/theme` закреплена в `minimumReleaseAgeExclude` в `pnpm-workspace.yaml`: при смене версии `theme` правится и там.

### 4.3. `share-app-vue`

Работаем в копии без `.git`, `node_modules`, `dist`; в репо ничего не меняется (способ A, подробности — spec.md, §7.9):

```sh
mkdir -p .gir/experiments/app && cd .gir/experiments/app
cp "$ROOT/repos/share-app-vue/package.json" "$ROOT/repos/share-app-vue/package-lock.json" .
MIRROR=$(grep -o '"resolved": "https://[^/]*' package-lock.json | grep -v ':1527' | head -1 | sed 's#.*//##')
sed -i "s#https://$MIRROR/npm/#https://registry.npmjs.org/#g" package-lock.json
node -e '
const fs=require("fs");
const l=JSON.parse(fs.readFileSync("package-lock.json","utf8"));
const m={"node_modules/@portal/theme":process.argv[1],"node_modules/@portal/components":process.argv[2]};
for(const [k,f] of Object.entries(m)){const e=l.packages[k]; e.resolved="file:"+f; delete e.integrity;}
fs.writeFileSync("package-lock.json",JSON.stringify(l,null,2)+"\n");
' "$ROOT/.gir/artifacts/npm/portal-theme-2.1.3.tgz" "$ROOT/.gir/artifacts/npm/portal-components-0.0.2.tgz"
npm install --package-lock-only     # обязательно, иначе npm ci: "Missing ... from lock file"
```

Дальше исходники копируются рядом (`tar --exclude=.git --exclude=node_modules --exclude=dist --exclude=package-lock.json`), lock кладётся из копии, выполняются `npm ci` и `npm run build`. Путь `file:` в lock npm пересчитывает относительно каталога lock; копия должна лежать на том же уровне, что использовалась при `--package-lock-only`.

Проверено: версий в lock изменено 0, добавлено 31 запись (платформенные опциональные пакеты), `npm ci`, `vue-tsc` и `vite build` проходят, `dist` 5.8 МБ.

### 4.4. `share-wrapper` и `share-api`

```sh
(cd repos/share-wrapper && mvn -B -DskipTests install)     # jar в ~/.m2; deploy не подходит: distributionManagement ведёт на корпоративный адрес
(cd repos/share-api     && mvn -B -DskipTests package)     # target/share-api-plain.jar
```

Проверено: `share-api` собирается против локального `share-wrapper` из `~/.m2`, `<repositories>` в `pom.xml` нет, `git status` чист (`target/` игнорируется). Предупреждения `sun.misc.Unsafe` исходят от Maven 3.8.7 на JDK 25 и безвредны. Surefire в `share-wrapper` ссылается на `${settings.localRepository}` (javaagent Mockito), поэтому в рецепте `-DskipTests`.

### 4.5. Образ `share-api`

Dockerfile `share-api` копирует готовый `target/share-api-plain.jar`, поэтому `mvn package` нужен до `docker build`. Базовый образ с корпоративного реестра дома недоступен; подмена `FROM` через копию Dockerfile вне репо:

```sh
mkdir -p .gir/experiments/api
sed -E 's#^FROM .*#FROM eclipse-temurin:25-jre#' repos/share-api/Dockerfile > .gir/experiments/api/Dockerfile
docker build -f .gir/experiments/api/Dockerfile -t share-api-home repos/share-api
```

Проверено: образ собирается, `groupadd`/`useradd` доступны. Не подставляйте alpine-образы: `HEALTHCHECK` использует `bash`.

### 4.6. Фронтенд

У `share-app-vue` Dockerfile нет (проект новый), поэтому сервис `share-app` в `docker-compose.yml` не собирается и в `gir up` v0.2 не входит. Дома фронтенд проверяется сборкой из п. 4.3 (`dist`) или `npm run dev` в копии.

## 5. Подмена зависимостей

Что именно ссылается на рабочее зеркало (подтверждено файлами):
- `package-lock.json` в `theme`: 141 запись `resolved`, все на зеркало.
- `package-lock.json` в `share-app-vue`: 355 записей; 353 на общее зеркало, 2 (`@portal/*`) на пакетный реестр с отдельным портом и путём `/api/packages/portal/npm/`.
- `pnpm-lock.yaml` в `components` адресов не содержит; блокирует только приватный `@portal/theme`.
- `.npmrc` и `registry` в репозиториях нет: адреса настроены на машине. `pom.xml`: `<repositories>` нет, адрес только в `distributionManagement`.
- `Dockerfile` `share-api`: `FROM` с образом корпоративного реестра.

Решения (подробно — spec.md, §7.5, §7.9, §7.11):
- **Образы.** Профиль `home` подменяет `FROM` по имени образа без хоста; версия из `toolchain` (`openjdk-*` → `eclipse-temurin:{java}-jre`). Сгенерированный compose-override подключается вторым `-f`, Dockerfile и артефакты передаются как контексты; файлы репозитория не меняются.
- **npm.** Хосты на публичный реестр, приватные пакеты на `file:` без `integrity`, обязательный `npm install --package-lock-only`.
- **pnpm-монорепо.** Override на тарболл в `pnpm-workspace.yaml` временно; оба файла (`pnpm-workspace.yaml`, `pnpm-lock.yaml`) возвращаются.
- **Maven.** Сгенерированный `settings.xml` (спринт 5) вместо правок `pom.xml` и `~/.m2/settings.xml`.

## 6. Версии инструментов

Версии задаёт `toolchain` в `gir.yaml` как **цель**. Они не описывают текущее состояние машин: `gir doctor` показывает, что мешает перейти на цель (установленный JDK, `FROM` в Dockerfile, `release` в `pom.xml`, `engines`, CI). На момент спринта 0 дома: Node 26.7.0, npm 11.19.0, pnpm 10.22.0, Java 25.0.5.1, Maven 3.8.7, Docker Compose v2.29.7. Подробно — spec.md, §7.4.

## 7. План

- v0.2: `gir artifacts build|list|clean`, `gir deps`, профили, домашние Dockerfile, Maven (ROADMAP-02).
- Позже: `bundle create --with-artifacts`, граф зависимостей между репо, Verdaccio как запасной механизм, Dockerfile для `share-app-vue`.

## 8. Открытые вопросы

1. Шаг `mvn package` перед сборкой образа `share-api`: часть манифеста сервиса или отдельная команда (спринт 5).
2. Dockerfile для `share-app-vue`: когда появится, как собирать (`npm run build` + nginx) и откуда брать артефакты.
3. Удалить `docker-compose.artifacts.yml` из workspace и `examples/share`.
