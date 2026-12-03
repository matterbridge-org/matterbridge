package btelegrammt

import (
	"testing"

	"github.com/gotd/td/tg"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/matterbridge-org/matterbridge/bridge/helper"
	"github.com/stretchr/testify/assert"
)

const (
	thumbsUp = "\U0001F44D"
	grin     = "\U0001F601"
	heart    = "\U00002764"
)

func reactionUpdate(peer tg.PeerClass, actor int64, old, current []tg.ReactionClass) *tg.UpdateBotMessageReaction {
	var u tg.UpdateBotMessageReaction

	u.Peer, u.MsgID, u.Actor = peer, 4, &tg.PeerUser{UserID: actor}
	u.OldReactions, u.NewReactions = old, current

	return &u
}

func emojiReactions(emoji ...string) []tg.ReactionClass {
	reactions := make([]tg.ReactionClass, 0, len(emoji))
	for _, e := range emoji {
		reactions = append(reactions, &tg.ReactionEmoji{Emoticon: e})
	}

	return reactions
}

func eventsOf(messages []config.Message) []string {
	events := make([]string, 0, len(messages))
	for _, m := range messages {
		events = append(events, m.Event+" "+m.Text)
	}

	return events
}

func TestReactionEvents(t *testing.T) {
	b := editBridge("")
	b.selfID = 1
	e := testEntities()
	peer := &tg.PeerChannel{ChannelID: testChannelID}

	assert.Empty(t, b.reactionEvents(e, reactionUpdate(peer, testUserID, nil, emojiReactions(thumbsUp))),
		"a message not bridged since the start")

	// A message the bridge sent into a topic.
	b.rememberSent("-1005643173600/2", "4")

	added := b.reactionEvents(e, reactionUpdate(peer, testUserID, nil, emojiReactions(thumbsUp)))
	if assert.Len(t, added, 1) {
		assert.Equal(t, "-1005643173600/2", added[0].Channel, "the reaction goes to the message's topic")
		assert.Equal(t, "4", added[0].ID)
		assert.Equal(t, testUsername, added[0].Username)
	}

	assert.Equal(t, []string{config.EventReactionRemove + " " + thumbsUp, config.EventReactionAdd + " " + grin},
		eventsOf(b.reactionEvents(e, reactionUpdate(peer, testUserID, emojiReactions(thumbsUp), emojiReactions(grin)))),
		"a changed reaction is a removal and an addition")

	custom := append(emojiReactions(thumbsUp), &tg.ReactionCustomEmoji{DocumentID: 1})
	assert.Equal(t, []string{config.EventReactionAdd + " " + thumbsUp},
		eventsOf(b.reactionEvents(e, reactionUpdate(peer, testUserID, nil, custom))), "custom emoji aren't bridged")

	assert.Empty(t, b.reactionEvents(e, reactionUpdate(peer, b.selfID, nil, emojiReactions(thumbsUp))),
		"the bot's own reactions aren't bridged")
}

func TestReactionsSetting(t *testing.T) {
	b := editBridge("")
	b.rememberSent("-1005643173600/2", "4")

	err := b.handleBotMessageReaction(t.Context(), testEntities(),
		reactionUpdate(&tg.PeerChannel{ChannelID: testChannelID}, testUserID, nil, emojiReactions(thumbsUp)))
	assert.NoError(t, err)
	assert.Empty(t, received(b), "reactions are only bridged with Reactions set")
}

func TestTelegramReaction(t *testing.T) {
	for _, emoji := range reactionEmoji {
		normalized, ok := helper.NormalizeEmoji(emoji)
		assert.True(t, ok, "%q is a standard emoji the gateway passes on", emoji)

		sent, ok := telegramReaction(normalized)
		assert.True(t, ok, "%q as the gateway sends it", emoji)
		assert.Equal(t, emoji, sent, "in Telegram's form")

		sent, ok = telegramReaction(helper.QualifyEmoji(normalized))
		assert.True(t, ok, "%q with variation selectors", emoji)
		assert.Equal(t, emoji, sent, "in Telegram's form")
	}

	_, ok := telegramReaction("\U0001F986")
	assert.False(t, ok, "an emoji Telegram doesn't offer")
}

func TestSendReactionSkipsOtherEmoji(t *testing.T) {
	b := newTestBridge("")

	var msg config.Message

	msg.Channel, msg.ID, msg.Event, msg.Text = "-1005643173600/2", "4", config.EventReactionAdd, "\U0001F986"

	// Not connected: anything reaching Telegram would fail.
	err := b.sendReaction(t.Context(), msg)
	assert.NoError(t, err)

	msg.Text = heart
	shown, changed := b.reactions.Update(msg.Channel+" "+msg.ID, msg.Text, true)
	assert.Equal(t, heart, shown, "the skipped emoji wasn't recorded as shown")
	assert.True(t, changed)
}
