# Telegram settings

> [!TIP]
> This page contains the details about telegram settings. More general information about telegram support in matterbridge can be found in [README.md](README.md).

## ApiHash

The "App api_hash" of your Telegram API credentials. MTProto needs them even for bots.
See [README.md](README.md#how-to-get-the-api-id-and-hash) to get them. Keep it secret.

- Setting: **REQUIRED**
- Format: *string*
- Example:
  ```toml
  ApiHash="0123456789abcdef0123456789abcdef"
  ```

## ApiID

The "App api_id" of your Telegram API credentials, which goes with `ApiHash`.

- Setting: **REQUIRED**
- Format: *int*
- Example:
  ```toml
  ApiID=1234567
  ```

## SessionFile

The file where the bot's login is saved, so it doesn't log in again on every start.
matterbridge creates it and its folder, readable by the owner only. It gives access to the
bot like the token: keep it private. A session file belongs to one bot: when you change
`Token` to another bot, delete it or set another path. See
[README.md](README.md#what-is-the-session-file).

If it isn't set, the login is kept in memory only, and matterbridge logs a warning.

- Setting: **OPTIONAL**
- Format: *string*
- Example:
  ```toml
  SessionFile="/var/lib/matterbridge/telegram.session"
  ```

## MediaConvertTgs

Convert Tgs (Telegram animated sticker) images to some other file format before upload. See FAQ for setup instructions.

- Setting: **OPTIONAL**, **RELOADABLE**
- Format: *string*
- Possible values:
    - `"png"` (still-image)
    - `"webp"` (animated webp)
- Example:
  ```toml
  MediaConvertTgs="png"
  ```

## MediaConvertWebPToPNG

Convert WebP images to PNG before upload to the media server or other bridges (for compatibility).

- Setting: **OPTIONAL**, **RELOADABLE**
- Format: *boolean*
- Example:
  ```toml
  MediaConvertWebPToPNG=true
  ```

## MessageFormat

TODO: is this only for outgoing messages?

- Setting: **OPTIONAL**, **RELOADABLE**
- Format: *string*
- Possible values:
  - [`"HTML"`](https://core.telegram.org/bots/api#html-style)
  - [`"Markdown"`](https://core.telegram.org/bots/api#markdown-style). Deprecated, does not display links with underscores `_` correctly.
  - [`"MarkdownV2"`](https://core.telegram.org/bots/api#markdownv2-style)
  - `"HTMLNick"`. This only allows HTML for the nick, the message itself will be html-escaped.
- Default: `""`
- Example:
  ```toml
  MessageFormat="MarkdownV2"
  ```

## QuoteDisable

Disable quotes in reply messages. Disable if your destination bridges understand native replies.

- Setting: **OPTIONAL**, **RELOADABLE**
- Format: *boolean*
- Example:
  ```toml
  QuoteDisable=true
  ```

## QuoteFormat

Format quoted/reply messages

- Setting: **OPTIONAL**, **RELOADABLE**
- Format: *string*
- Default: `"{MESSAGE} (re @{QUOTENICK}: {QUOTEMESSAGE})"`
- Example:
  ```toml
  QuoteFormat="{@{QUOTENICK}, {MESSAGE}}"
  ```

## QuoteLengthLimit

Limits {QUOTEMESSAGE} into integer characters specified in this.

TODO: does this cut graphemes or bytes?

- Setting: **OPTIONAL**
- Format: *int*
- Example:
  ```toml
  QuoteLengthLimit=46
  ```

## DisableWebPagePreview

Disables link previews for links in messages

- Setting: **OPTIONAL**, **RELOADABLE**
- Format: *boolean*
- Example:
  ```toml
  DisableWebPagePreview=true
  ```

## Token

The bot's token from BotFather. See [account.md](account.md). matterbridge logs in as
this bot over MTProto, which also needs `ApiID` and `ApiHash`.

- Setting: **REQUIRED**
- Format: *string*
- Example:
  ```toml
  Token="123456789:Yourtokenhere"
  ```

## UseFirstName

If enabled use the "First Name" as username. If this is empty use the Username
If disabled use the "Username" as username. If this is empty use the First Name
If all names are empty, username will be "unknown"

- Setting: **OPTIONAL**, **RELOADABLE**
- Format: *boolean*
- Example:
  ```toml
  UseFirstName=true
  ```

## UseFullName

If enabled use the first and last name as username, when the user has both. Otherwise the
"Username" is used, and if it is empty the First Name.
If all names are empty, username will be "unknown"

- Setting: **OPTIONAL**, **RELOADABLE**
- Format: *boolean*
- Example:
  ```toml
  UseFullName=true
  ```

## UseInsecureURL

Removed: this setting has no effect any more, and matterbridge logs a warning when it is
set. It relayed files as Bot API links that contained the bot's token. MTProto has no file
links, so files are always downloaded.
