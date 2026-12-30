package bslack

import (
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/matterbridge-org/matterbridge/bridge"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/sirupsen/logrus"
	"github.com/slack-go/slack"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testBotID = "B0OURS"

func newTestBslack(t *testing.T) *Bslack {
	t.Helper()

	logger := logrus.New()
	logger.SetOutput(io.Discard)

	br := bridge.New(&config.Bridge{Account: "slack.test"})
	br.Config = config.NewConfigFromString(logger, []byte("[slack.test]\nToken=\"xoxb-test\"\n"))
	br.Log = logrus.NewEntry(logger)

	return newBridge(&bridge.Config{Bridge: br})
}

func TestClipMessage(t *testing.T) {
	const marker = " <clipped message>"

	assert.Equal(t, "short", clipMessage("short", 10, ""))
	assert.Equal(t, strings.Repeat("a", 10), clipMessage(strings.Repeat("a", 10), 10, ""))

	clipped := clipMessage(strings.Repeat("a", 30), 25, "")
	assert.Equal(t, strings.Repeat("a", 25-len(marker))+marker, clipped)
	assert.Len(t, []rune(clipped), 25)

	// Slack counts characters, not bytes: 5000 Japanese characters (15000
	// bytes) fit in a 12000 characters message.
	const nihon = "日本" //nolint:gosmopolitan // multi-byte characters on purpose

	japanese := strings.Repeat(nihon, 2500)
	assert.Equal(t, japanese, clipMessage(japanese, messageLength, ""))

	clipped = clipMessage(strings.Repeat(nihon, 10), 15, "…")
	assert.Equal(t, strings.Repeat(nihon, 7)+"…", clipped)
}

func TestIsOwnMessage(t *testing.T) {
	b := newTestBslack(t)

	ours := &slack.Msg{BotID: testBotID}
	foreign := &slack.Msg{BotID: "B0OTHER", Text: "hello"}
	human := &slack.Msg{User: "U0HUMAN", Text: "hello"}
	withOurBlock := &slack.Msg{Blocks: slack.Blocks{BlockSet: []slack.Block{
		slack.NewRichTextBlock("other"),
		slack.NewMarkdownBlock(b.blockID(), "hello"),
	}}}

	// Before the bot ID is known only the block ID identifies our messages,
	// and a message without bot ID must not match the unknown one.
	assert.False(t, b.isOwnMessage(ours))
	assert.False(t, b.isOwnMessage(human))
	assert.True(t, b.isOwnMessage(withOurBlock))

	b.actingBotID = testBotID
	assert.True(t, b.isOwnMessage(ours))
	assert.False(t, b.isOwnMessage(foreign))
	assert.False(t, b.isOwnMessage(human))
	assert.True(t, b.isOwnMessage(withOurBlock))

	// Our messages coming back are skipped, as edits too.
	assert.True(t, b.skipMessageEvent(ours, &slack.Msg{}))
	assert.True(t, b.skipMessageEvent(&slack.Msg{SubType: sMessageChanged, BotID: testBotID, Text: "edited"},
		&slack.Msg{Text: "before"}))
	assert.False(t, b.skipMessageEvent(human, &slack.Msg{}))
}

func TestPrepareMessageOptionsMarkdown(t *testing.T) {
	b := newTestBslack(t)

	text := "**bold** [link](https://example.com)\n```go\nfmt.Println(1)\n```"
	msg := &config.Message{Text: text, Username: "alice", Account: "slack.test", ParentID: "1700000000.000100"}

	_, values, err := slack.UnsafeApplyMsgOptions("xoxb-test", "C0TEST", "https://slack.test/api/",
		b.prepareMessageOptions(msg)...)
	require.NoError(t, err)

	// The markdown block carries the text untouched, the code fence language
	// is only dropped from the notification fallback.
	assert.JSONEq(t, `[{"type":"markdown","block_id":"`+b.blockID()+`","text":`+jsonString(t, text)+`}]`,
		values.Get("blocks"))
	assert.Equal(t, "**bold** [link](https://example.com)\n```\nfmt.Println(1)\n```", values.Get("text"))
	assert.Equal(t, "alice", values.Get("username"))
	assert.Equal(t, "1700000000.000100", values.Get("thread_ts"))
}

func jsonString(t *testing.T, s string) string {
	t.Helper()

	data, err := json.Marshal(s)
	require.NoError(t, err)

	return string(data)
}
