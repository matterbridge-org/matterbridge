TODO: is this information up to date?

See [here](https://core.telegram.org/bots#6-botfather) and [here](https://www.linkedin.com/pulse/telegram-bots-beginners-marco-frau).

**Sequence within a BotFather chat:**

> **You**: /setprivacy
>
> **BotFather**: Choose a bot to change group messages settings.
>
> **You**: @your_name_bot
>
> **BotFather**: 'Enable' - your bot will only receive messages that either start with the '/' symbol or mention the bot by username.
>
> - 'Disable' - your bot will receive all messages that people send to groups.
> - Current status is: ENABLED
>
> **You**: Disable
>
> **BotFather**: Success! The new status is: DISABLED. /help

(copied from [this stack overflow answer](https://stackoverflow.com/a/45441585))

## Tutorial

This basic example will guide you through getting started on your first Telegram bridge.

- Create your bot and retrieve your API token.
- Make sure to disable privacy mode.
- Get API credentials from my.telegram.org.
- Add the bot to your Telegram group
- Set up the Matterbridge configuration.

### 1. Speak to the BotFather

Message the [BotFather](https://t.me/BotFather) bot and run the `/newbot` command to get started. Once you pick a name it will provide you with a `token` for your bot.

#### Disable bot privacy

> **You**: /setprivacy
>
> **BotFather**: Choose a bot to change group messages settings.
>
> **You**: @your_name_bot
>
> **BotFather**: 'Enable' - your bot will only receive messages that either start with the '/' symbol or mention the bot by username.
>
> - 'Disable' - your bot will receive all messages that people send to groups.
> - Current status is: ENABLED
>
> **You**: Disable
>
> **BotFather**: Success! The new status is: DISABLED. /help

Now add this newly created bot to the Telegram chat you're trying to bridge.

### 2. Get API credentials

matterbridge talks to Telegram over MTProto, which needs API credentials as well as the
bot token. Log in at <https://my.telegram.org> with any Telegram account, open "API
development tools" and create an application. Note its "App api_id" and "App api_hash".
matterbridge only logs in as the bot, never as that account.

### 3. Add your config to Matterbridge

Here is an example gateway bridging `Discord`<>`Telegram` which should be placed in your `matterbridge.toml` (or equivalent)

```toml
# /
# SERVERS
# /
[telegram]
    [telegram.mytelegram]
        Token="your_token_from_botfather"
        ApiID=1234567 # App api_id from my.telegram.org
        ApiHash="your_api_hash" # App api_hash from my.telegram.org
        SessionFile="/var/lib/matterbridge/telegram.session" # Keeps the bot's login between starts
        RemoteNickFormat="<{NICK}> " # How your message will be formatted when bridged.
        MessageFormat="HTMLNick"
        QuoteFormat="{MESSAGE} (re @{QUOTENICK}: {QUOTEMESSAGE})"
        QuoteLengthLimit=46 # Truncate long quotes to prevent spammy bridged messages
        IgnoreMessages="^/" # Don't bridge bot commands (as the responses will not be bridged)

# /
# GATEWAYS
# /
[[gateway]]
name="YourUniqueGateWayName"
enable=true

    [[gateway.inout]]
    account="telegram.mytelegram"
    channel="-100xxx"

    [[gateway.inout]]
    account="discord.mydiscord"
    channel="channel-name"
```

> See all possible settings in [settings.md](settings.md)

The easiest way to retrieve your channel id is to post `/chatId` in the chat once
matterbridge runs: the bot replies with it. You can also navigate to https://web.telegram.org/ and copy the numbers at the end of the hyperlink into the `xxx` position in the example snippet above.

To add more nodes to this bridge, you simply need to add additional `[[gateway.inout]]` fields.

Make sure to test your config with the `-debug` flag after each change.

For limitations and common problems, see the FAQ in [README.md](README.md).
