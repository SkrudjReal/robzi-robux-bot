# AGENTS.md — GTG Bot Template UI & Architecture Guidelines

This template is designed for AI agents building high-throughput Telegram MTProto 2.0 bots on `github.com/i-execute/GTG` (Layer 236).

## 1. Visual Theme: Minimalist White Adaptive Icons

- **Default look**: clean white minimalist UI using Telegram's adaptive `tgiosicons` pack (`text_color: true`), which renders crisp white on dark themes and adapts cleanly to light themes.
- **Built-in verified white icons**: use `rich.DefaultIcons.*` (`Sparkle`, `Rocket`, `Telegram`, `Shield`, `Terminal`, `Command`, `WebApp`, `Link`, `Search`, `Group`, `User`, `Check`, `Warning`, `Close`, `Delete`, `Settings`, `Refresh`, `Back`, `Wallet`, `TON`, `Gift`, `List`, `Copy`, `Edit`, `Info`, `Help`, `Bot`, `Chat`, `Lock`, `Home`, `Download`, `Folder`).
- **Semantic emoji selection across 1,748 described icons**:
  - In Go code, call `rich.PickWhite("оплата сбп")` / `rich.PickWhite("настройки")` (prefers white adaptive icons by default) or `rich.PickSemantic("github", "SocialEmojis")` when a colored brand/crypto/game icon is explicitly wanted.
  - From the terminal when authoring new handlers, query the embedded catalog directly instead of guessing IDs:
    ```bash
    go run ./cmd/emoji-pick "оплата" "заказы" "обновить" "удалить" "настройки"
    go run ./cmd/emoji-pick -color -pack Crypto_Emoji,TonDiamondsAnimoji "ton" "bitcoin"
    ```
- **Never invent or guess `custom_emoji_id` numbers.** Always pick from `rich.DefaultIcons`, `rich.PickWhite(...)`, or `cmd/emoji-pick`.

## 2. Inline Keyboard Color Restraint Policy

Color on buttons is a **UX hint**, not decoration. Avoid rainbow keyboards.

| Style | Helper | When to use | Max per screen |
| :--- | :--- | :--- | :--- |
| **`StyleDefault`** (neutral) | `NeutralCallback`, `NeutralURL`, `NeutralCopy`, `NeutralSwitchInline` | Default for **70–85%** of buttons: secondary options, "Back", "Settings", "Refresh", "Help", "Language", alternative payment rails | Unlimited |
| **`StyleSuccess`** (green) | `RecommendedCallback`, `RecommendedURL` | Visual hint for the **best / recommended choice** (e.g. "SBP • 0% fee (recommended)") or primary positive confirmation ("Pay", "Confirm", "Start") | **1** |
| **`StylePrimary`** (blue) | `PrimaryCallback`, `PrimaryWebApp` | Single primary navigation CTA ("Open Mini App", "Continue"). Skip if the screen already has a green `StyleSuccess` focal button | **0–1** |
| **`StyleDanger`** (red) | `DangerCallback` | Destructive actions or cancel/stop only ("Delete", "Cancel", "Stop", "Reset") | Only where needed |

Always finish menus with `kb.EnforceRestraint(1)` (or `2` at most) so color accents stay disciplined.

### Reference payment menu pattern
```go
kb := rich.NewKeyboard().
    Row(rich.RecommendedCallback("СБП • 0% (выгоднее)", "pay:sbp", rich.DefaultIcons.Wallet.ID)).
    Row(rich.NeutralCallback("CryptoBot • 3%", "pay:cb", rich.DefaultIcons.TON.ID)).
    Row(rich.NeutralCallback("XRocket • 1.5%", "pay:xr", rich.DefaultIcons.Rocket.ID)).
    Row(rich.NeutralCallback("Назад", "menu:start", rich.DefaultIcons.Back.ID)).
    EnforceRestraint(1)
```

## 3. Layer 236 MTProto Rules

- Inside `InputRichMessage`, use `pageBlockHeading1`..`pageBlockHeading6` (never `pageBlockTitle`/`Subtitle`/`Header`), keep `message: ""` when `rich_message` is set, and use `pageBlockThinking` only inside `inputSendMessageRichMessageDraftAction`.
- Never place `keyboardButtonWebView` (`WebAppButton`) inside inline query result `reply_markup` (`BUTTON_TYPE_INVALID`); use `URLButton` inside the card and `switch_webview` on `messages.setInlineBotResults`.
- Keep `managed.KeepAlive(..., 40*time.Second)` active and never call `auth.importBotAuthorization` when the existing vault already passes `users.getUsers`.
