package bwhatsapp

import (
	"io"
	"testing"

	lru "github.com/hashicorp/golang-lru/v2"
	"github.com/matterbridge-org/matterbridge/bridge"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

func newReactionTestBridge() (*Bwhatsapp, chan config.Message) {
	logger := logrus.New()
	logger.SetOutput(io.Discard)

	var br bridge.Bridge

	br.Account, br.Log = "whatsapp.test", logrus.NewEntry(logger)
	br.Config = config.NewConfigFromString(logger, []byte("[whatsapp.test]\nReactions=true\n"))

	var cfg bridge.Config

	cfg.Bridge, cfg.Remote = &br, make(chan config.Message, 2)

	var b Bwhatsapp

	b.Config = &cfg
	b.reactions, _ = lru.New[string, string](10)

	return &b, cfg.Remote
}

func newReaction(emoji string) *events.Message {
	participant, id, fromMe := "111@s.whatsapp.net", "MSG", false

	var key waCommon.MessageKey

	key.Participant, key.ID, key.FromMe = &participant, &id, &fromMe

	var reaction waE2E.ReactionMessage

	reaction.Key, reaction.Text = &key, &emoji

	var content waE2E.Message

	content.ReactionMessage = &reaction

	var message events.Message

	message.Message = &content
	message.Info.Chat = types.NewJID("group", types.GroupServer)
	message.Info.Sender = types.NewJID("222", types.DefaultUserServer)

	return &message
}

// received returns what the bridge sent to the gateway, as "event emoji".
func received(remote chan config.Message) []string {
	var got []string

	for len(remote) > 0 {
		msg := <-remote
		got = append(got, msg.Event+" "+msg.Text)
	}

	return got
}

func TestHandleReaction(t *testing.T) {
	b, remote := newReactionTestBridge()

	b.handleReaction(newReaction("👍"))
	assert.Equal(t, []string{"reaction_add 👍"}, received(remote), "a new reaction is added")

	b.handleReaction(newReaction("❤"))
	assert.Equal(t, []string{"reaction_remove 👍", "reaction_add ❤"}, received(remote),
		"a different emoji replaces the old one")

	b.handleReaction(newReaction(""))
	assert.Equal(t, []string{"reaction_remove ❤"}, received(remote), "an empty reaction removes it")

	b.handleReaction(newReaction(""))
	assert.Empty(t, received(remote), "a removal of an unknown reaction has no emoji to remove")
}

func TestHandleReactionIDs(t *testing.T) {
	b, remote := newReactionTestBridge()

	b.handleReaction(newReaction("👍"))

	msg := <-remote
	assert.Equal(t, "111@s.whatsapp.net/MSG", msg.ID, "the ID has the format of the bridge's message IDs")
	assert.Equal(t, "222@s.whatsapp.net", msg.UserID)
	assert.Equal(t, "group@g.us", msg.Channel)
}
