package btelegrammt

import (
	"testing"

	"github.com/gotd/td/constant"
	"github.com/gotd/td/tg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseChannel(t *testing.T) {
	chat, topic, err := parseChannel("-1005643173600")
	require.NoError(t, err)
	assert.True(t, chat.IsChannel(), "-100<id> is a supergroup or channel")
	assert.Equal(t, int64(testChannelID), chat.ToPlain())
	assert.Equal(t, 0, topic, "no topic without a slash")

	chat, topic, err = parseChannel("-1005643173600/2")
	require.NoError(t, err)
	assert.Equal(t, constant.TDLibPeerID(-1005643173600), chat)
	assert.Equal(t, 2, topic)

	chat, _, err = parseChannel("-5469998695")
	require.NoError(t, err)
	assert.True(t, chat.IsChat(), "-<id> is a basic group")

	for _, bad := range []string{"", "general", "-100x", "-1005643173600/", "-1005643173600/x", "-1005643173600/0"} {
		_, _, err = parseChannel(bad)
		assert.ErrorIsf(t, err, errBadChannel, "%q is refused", bad)
	}
}

// formatted returns the text and entities formatText makes with the given settings.
func formatted(t *testing.T, settings, username, text string) (string, []tg.MessageEntityClass) {
	t.Helper()

	message, entities, err := newTestBridge(settings).formatText(username, text)
	require.NoError(t, err)

	return message, entities
}

func TestFormatText(t *testing.T) {
	text, entities := formatted(t, "", "<b>joe</b> ", "*hi*")
	assert.Equal(t, "<b>joe</b> *hi*", text, "without MessageFormat the text is sent as it is")
	assert.Empty(t, entities)

	text, entities = formatted(t, "MessageFormat=\"HTML\"\n", "<b>joe</b> ", "**hi** <x>")
	assert.Equal(t, "joe hi <x>", text, "HTML: the nick is HTML, the message Markdown with its own HTML escaped")
	assert.Equal(t, []tg.MessageEntityClass{
		&tg.MessageEntityBold{Offset: 0, Length: 3},
		&tg.MessageEntityBold{Offset: 4, Length: 2},
	}, entities)

	text, entities = formatted(t, "MessageFormat=\"HTMLNick\"\n", "<b>joe</b> ", "**hi** <x>")
	assert.Equal(t, "joe **hi** <x>", text, "HTMLNick: only the nick is HTML")
	assert.Equal(t, []tg.MessageEntityClass{&tg.MessageEntityBold{Offset: 0, Length: 3}}, entities)

	text, entities = formatted(t, "MessageFormat=\"Markdown\"\n", "*joe* ", "_hi_")
	assert.Equal(t, "joe hi", text, "Markdown: nick and message are the Bot API's legacy Markdown")
	assert.Equal(t, []tg.MessageEntityClass{
		&tg.MessageEntityBold{Offset: 0, Length: 3},
		&tg.MessageEntityItalic{Offset: 4, Length: 2},
	}, entities)

	text, entities = formatted(t, "MessageFormat=\"MarkdownV2\"\n", "*joe* ", "__hi__")
	assert.Equal(t, "joe hi", text, "MarkdownV2: nick and message are the Bot API's MarkdownV2")
	assert.Equal(t, []tg.MessageEntityClass{
		&tg.MessageEntityBold{Offset: 0, Length: 3},
		&tg.MessageEntityUnderline{Offset: 4, Length: 2},
	}, entities)

	_, _, err := newTestBridge("MessageFormat=\"MarkdownV2\"\n").formatText("", "a.b")
	assert.ErrorIs(t, err, errParseEntities, "text the Bot API would refuse isn't sent")
}
