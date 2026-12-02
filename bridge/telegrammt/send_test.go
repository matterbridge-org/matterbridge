package btelegrammt

import (
	"testing"

	"github.com/gotd/td/constant"
	"github.com/gotd/td/telegram/message/entity"
	"github.com/gotd/td/telegram/message/styling"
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

// styled returns the text and entities a styling option produces.
func styled(t *testing.T, option styling.StyledTextOption) (string, []tg.MessageEntityClass) {
	t.Helper()

	var builder entity.Builder

	require.NoError(t, styling.Perform(&builder, option))

	return builder.Complete()
}

func TestStyledText(t *testing.T) {
	text, entities := styled(t, newTestBridge("").styledText("<b>joe</b> ", "*hi*"))
	assert.Equal(t, "<b>joe</b> *hi*", text, "without MessageFormat the text is sent as it is")
	assert.Empty(t, entities)

	text, entities = styled(t, newTestBridge("MessageFormat=\"HTML\"\n").styledText("<b>joe</b> ", "**hi** <x>"))
	assert.Equal(t, "joe hi <x>", text, "HTML: the nick is HTML, the message Markdown with its own HTML escaped")
	assert.Equal(t, []tg.MessageEntityClass{
		&tg.MessageEntityBold{Offset: 0, Length: 3},
		&tg.MessageEntityBold{Offset: 4, Length: 2},
	}, entities)

	text, entities = styled(t, newTestBridge("MessageFormat=\"HTMLNick\"\n").styledText("<b>joe</b> ", "**hi** <x>"))
	assert.Equal(t, "joe **hi** <x>", text, "HTMLNick: only the nick is HTML")
	assert.Equal(t, []tg.MessageEntityClass{&tg.MessageEntityBold{Offset: 0, Length: 3}}, entities)
}
