package bmatrix

import (
	"context"
	"io"
	"testing"

	"github.com/matterbridge-org/matterbridge/bridge"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

const (
	testBot    = id.UserID("@bot:example.org")
	testAnn    = id.UserID("@ann:example.org")
	testRoom   = id.RoomID("!room:example.org")
	testTarget = id.EventID("$message")
)

func newReactionTestBridge() (*Bmatrix, chan config.Message) {
	logger := logrus.New()
	logger.SetOutput(io.Discard)

	var br bridge.Bridge

	br.Account, br.Log = "matrix.test", logrus.NewEntry(logger)

	var cfg bridge.Config

	cfg.Bridge, cfg.Remote = &br, make(chan config.Message, 1)

	b, _ := New(&cfg).(*Bmatrix)
	b.UserID = testBot
	b.RoomMap[testRoom] = "general"

	return b, cfg.Remote
}

func newReactionEvent(sender id.UserID, reactionID id.EventID) *event.Event {
	var content event.ReactionEventContent

	content.RelatesTo.SetAnnotation(testTarget, "👍")

	var ev event.Event

	ev.Type, ev.Sender, ev.RoomID, ev.ID = event.EventReaction, sender, testRoom, reactionID
	ev.Content.Parsed = &content

	return &ev
}

func newRedaction(redacts id.EventID) *event.Event {
	var ev event.Event

	ev.Type, ev.Sender, ev.RoomID, ev.Redacts = event.EventRedaction, testAnn, testRoom, redacts

	return &ev
}

func TestHandleReactionEvent(t *testing.T) {
	b, remote := newReactionTestBridge()

	b.handleReactionEvent(context.Background(), newReactionEvent(testBot, "$ours"))
	assert.Empty(t, remote, "the bot's own reactions are not forwarded")

	b.handleReactionEvent(context.Background(), newReactionEvent(testAnn, "$reaction"))

	if !assert.Len(t, remote, 1) {
		return
	}

	msg := <-remote
	assert.Equal(t, config.EventReactionAdd, msg.Event)
	assert.Equal(t, testTarget.String(), msg.ID, "the ID is the message reacted to")
	assert.Equal(t, "👍", msg.Text)
	assert.Equal(t, testAnn.String(), msg.UserID)
	assert.Equal(t, "general", msg.Channel)

	// Removing the reaction redacts the reaction event.
	assert.True(t, b.handleReactionRedaction(newRedaction("$reaction")))

	if !assert.Len(t, remote, 1) {
		return
	}

	msg = <-remote
	assert.Equal(t, config.EventReactionRemove, msg.Event)
	assert.Equal(t, testTarget.String(), msg.ID)
	assert.Equal(t, testAnn.String(), msg.UserID, "the removal comes from whoever reacted")

	assert.False(t, b.handleReactionRedaction(newRedaction("$reaction")), "a reaction is removed once")
	assert.False(t, b.handleReactionRedaction(newRedaction("$other")), "other redactions stay deletions")
}
