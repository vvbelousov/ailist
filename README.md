# AIList

Self-hosted учёт домашних запасов. Фраза «муки осталось 2 кг, колбаса кончилась» превращается в черновик изменений. Проверьте названия, количества, единицы и нажмите **Подтвердить**. Остатки, сроки, покупки и история доступны в браузере и через личный чат с ботом. [Architecture and roadmap](docs/architecture.md) · [Apache-2.0](LICENSE).

## Установка / Quick start

Требуются Git, Docker Engine с Compose v2 и OpenSSL. Команды для Linux:

```sh
git clone https://github.com/vvbelousov/ailist.git
cd ailist
sh scripts/init-env.sh
docker compose up -d --build --wait
```

Откройте http://127.0.0.1:8080 и введите значение APP_TOKEN из .env. Язык переключается в шапке. Для доступа из дома используйте HTTPS reverse proxy на этом же хосте или SSH-туннель. По умолчанию только приложение публикует порт, на loopback. Один экземпляр = одно доверенное домохозяйство, один ключ и общий остаток. PostgreSQL и распознавание речи доступны внутри Compose-сети.

**English.** Run the commands above, open the local URL and sign in with APP_TOKEN from .env. Select EN in the header. Manual entry works immediately. Select a row to update a lot. Set an absolute amount, add, consume or transfer a quantity. Review and confirm. Each combination of name, unit, location and expiry identifies a lot. Shopping totals all lots with the same name and unit and lists items at or below their reorder level (zero by default). Expiring includes overdue lots and the next seven days. History shows the latest 100 confirmed batches. For LAN access use HTTPS or an SSH tunnel.

## Локальная модель / Local LLM

Запустите llama-server на вашей машине или укажите существующий v1 endpoint в локальной сети. Пример для уже скачанного GGUF:

```sh
llama-server -m /models/instruct.gguf --alias household --host 0.0.0.0 --port 8081 -c 8192
```

В .env задайте LLM_BASE_URL=http://host.docker.internal:8081/v1 и LLM_MODEL=household; у внешней машины подставьте её LAN-адрес. Закройте доступ к порту модели извне. При включённой авторизации модели задайте LLM_API_KEY. Endpoint должен поддерживать POST /v1/chat/completions и возвращать JSON в message.content. Backend передаёт текст команды и до 150 партий для сопоставления имён. После изменения .env выполните `docker compose up -d`.

На CPU проверен llama.cpp с Qwen2.5-1.5B-Instruct Q4_K_M. Фраза «Риса осталось 2 кг, а стиральный порошок закончился» дала две операции, после подтверждения порошок появился в покупках. Это проверка конкретного сценария; качество распознавания сложных команд зависит от модели.

**English.** Point LLM_BASE_URL at your local OpenAI-compatible endpoint, including /v1, and set LLM_MODEL to its model ID. Use an instruction-tuned multilingual model. No model provider account is required. Queries read the database. Writes require review. Clarifications are single-turn: submit the full revised request.

## Голос / Voice

```sh
docker compose --profile voice up -d --build
docker compose logs -f whisper
```

При первом запуске faster-whisper скачивает multilingual tiny в том models. Для работы без интернета заранее загрузите CTranslate2-модель и примонтируйте каталог в whisper (например /weights:ro), задайте WHISPER_MODEL=/weights. На CPU используется int8, по умолчанию два потока и одна транскрипция одновременно. В веб-клиенте выберите аудиофайл до 12 MiB и 2 минут, проверьте распознанный текст и нажмите «Разобрать».

**English.** Enable the voice profile for local CPU transcription. The first start downloads model weights. Mount a predownloaded model and set WHISPER_MODEL to its container path for offline use. For an air-gapped installation also prebuild and transfer the container images. Runtime internet access is only needed for optional Telegram.

## Telegram

Создайте бота через BotFather. Укажите TELEGRAM_TOKEN, TELEGRAM_USERS (числовые Telegram user ID через запятую) и BOT_LANG=ru или en. Выполните `docker compose up -d`. Нужен исходящий HTTPS к Telegram. Бот обрабатывает только личные сообщения пользователей из allowlist. Текст и голос в этом канале проходят через Telegram. Входящие порты и webhook не требуются.

**English.** Configure the bot token, comma-separated allowed numeric user IDs, and bot language. Send text or a voice note. Use /list, /shopping, /expire, /cancel or the exact /confirm command under the preview. Each chat holds its latest draft. Repeating a confirmation does not repeat the change.

## Эксплуатация / Operations

```sh
docker compose ps
docker compose logs --tail=100 app
curl -fsS http://127.0.0.1:8080/health
docker compose exec -T db pg_dump -U ailist -Fc ailist > household.dump
```

To restore into a **fresh** instance, start only the database, wait for readiness, import the dump and start the app:

```sh
docker compose up -d --wait db
docker compose exec -T db pg_restore -U ailist -d ailist --single-transaction < household.dump
docker compose up -d --build --wait
```

Keep .env private and back up the database. The generated database password uses URL-safe hex. Changing POSTGRES_PASSWORD after initialization requires rotating the password in PostgreSQL as well. Stock and bot state survive container restarts. To update, back up, check out the chosen version, then rebuild with the same Compose project name and volumes. Include --profile voice if used.

## Проверки / Development

```sh
go vet ./...
go test -race ./...
(cd web && npm ci && npm run check && npm run build)
```

Set TEST_DATABASE_URL to a **disposable database** to run PostgreSQL integration tests (they truncate application tables). Tests cover replay, rollback, concurrent deductions, transfer, expiry, shopping and model/Telegram contracts. CI also builds containers, signs in through Chromium, enters stock, checks history, switches language and verifies persistence after app restart. The release job runs only after verification.

## Исправить позицию / Edit one draft row (v0.2.0)

В веб-интерфейсе нажмите **Исправить** у нужной позиции. Можно изменить любое поле операции. **Сохранить строку** вернёт к просмотру всего черновика, **Отменить правку** восстановит строку. Кнопка **Подтвердить** запишет весь пакет.

В Telegram нажмите **✎ 3**, если ошибочна третья позиция. Ответьте именно на запрос бота, например `помидоры | 2 | pcs`. Можно использовать десятичную запятую. Действие, категория, место, срок и остальные строки сохраняются. Подтвердите обновлённый черновик кнопкой внизу. Кнопки подтверждения из более ранних версий черновика устаревают.

**English.** Select **Edit row** in the web preview, update the fields, then **Save row** or **Discard edit**. In Telegram tap the numbered pencil and reply directly to the bot prompt with `name | quantity | unit`. Review the revised batch and tap **Confirm**. Edits are local and require no further model calls. Existing v0.1 Telegram drafts can still be confirmed by command.

### Обновление с v0.1.0

```sh
docker compose exec -T db pg_dump -U ailist -Fc ailist > ailist-before-v0.2.0.dump
git fetch --tags
git checkout v0.2.0
docker compose up -d --build --wait
```

Если используется локальный Whisper, добавьте `--profile voice` после `docker compose`. Сохраняйте те же каталог проекта, тома и .env. Для этой версии миграция таблиц не требуется.

## Пороги и покупки / Replenishment (v0.3.0)

В разделе **Запасы** нажмите **Порог покупки** рядом с товаром. Введите минимум и цель в единицах этой позиции. Например, порог 1 кг, цель 4 кг. При суммарном остатке 0,5 кг раздел **Купить** и команда Telegram `/shopping` предложат 3,5 кг. При остатке ровно 1 кг предложат 3 кг. Учитываются все места и партии с тем же названием и единицей. Килограммы и граммы считаются отдельно. Кнопка **Снять порог** возвращает правило по умолчанию: показать товар при нулевом остатке.

Нажмите **Купил**, при необходимости исправьте количество в черновике и подтвердите. При покупке 3 кг дома станет 3,5 кг. Новая партия получает пустой срок годности. Если у товара одно место хранения, оно подставляется автоматически, иначе место останется пустым. Место и срок можно указать в веб-черновике. Для товара без цели предлагается редактируемый приход в одну единицу. В Telegram можно сузить список командой `/shopping карто`.

**English.** Set the minimum and target using **Reorder level** beside a stock row. At or below the minimum, the Shopping tab suggests the target minus total stock across locations. Tap **Bought**, edit the actual quantity if needed, then confirm the addition. Both the shopping list and the purchase workflow work without an LLM.

### Обновление с v0.2.0

Запускайте в прежнем каталоге с прежним .env и томами:

```sh
docker compose exec -T db pg_dump -U ailist -Fc ailist > ailist-before-v0.3.0.dump
git fetch --tags
git checkout v0.3.0
docker compose up -d --build --wait
```

Для Whisper включите `--profile voice`. Новые таблицы создаются при старте. Существующим товарам можно назначать пороги постепенно.

## Ежедневная сводка в Telegram / Daily expiry digest (v0.4.0)

В личном чате отправьте `/digest 09:00`, чтобы каждый день получать сводку в 09:00 по Москве (UTC+3). Другая команда с временем меняет расписание. `/digest` показывает настройки, `/digest off` отключает сводку. По умолчанию подписка выключена.

Бот берёт текущие положительные остатки из выборки `/expire`: просроченные партии и партии со сроком в ближайшие семь дней включительно. При пустом списке бот молчит. После простоя он проверяет текущий день, если время отправки уже наступило. Дата попытки сохраняется перед отправкой: перезапуск не дублирует сводку, но при сбое доставки сообщение за этот день может быть пропущено.

**English.** Send `/digest HH:MM` in a private chat to subscribe or change the delivery time (Moscow, UTC+3), `/digest` to view settings, or `/digest off` to unsubscribe. The bot sends at most one nonempty expiry summary per chat per day. Delivery failures may skip that day. No LLM is required.

Для обновления с v0.3.0 сделайте резервную копию PostgreSQL, выполните `git fetch --tags`, `git checkout v0.4.0` и `docker compose up -d --build --wait` в прежнем каталоге с прежними томами и .env. Для Whisper добавьте `--profile voice` после `docker compose`. Таблица настроек создаётся при старте.
