# poe2-craft-mcp

Локальный MCP-сервер (Go, stdio) для расчёта крафта в Path of Exile 2.
Claude переводит запрос в параметры, а все вероятности и цены считает этот сервер.

## Инструменты

| Tool | Что делает |
|---|---|
| `data_info` | версия данных, путь к файлу весов, список орбов и методов, лиги poe.ninja |
| `find_base` | поиск базы по части английского названия: класс, теги, лимиты аффиксов |
| `mod_pool` | префиксы и суффиксы базы на нужном ilvl: тип, тиры (1 = лучший), mod_id, вес, доля в пуле |
| `chance` | вероятность получить все целевые моды за один прогон шагов и ожидаемое число попыток |
| `simulate` | Монте-Карло: шаги, затем спам одного орба (например chaos) до попадания |
| `expected_cost` | ожидаемый расход орбов и цена в exalted, divine и chaos по ценам poe.ninja |

Свойства предмета, которые добавляют теги модов (например, Марксман в 0.5), передаются в `extra_tags`: `["marksman"]`. Это открывает пул модов этого свойства поверх модов базы.

Цели задаются как `{"type": "MovementVelocity", "min_tier": 2}`. Тип берётся из `mod_pool`, а `min_tier` — худший допустимый тир (1 = лучший).

Орбы: `transmute`, `augment`, `regal`, `exalt`, `chaos` (удаляет случайный мод и добавляет новый), `alchemy`, у каждого есть варианты `greater_` и `perfect_`.
Методы-шорткаты: `transmute`, `transmute_aug`, `trans_aug_regal`, `alchemy`.

## Важно: веса оценочные

В данных клиента PoE2 нет настоящих весов модов: у всех аффиксов в RePoE вес 0 или 1.
Поэтому сервер по умолчанию оценивает веса по уровню мода: чем выше тир, тем реже он выпадает (см. `level_brackets`).
Это допущение, а не данные игры, и каждый ответ помечает его в `meta.weights`.

Известные веса (например, вручную с poe2db или Craft of Exile) можно записать в `weights.json`:

- по умолчанию это `%APPDATA%\poe2-craft-mcp\weights.json`; другой путь задаётся через `POE2_CRAFT_WEIGHTS`;
- формат описан в `weights.example.json`: `level_brackets`, `type_multipliers` (множитель на всё семейство) и `mods` (точный вес по mod_id);
- файл перечитывается при каждом вызове, перезапуск не нужен.

Минимальный уровень модов у Greater/Perfect-орбов (Transmute/Aug: 55 и 70; Regal/Exalt/Chaos: 35 и 50) в экспорте данных отсутствует.
Он задан в `internal/craft/currency.go`, и после патча его стоит сверить с игрой.

## Данные и цены

- Моды и базы берутся из RePoE fork для PoE2 (`repoe-fork.github.io/poe2`) и кешируются на сутки в `%LOCALAPPDATA%\poe2-craft-mcp`. Если сети нет, используется старый кеш.
- Цены берутся из документированного API poe.ninja (`/poe2/api/economy/...`): кеш 15 минут, повторная проверка через ETag. Лига по умолчанию — первая из списка poe.ninja.
- Чтобы указать контакт в User-Agent, задайте `POE2_CRAFT_CONTACT`.

## Сборка и подключение

```powershell
go install github.com/razor35383/poe2-craft-mcp/cmd/poe2-craft-mcp@latest
```

Бинарник появится в `%USERPROFILE%\go\bin\poe2-craft-mcp.exe`. Из исходников: `go install ./cmd/poe2-craft-mcp`.

Claude Code:

```powershell
claude mcp add poe2-craft -- %USERPROFILE%\go\bin\poe2-craft-mcp.exe
```

Claude Desktop (`claude_desktop_config.json`):

```json
{ "mcpServers": { "poe2-craft": { "command": "C:\\Users\\<you>\\go\\bin\\poe2-craft-mcp.exe" } } }
```

## Тесты

```powershell
go test ./...
```

Тесты проверяют пул, тиры, transmute/aug, chaos и Greater-орбы на синтетических модах, где ответ считается вручную.
С реальными данными тест запускается так: `$env:POE2_CRAFT_LIVE=1; go test ./internal/craft -run TestRealData -v`.

## Вне первой версии

Essence, omens, desecration/abyss, fracturing, catalysts, runes. Поле `game` в данных уже есть.
