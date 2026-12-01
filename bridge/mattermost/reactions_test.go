package bmattermost

import (
	"encoding/json"
	"io"
	"testing"

	"github.com/kyokomi/emoji/v2"
	"github.com/matterbridge-org/matterbridge/bridge"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/matterbridge-org/matterbridge/bridge/helper"
	"github.com/matterbridge/matterclient"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
)

const (
	testBotID   = "bot"
	testUserID  = "ann"
	testChannel = "channel"
	testPost    = "post"
)

func newReactionTestBridge() *Bmattermost {
	logger := logrus.New()
	logger.SetOutput(io.Discard)

	var br bridge.Bridge

	br.Account, br.Log = "mattermost.test", logrus.NewEntry(logger)
	br.Config = config.NewConfigFromString(logger, []byte("[mattermost.test]\nReactions=true\n"))

	var cfg bridge.Config

	cfg.Bridge = &br

	b, _ := New(&cfg).(*Bmattermost)

	var user model.User

	user.Id = testBotID

	var mc matterclient.Client

	mc.User = &user
	b.mc = &mc

	var channel config.ChannelInfo

	channel.Name = "ID:" + testChannel
	b.channelInfoMap[channel.Name] = &channel

	return b
}

func newReactionMessage(t *testing.T, eventType model.WebsocketEventType, user, emojiName string) *matterclient.Message {
	t.Helper()

	var reaction model.Reaction

	reaction.UserId, reaction.PostId, reaction.EmojiName, reaction.ChannelId = user, testPost, emojiName, testChannel

	data, err := json.Marshal(&reaction)
	assert.NoError(t, err)

	var message matterclient.Message

	message.Raw = model.NewWebSocketEvent(eventType, "", testChannel, "", nil, "")
	message.Raw = message.Raw.SetData(map[string]any{"reaction": string(data)})

	return &message
}

func TestHandleReaction(t *testing.T) {
	b := newReactionTestBridge()

	msg := b.handleReaction(newReactionMessage(t, model.WebsocketEventReactionRemoved, testUserID, "+1_medium_skin_tone"))
	if assert.NotNil(t, msg) {
		assert.Equal(t, config.EventReactionRemove, msg.Event)
		assert.Equal(t, testPost, msg.ID)
		assert.Equal(t, testUserID, msg.UserID)
		assert.Equal(t, "ID:"+testChannel, msg.Channel)
		assert.Equal(t, "+1::skin-tone-4", msg.Text, "skin tones are written the way the gateway reads them")
	}

	assert.Nil(t, b.handleReaction(newReactionMessage(t, model.WebsocketEventReactionAdded, testBotID, "+1")),
		"the bot's own reactions are ignored")
	assert.Nil(t, b.handleReaction(newReactionMessage(t, model.WebsocketEventReactionAdded, testUserID, "partyparrot")),
		"custom emoji are ignored")
}

// Every emoji Mattermost gets a name for must come back as the same emoji.
func TestMattermostEmojiNameRoundTrip(t *testing.T) {
	for _, char := range emoji.CodeMap() {
		normalised, ok := helper.NormalizeEmoji(char)
		if !ok {
			continue
		}

		name := mattermostEmojiName(normalised)
		if name == "" {
			continue
		}

		assert.Truef(t, model.IsSystemEmojiName(name), "%s is not a Mattermost name", name)

		back, ok := helper.NormalizeEmoji(gatewayEmojiName(name))
		assert.Truef(t, ok, "%s not understood by the gateway", name)
		assert.Equalf(t, normalised, back, "%s changed into another emoji", name)
	}
}

func TestOnlyReactionsChanged(t *testing.T) {
	b := newReactionTestBridge()

	edit := func(text string, hasReactions bool) *matterclient.Message {
		var post model.Post

		post.Id, post.HasReactions = testPost, hasReactions

		var message matterclient.Message

		message.Raw = model.NewWebSocketEvent(model.WebsocketEventPostEdited, "", testChannel, "", nil, "")
		message.Post, message.Text = &post, text

		return &message
	}

	assert.True(t, b.onlyReactionsChanged(edit("hello", true)), "unknown posts with reactions keep the old rule")
	assert.False(t, b.onlyReactionsChanged(edit("hello", false)), "unknown posts without reactions are edits")

	b.rememberPostText(edit("hello", false))
	assert.True(t, b.onlyReactionsChanged(edit("hello", true)), "same text: only the reactions changed")
	assert.False(t, b.onlyReactionsChanged(edit("hello again", true)), "new text: a real edit")
}
