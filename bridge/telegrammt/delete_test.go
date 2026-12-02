package btelegrammt

import (
	"testing"

	"github.com/gotd/td/tg"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/stretchr/testify/assert"
)

func TestRelayDeletes(t *testing.T) {
	b := editBridge("")
	e := testEntities()

	inTopic := testMessage(&tg.PeerChannel{ChannelID: testChannelID}, &tg.PeerUser{UserID: testUserID}, "hello")
	inTopic.ReplyTo = &tg.MessageReplyHeader{ForumTopic: true, ReplyToMsgID: 2}
	inGroup := testMessage(&tg.PeerChat{ChatID: testChatID}, &tg.PeerUser{UserID: testUserID}, "hello")

	b.relayDeletes(&tg.PeerChannel{ChannelID: testChannelID}, []int{inTopic.ID})
	assert.Empty(t, received(b), "a message not bridged since the start")

	b.relay(t.Context(), e, inTopic)
	b.relay(t.Context(), e, inGroup)
	received(b)

	// Both have the same ID: supergroups number their messages on their own.
	b.relayDeletes(&tg.PeerChannel{ChannelID: testChannelID}, []int{inTopic.ID})
	assert.Equal(t, []config.Message{{
		Account: b.Account, Channel: "-1005643173600/2", ID: "4", Event: config.EventMsgDelete,
		Text: config.EventMsgDelete,
	}}, received(b), "the deletion goes to the message's topic")

	b.relayDeletes(nil, []int{inGroup.ID})
	assert.Equal(t, []config.Message{{
		Account: b.Account, Channel: "-5469998695", ID: "4", Event: config.EventMsgDelete,
		Text: config.EventMsgDelete,
	}}, received(b), "a deletion without a chat finds the basic group")

	b.relayDeletes(nil, []int{inGroup.ID})
	assert.Empty(t, received(b), "a message is deleted once")
}

func TestMessageKey(t *testing.T) {
	assert.NotEqual(t, messageKey(&tg.PeerChannel{ChannelID: 1}, 4), messageKey(&tg.PeerChannel{ChannelID: 2}, 4),
		"each supergroup numbers its own messages")
	assert.Equal(t, messageKey(&tg.PeerChat{ChatID: 1}, 4), messageKey(nil, 4),
		"basic groups share one numbering, which deletions use")
	assert.Equal(t, messageKey(&tg.PeerUser{UserID: 1}, 4), messageKey(&tg.PeerChat{ChatID: 2}, 4),
		"private chats too")
}
