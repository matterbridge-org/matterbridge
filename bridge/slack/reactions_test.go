package bslack

import (
	"io"
	"testing"

	"github.com/matterbridge-org/matterbridge/bridge"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/sirupsen/logrus"
	"github.com/slack-go/slack"
	"github.com/stretchr/testify/assert"
)

const (
	testBotID   = "UBOT"
	testUserID  = "UANN"
	testChannel = "C1"
)

func newReactionTestBridge(reactions bool) *Bslack {
	logger := logrus.New()
	logger.SetOutput(io.Discard)

	setting := "false"
	if reactions {
		setting = "true"
	}

	var br bridge.Bridge

	br.Account, br.Protocol, br.Log = "slack.test", "slack", logrus.NewEntry(logger)
	br.Config = config.NewConfigFromString(logger, []byte("[slack.test]\nReactions="+setting+"\n"))

	var cfg bridge.Config

	cfg.Bridge = &br

	b := newBridge(&cfg)
	b.actingUserID = testBotID
	b.channels = newChannelManager(br.Log, nil)

	var channel slack.Channel

	channel.ID, channel.Name = testChannel, "general"
	b.channels.channelsByID[channel.ID] = &channel
	b.channels.channelsByName[channel.Name] = &channel

	return b
}

func newReactionEvent(user, itemType string) *slack.ReactionEvent {
	var ev slack.ReactionEvent

	ev.User, ev.Reaction = user, "+1::skin-tone-3"
	ev.Item.Type, ev.Item.Channel, ev.Item.Timestamp = itemType, testChannel, "1700000000.000100"

	return &ev
}

func TestHandleReactionIgnores(t *testing.T) {
	tests := map[string]struct {
		reactions      bool
		user, itemType string
	}{
		"reactions turned off":   {false, testUserID, sMessageItem},
		"the bot's own reaction": {true, testBotID, sMessageItem},
		"reaction on a file":     {true, testUserID, "file"},
	}

	for name, tc := range tests {
		b := newReactionTestBridge(tc.reactions)

		_, err := b.handleReaction(newReactionEvent(tc.user, tc.itemType), config.EventReactionAdd)
		assert.ErrorIsf(t, err, ErrEventIgnored, "case '%s' failed", name)
	}
}

func TestHandleReaction(t *testing.T) {
	b := newReactionTestBridge(true)

	msg, err := b.handleReaction(newReactionEvent(testUserID, sMessageItem), config.EventReactionRemove)
	if !assert.NoError(t, err) {
		return
	}

	assert.Equal(t, config.EventReactionRemove, msg.Event)
	assert.Equal(t, "1700000000.000100", msg.ID, "the ID is the message's timestamp")
	assert.Equal(t, testUserID, msg.UserID)
	assert.Equal(t, "+1::skin-tone-3", msg.Text, "the gateway normalises the name")
	assert.Equal(t, "general", msg.Channel)
}

func TestReactionNames(t *testing.T) {
	b := newReactionTestBridge(true)

	assert.Contains(t, b.reactionNames("👍"), "+1")
	assert.Contains(t, b.reactionNames("👍🏽"), "+1::skin-tone-4", "Slack numbers skin tones from 2")

	b.cache.Add(cReactionName+"👍", "thumbsup")
	assert.Equal(t, []string{"thumbsup"}, b.reactionNames("👍"), "a name Slack accepted is used again")
}
