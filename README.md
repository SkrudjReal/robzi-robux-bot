<div align="center">

# ✦ Robzi Robux Bot

**24/7 Robux auto-delivery bot for robzi.store via rbxgate, built on Go MTProto (GTG).**

[![Issues](https://img.shields.io/github/issues/SkrudjReal/robzi-robux-bot?style=for-the-badge&color=f0abfc&labelColor=19152e)](https://github.com/SkrudjReal/robzi-robux-bot/issues)
[![Pull requests](https://img.shields.io/github/issues-pr/SkrudjReal/robzi-robux-bot?style=for-the-badge&label=Pull%20requests&color=a5b4fc&labelColor=19152e)](https://github.com/SkrudjReal/robzi-robux-bot/pulls)
[![Stars](https://img.shields.io/github/stars/SkrudjReal/robzi-robux-bot?style=for-the-badge&color=c4b5fd&labelColor=19152e)](https://github.com/SkrudjReal/robzi-robux-bot/stargazers)
[![Forks](https://img.shields.io/github/forks/SkrudjReal/robzi-robux-bot?style=for-the-badge&color=a5b4fc&labelColor=19152e)](https://github.com/SkrudjReal/robzi-robux-bot/forks)

[Quick start](#quick-start) · [Features](#features) · [Architecture](#architecture) · [Deployment](#deployment) · [Report a bug](https://github.com/SkrudjReal/robzi-robux-bot/issues/new)

<sub>Single static Go binary · Low RAM (~45 MB RSS) · Built on GTG MTProto 2.0</sub>

</div>

---

Automated seller fulfillment daemon and minimalist Telegram admin panel for **robzi.store** Robux listings. Polls paid orders, creates hosted delivery links via **rbxgate**, sends login/2FA links to order chats, tracks delivery completion, relists sold items with per-lot tariff control, and computes net profit in real time.

## Features

| | Capability | Details |
| :--- | :--- | :--- |
| ✦ Fulfillment | `robzi.store` + `rbxgate` | 5-second order polling, idempotent order claiming, hosted login/2FA links, and automatic completion messages |
| ◇ Auto-relist | Per-lot & auto-preserve | `По лоту (авто)` remembers active premium vs. free lots, plus 1-tap per-lot tariff overrides (`Премиум` / `Бесплатно` / `Выкл`) |
| ◇ Profit tracking | Live cost & net profit | Auto-calculates US Microsoft Store pack cost, gift-card discount, `rbxgate` fee, and live `robzi.store` premium placement tiers |
| ✧ Buyer confirmation | Custom review prompt | Detects `success` (`confirmed-by-buyer`) and sends an editable final message once (supports `{robux}` placeholder) |
| ◇ Session upkeep | Cookie auto-refresh | Automatically rotates `access_token` via `refresh_token`, pauses on `401/403`, and deletes sensitive messages immediately |
| ⌘ Safety guards | `DRY-RUN` & partial block | Blocks paid premium relisting in `DRY-RUN` and never auto-confirms partial deliveries (`partial_manual`) |
| ✧ Runtime | Go + [GTG](https://github.com/i-execute/GTG) | Single static binary over MTProto 2.0 (Layer 237), ~45 MB RSS, encrypted local session vault |

## Architecture

```mermaid
flowchart LR
    B["Buyer pays on robzi.store"] --> P["PollOnce (5s)"]
    P --> S["Atomic JSON Store (idempotent claim)"]
    S --> R["Auto-relist (free / premium / per-lot)"]
    S --> G["rbxgate hosted order"]
    G --> C["Send login/2FA URL to order chat"]
    G --> D["Poll delivery status"]
    D -->|"completed"| F["Send done message + optional confirm_seller"]
    D -->|"partial"| M["Flag partial_manual + alert admin"]
    P -->|"status = success"| V["Send customizable final review text"]
```

## Quick start

### Prerequisites

- **Go 1.27.4+** (or `GOTOOLCHAIN=auto`)
- Telegram Bot Token (`@BotFather`) and MTProto `TG_API_ID` / `TG_API_HASH` (`https://my.telegram.org`)
- Active `rbxgate.com` API key (`read_write` scope) and seller session cookies from `robzi.store`

### Configure and run

```bash
git clone https://github.com/SkrudjReal/robzi-robux-bot.git
cd robzi-robux-bot
cp .env.example .env
# Edit .env with your BOT_TOKEN, TG_API_ID, TG_API_HASH, BOT_ADMIN_IDS, and RBXGATE_API_KEY
go build -o robzi-robux-bot ./cmd/bot
./robzi-robux-bot
```

**Windows · PowerShell**

```powershell
git clone https://github.com/SkrudjReal/robzi-robux-bot.git
cd robzi-robux-bot
Copy-Item .env.example .env
$env:GOTOOLCHAIN = 'auto'
go build -o robzi-robux-bot.exe ./cmd/bot
.\robzi-robux-bot.exe
```

Open your bot in Telegram, run `/start`, upload `robzi.store` cookies via **Cookies robzi**, verify a test order via **Тест 80 R$ (dry)**, then switch from `DRY-RUN` to `LIVE` in **Настройки**.

<details>
<summary>✧ Environment variables (.env.example)</summary>

| Variable | Default | Purpose |
| :--- | :--- | :--- |
| `BOT_TOKEN` | — | Telegram bot token from `@BotFather` |
| `TG_API_ID` / `TG_API_HASH` | — | Telegram MTProto API credentials |
| `BOT_ADMIN_IDS` | — | Comma-separated Telegram user IDs allowed into the admin panel |
| `RBXGATE_API_KEY` | — | `rbxgate.com` Bearer API key |
| `ROBZI_PAID_STATUSES` | `paid` | Order statuses treated as newly paid on `robzi.store` |
| `ROBUX_DRY_RUN` | `true` | Initial `DRY-RUN` mode (no real purchases or paid premium relists) |
| `ROBUX_AUTO_CONFIRM_SELLER` | `false` | Automatically call `confirm_seller` on full delivery |
| `ROBUX_POLL_INTERVAL` | `5s` | Polling interval for `robzi.store` orders and active deliveries |
| `HTTP_ADDR` | `127.0.0.1:8080` | Local health/metrics server (`/healthz`, `/readyz`, `/metrics`) |

</details>

> [!IMPORTANT]
> Always start in **`DRY-RUN`** mode first and verify your `robzi.store` cookies, lot rules, and `rbxgate` MS account balance before switching to **`LIVE`**. Never run two instances with the same `BOT_TOKEN` and `data/bot-vault.bin` concurrently.

## Deployment

### Linux + PM2

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 GOWORK=off go build -trimpath -ldflags="-s -w" -o robzi-robux-bot ./cmd/bot
pm2 start ./robzi-robux-bot --name robzi-robux-bot --cwd "$(pwd)" --interpreter none --time
pm2 save
```

### Docker

```bash
docker build -t robzi-robux-bot .
docker run -d --name robzi-robux-bot --env-file .env -v "$(pwd)/data:/app/data" robzi-robux-bot
```

## Verification

```bash
go vet ./...
go test -race ./...
go test ./internal/releasecheck/ ./internal/webapp/
```

---

## Attribution & License

Built on top of [i-execute/GTG](https://github.com/i-execute/GTG) and [i-execute/GTG-BotAPI-template](https://github.com/i-execute/GTG-BotAPI-template). See [LICENSE](LICENSE) for license details.

<div align="center">

✦ **Fast fulfillment. Clean telemetry. Minimal footprint.**

</div>
