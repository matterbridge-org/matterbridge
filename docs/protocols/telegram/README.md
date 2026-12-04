# Telegram

- Status: Working
- Maintainers: @selfhoster1312
- Features: messages, formatting, replies, edits, deletions, files, reactions, forum topics

Matterbridge connects to Telegram as a bot, over MTProto (Telegram's own client
protocol, the one the Telegram apps use), with the [gotd](https://github.com/gotd/td)
library. A bot over MTProto still needs a bot token, and also needs API credentials
(`ApiID` and `ApiHash`) from <https://my.telegram.org/apps>.

## Configuration

> [!TIP]
> For detailed information about telegram settings, see [settings.md](settings.md)

**Basic configuration example:**

```toml
[telegram.mytelegram]
Token="123456789:Yourtokenhere"
ApiID=1234567
ApiHash="0123456789abcdef0123456789abcdef"
SessionFile="/var/lib/matterbridge/telegram.session"
RemoteNickFormat="({PROTOCOL}) {NICK} "
MessageFormat="HTMLNick"
```

## Moving from the old Telegram bridge

Earlier versions used the Telegram Bot API. The bridge now uses MTProto, which needs a
few changes to existing configurations:

- Add `ApiID` and `ApiHash`. See [How to get the API ID and hash?](#how-to-get-the-api-id-and-hash).
- Add `SessionFile`, so the bot doesn't log in again on every start.
- `Token`, the channel IDs in your gateways (`chatid` and `chatid/topicid`) and the other
  settings stay as they are.
- `UseInsecureURL` does nothing any more: files are always downloaded, and matterbridge
  logs a warning when it is set.

What changes for users:

- Deleted messages are now bridged, both ways. See [Limitations](#limitations).
- Reactions can be bridged with the general `Reactions` setting. See the `Reactions`
  section in [../../settings.md](../../settings.md).
- Strikethrough is now bridged as `~text~`, and nested formatting keeps its place.

## FAQ

### How to get a token for my bot?

See [account.md](account.md)

### How to get the API ID and hash?

MTProto needs API credentials for every connection, even for a bot:

1. Log in at <https://my.telegram.org> with any Telegram account's phone number.
2. Open "API development tools" and create an application. The name and short name can be
   anything.
3. Put "App api_id" in `ApiID` and "App api_hash" in `ApiHash`.

The account is only used to create the credentials: matterbridge logs in as the bot, never
as that account. Keep the hash secret, like the token.

### What is the session file?

After the first login, the bot's MTProto login is saved in `SessionFile`, so later starts
reuse it instead of logging in again. matterbridge creates the file and its folder, with
permissions for the owner only, and warns when the file can be read by other users. The
file gives access to the bot like the token does: keep it private.

Without `SessionFile` the login is kept in memory only, and the bot logs in again on every
start.

A session file belongs to one bot. If you change `Token` to another bot, delete the file
or set another path; matterbridge refuses to start with another bot's session file.

### How to retrieve my Telegram chat ID?

To retrieve your ChatId, you can:

- post `/chatId` in the Telegram chat, and the bot will reply with the ID (in a forum
  topic, with the topic as well)
- from a desktop computer, navigate to your channel, and copy the numbers at the end of the URL
- look for `Channel:"-XXXXXXX"` in `config.Message` in matterbridge debug log (where `-XXXXXXX` is your ChatId)

The IDs are the same as in the Bot API: supergroups and channels start with `-100`,
basic groups are other negative numbers. See also the FAQ answer about forum topics.

### Does matterbridge support Telegram channels?

"Channels" in telegram are read-only chatrooms where only admin can post. Adding a bot to
a channel requires giving it administrator rights. Messages posted in a channel are
bridged with the channel's name (or the post's author signature) as the nick.

### Why can't I invite my bot into my channel?

As of September 2025, the Telegram web interface is bugged and will silently error when trying to invite a bot into a (read-only) channel as an ordinary member.

Maybe adding it as an administrator directly works. Adding it from the mobile application works (it will prompt to make the bot administrator instead).

### Limitations

- Telegram tells bots about deletions in supergroups and channels late: a deletion
  arrives with the chat's next message or other update, not when it happens. In basic
  groups deletions arrive at once.
- Only deletions, edits and reactions of messages bridged since matterbridge started can
  be bridged.
- When a message with several files (an album) is deleted in another chat, only the first
  of its Telegram messages is deleted.
- The bot must be an admin of the chat to see reactions, and can show only one reaction
  per message.

### Matterbridge is not relaying messages from Telegram

See

- <https://core.telegram.org/bots#privacy-mode>
- <https://github.com/yagop/node-telegram-bot-api/issues/174#issuecomment-244632667>

If your bot is not getting messages:

Disable privacy mode with @Botfather.

- Go to [BotFather](https://t.me/botfather) send /setprivacy.
- Select the username of the bot.
- Select Disable.
- Kick bot from chat if it's already in it.
- Invite bot to chat.

The order is important.

### Matterbridge is not relay messages from other bots

> Bots talking to each other could potentially get stuck in unwelcome loops. To avoid this, we decided that bots will not be able to see messages from other bots regardless of mode.

<https://core.telegram.org/bots/faq#why-doesn-39t-my-bot-see-messages-from-other-bots>

### Matterbridge is not relaying images/stickers/files from Telegram

Files from Telegram are downloaded and uploaded to the bridges that support file uploads.
Bridges that don't (IRC, for example) need a [mediaserver](../../advanced/mediaserver.md)
to get a link. Files larger than `MediaDownloadSize` are not downloaded.

### Matterbridge is not relaying messages to Telegram

Did you enable `MessageFormat="HTML"` in your config?  
You could be sending invalid HTML. Set it to `MessageFormat=""`

### Users are shown as "unknown user"

matterbridge shows "unknown user" when Telegram sends a message without its sender.

### How to use MediaConvertTgs with lottie?

This requires the external dependency `lottie`, which can be installed like this:
`pip install lottie cairosvg`
https://github.com/42wim/matterbridge/issues/874

Note that if you insist on using an ancient Python version like 3.5, the pip installation is slightly more complicated. Matterbridge expects `lottie_convert.py` to be in your `$PATH`; if that's not already the case, try putting this into your `~/.profile`:
```
PATH=$HOME/.local/bin:$PATH
export PATH
```

If you encounter bugs with this, try to extract the Telegram sticker file and run lottie on it like this:
`lottie_convert.py --input-format lottie file_1234_tgs.webp myoutput.webp`
This might give you additional information about what's going on.

### How to join a topic in a Telegram forum?

What telegram calls a forum is a chatroom which has been split into several sub-rooms, much like a so-called Discord server or a Matrix space.

The easiest way is to post `/chatId` in the topic: the bot replies with the channel to
put in your gateway.

Each topic has an ID, which is visible from the web interface after the usual ChatId. For example, you may see in your URL `/-XXXXXX/Y` where `-XXXXXX` is your ChatId and `Y` is the topic ID.

Specifically when using topics (not normal groups), you need to add `100` between the `-` and the usual ChatId. For example, `-XXXXXX` becomes `-100XXXXXX`. Then you need to add the topic ID, like so: `-100XXXXXXX/Y`.

> [!WARNING]
> **The first topic ("General") is an exception and should not have `/Y` added to the Channel configuration in your gateway. For this topic only, use `-100XXXXXX`.**
