package btelegrammt

import (
	"testing"

	"github.com/gotd/td/tg"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// editBridge returns a test bridge whose gateway channel can be read.
func editBridge(settings string) *Btelegrammt {
	b := newTestBridge(settings)
	b.Remote = make(chan config.Message, 4)

	return b
}

// received returns what the bridge sent to the gateway so far.
func received(b *Btelegrammt) []config.Message {
	var messages []config.Message

	for len(b.Remote) > 0 {
		messages = append(messages, <-b.Remote)
	}

	return messages
}

func TestRelayEdit(t *testing.T) {
	b := editBridge("EditSuffix=\" (edited)\"\n")
	e := testEntities()
	inTopic := testMessage(&tg.PeerChannel{ChannelID: testChannelID}, &tg.PeerUser{UserID: testUserID}, "hello")
	inTopic.ReplyTo = &tg.MessageReplyHeader{ForumTopic: true, ReplyToMsgID: 2}

	b.relayEdit(t.Context(), e, inTopic)
	assert.Empty(t, received(b), "an edit of a message not bridged since the start isn't bridged")

	b.relay(t.Context(), e, inTopic)
	require.Len(t, received(b), 1)

	b.relayEdit(t.Context(), e, inTopic)
	assert.Empty(t, received(b), "an edit with unchanged text, a reaction, isn't bridged")

	edited := *inTopic
	edited.Message = "hello again"
	b.relayEdit(t.Context(), e, &edited)

	if sent := received(b); assert.Len(t, sent, 1, "a changed text is bridged") {
		assert.Equal(t, "hello again (edited)", sent[0].Text, "with EditSuffix")
		assert.Equal(t, "4", sent[0].ID, "with the ID of the edited message")
		assert.Equal(t, "-1005643173600/2", sent[0].Channel)
	}

	b.relayEdit(t.Context(), e, &edited)
	assert.Empty(t, received(b), "the same edit again isn't bridged")

	noTopic := edited
	noTopic.ReplyTo = nil
	noTopic.Message = "third"
	b.relayEdit(t.Context(), e, &noTopic)
	assert.Len(t, received(b), 1, "a message is known by its chat and ID, whatever its topic")

	disabled := editBridge("EditDisable=true\n")
	disabled.relay(t.Context(), e, inTopic)
	received(disabled)
	disabled.relayEdit(t.Context(), e, &edited)
	assert.Empty(t, received(disabled), "EditDisable stops edits")
}

func TestEditRequest(t *testing.T) {
	b := newTestBridge("MessageFormat=\"MarkdownV2\"\n")

	req, err := b.editRequest(config.Message{ID: "17", Username: "*joe* ", Text: "new"})
	require.NoError(t, err)
	assert.Equal(t, 17, req.ID)
	assert.Equal(t, "joe new", req.Message, "an edit is formatted as a new message")
	assert.Equal(t, []tg.MessageEntityClass{&tg.MessageEntityBold{Offset: 0, Length: 3}}, req.Entities)

	_, err = b.editRequest(config.Message{ID: "x", Text: "new"})
	assert.Error(t, err, "an edit needs a Telegram message ID")
}
