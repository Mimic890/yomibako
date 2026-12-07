# Yomibako

[![ci](https://github.com/Mimic890/yomibako/actions/workflows/ci.yml/badge.svg)](https://github.com/Mimic890/yomibako/actions/workflows/ci.yml)

Консольная утилита: скачивает тайтлы с книжных сайтов в EPUB и CBZ и помнит, что уже скачано.

Источники: **RanobeLib**, **MangaLib**, **Com-X**, а также **RanobeHub**, **TL.Rulate** и
**HentaiLib**. Ссылка определяет источник сама, поиска внутри нет - нужна ссылка на тайтл.

- ранобэ собирается в EPUB по томам: обложка, метаданные, оглавление, иллюстрации глав;
- манга и манхва - в CBZ по томам: постер первой страницей, главы подряд, `ComicInfo.xml`.

## Установка

```bash
go build -o yomibako ./cmd/yomibako
```

Либо `go install github.com/Mimic890/yomibako/cmd/yomibako@latest`. Нужен только Go.

## Папка проекта

Всё живёт в одной папке - конфиг, прогресс, куки и книги:

```
~/yomibako/
  config.yml      настройки
  state.json      что скачано (правится руками)
  cookies/        по файлу на источник: ranobelib.txt, mangalib.txt, comx.txt, ...
  books/          готовые файлы: <Тайтл>/Том 01.epub
```

Папка проекта - текущая, в которой запущена утилита: команды ищут `config.yml`/`state.json` вверх
по дереву, как git, а `yomibako init` создаёт их там, где ты стоишь. Свой путь - флаг `-C/--dir`
или переменная `YOMIBAKO_HOME`. Без проекта команда честно говорит об этом, а не заводит папку
где-то в домашнем каталоге.

```bash
cd ~/books
yomibako init            # создать папку проекта здесь
yomibako config          # где что лежит и что в конфиге
```

## Команды

```bash
# все тома
yomibako add https://ranobelib.me/ru/book/14841--beginning-after-the-end-novel

# только тома 3, 5 и 6-8
yomibako add <ссылка> --volumes 3,5,6-8

# пересобрать уже скачанное
yomibako add <ссылка> --all --force

# что есть и что уже скачано
yomibako volumes <ссылка>
yomibako list            # или --json

# вышли ли новые главы
yomibako new             # или --json, --source mangalib

# куки
yomibako cookie                          # статус по источникам
yomibako cookie set mangalib             # вставить строку и Ctrl+D
yomibako cookie set comx --text "a=b; c=d"
yomibako cookie set ranobelib --file ~/cookies.txt
yomibako cookie rm comx

yomibako forget <ссылка>                 # убрать из state.json, файлы остаются
```

Без аргументов (`yomibako` или `yomibako -C ~/мои-книги`) открывается интерактивное меню:
ссылка -> список томов с отметками «скачан» -> прогресс; там же проверка новых глав и куки.

Полезные флаги `add`: `--layout volumes|chapters|single`, `--format epub|cbz`,
`--no-images`, `--force`.

## state.json

Раскладка по томам, файл читается и правится руками:

```json
{
  "titles": [
    {
      "source": "ranobelib",
      "slug": "14841--beginning-after-the-end-novel",
      "name": "Начало после конца",
      "kind": "novel",
      "status": "Завершён",
      "layout": "volumes",
      "format": "epub",
      "dir": "/home/mimic/yomibako/books/Начало после конца",
      "checked_at": "2026-12-07T19:28:38Z",
      "volumes": [
        { "label": "1", "number": 1, "chapters": 25, "file": "Том 01.epub", "size": 526081,
          "built_at": "2026-12-07T19:28:38Z" }
      ]
    }
  ]
}
```

- том считается скачанным, пока есть его запись в `volumes`; удалил запись - утилита снова
  предложит его скачать;
- `chapters` - сколько глав было в томе на момент сборки;
- `checked_at` обновляется командой `new`, по нему видно, когда тайтл проверяли;
- файлы на диске не проверяются: `state.json` - единственный источник правды.

`yomibako new` спрашивает сайт по каждой записи и показывает, какие тома новые и в каких
скачанных томах прибавилось глав. Скачивать ничего не нужно, файлы тоже не нужны.

## Куки

Лицензированные и часть 18+ тайтлов сайт отдаёт только вошедшим. Куки лежат в `cookies/`, и
утилита читает **все файлы папки**, как бы они ни назывались: хочешь - один на сайт, хочешь -
один общий экспорт браузера или заметка с одной строкой.

- файл с экспортом браузера (Netscape, с доменами) разбирается по доменам: `mangalib.me` идёт
  MangaLib, `com-x.life` - Com-X, чужие сайты никуда не отправляются;
- файл с одной строкой (`Cookie: a=b; c=d` или просто `a=b; c=d`) - это куки без домена. Если в
  имени файла узнаётся источник (`com-x.txt`, `comx`, `mangalib-экспорт.txt`), он уходит только
  ему; если имя ничего не говорит (`cookies.txt`, `мои куки`), строка применяется ко всем
  источникам;
- порядок: сначала доменные куки, сверху - строки без домена, чтобы ручная правка побеждала
  старый экспорт.

```bash
yomibako cookie                            # что прочитано и из каких файлов
yomibako cookie set ranobelib              # вставка в stdin, Ctrl+D
yomibako cookie set mangalib --text "..."  # значение заголовка Cookie из DevTools
yomibako cookie set comx --file ~/cookies.txt   # экспорт браузера (Netscape)
yomibako cookie rm comx
```

Можно и просто положить файл в `cookies/` руками - перезапуск не нужен, каждый запуск читает
папку заново.

Кроме куков RanobeLib умеет ходить с токеном из `config.yml` (`auth.token`, ключ
`auth -> token.access_token` в localStorage сайта).

## Конфигурация

`config.yml` в папке проекта, всё необязательно:

```yaml
output_dir: books        # относительно папки проекта или абсолютный путь
request_interval: 800ms  # пауза между запросами, ниже 600ms API отвечает 429
include_images: true
log_level: info
auth:
  token: ""
```

## Источники

| Источник | Что берёт | Как устроен |
| --- | --- | --- |
| RanobeLib | ранобэ | JSON API cdnlibs |
| RanobeHub | ранобэ | страница книги + JSON API глав |
| TL.Rulate | ранобэ | страница книги и JSON списка глав |
| MangaLib | манга, манхва | JSON API cdnlibs |
| HentaiLib | манга, манхва | тот же API, другой site_id |
| Com-X | комиксы, манга | HTML страницы + `window.__DATA__`, закрыт проверкой браузера |

Com-X отдаёт главы от новых к старым - источник сам сортирует их в порядок чтения, поэтому
порядок глав внутри тома всегда прямой.

У комикс-сайтов томов может не быть вовсе: тогда главы режутся по 10 на файл. Если сайт не делит
книгу на тома и резать нечего, сборка отказывается с понятной ошибкой, а не угадывает.

## Как это устроено

```
cmd/yomibako/          CLI и интерактивное меню
internal/app/          связка: конфиг, источники, state, сборка
internal/state/        state.json
internal/config/       config.yml и пути проекта
internal/cookies/      куки по источникам, Netscape и строки Cookie
internal/check/        сравнение сайта с state.json
internal/sources/      источники (ranobelib, mangalib, comx, ranobehub, rulate)
internal/build/        группировка по томам и сборка
internal/epub/, cbz/   запись файлов
internal/tui/          меню на bubbletea
```

Источник - интерфейс `source.Source`. Новый сайт = пакет в `internal/sources` плюс регистрация
в `internal/sources/registry.go`. Сборщик EPUB и CBZ общий.

## Проверки

```bash
gofmt -l . && go vet ./... && go test ./...
```

Тесты не ходят в сеть. CI на каждый push в `main` прогоняет `gofmt`, `go vet`, `go test -race`
и ставит тег версии; патч-версия считается от предыдущего тега.
