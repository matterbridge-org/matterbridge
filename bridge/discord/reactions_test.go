package bdiscord

import (
	"io"
	"testing"

	"github.com/bwmarrin/discordgo"
	"github.com/matterbridge-org/matterbridge/bridge"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
)

const (
	testGuild   = "guild"
	testBot     = "bot"
	testChannel = "42"
)

func newReactionTestBridge() (*Bdiscord, chan config.Message) {
	logger := logrus.New()
	logger.SetOutput(io.Discard)

	var br bridge.Bridge

	br.Account, br.Log = "discord.test", logrus.NewEntry(logger)

	var cfg bridge.Config

	cfg.Bridge, cfg.Remote = &br, make(chan config.Message, 1)

	var b Bdiscord

	b.Config, b.guildID, b.userID = &cfg, testGuild, testBot

	var channel config.ChannelInfo

	channel.Name = "ID:" + testChannel
	b.channelInfoMap = map[string]*config.ChannelInfo{channel.Name + "discord.test": &channel}

	return &b, cfg.Remote
}

type reactionCase struct {
	guild, user, emojiID, event string
	forwarded                   bool
}

func TestHandleReaction(t *testing.T) {
	const ann = "ann"

	tests := map[string]reactionCase{
		"added by a user":         {testGuild, ann, "", config.EventReactionAdd, true},
		"removed by a user":       {testGuild, ann, "", config.EventReactionRemove, true},
		"from another guild":      {"other", ann, "", config.EventReactionAdd, false},
		"the bot's own reaction":  {testGuild, testBot, "", config.EventReactionAdd, false},
		"custom emoji is dropped": {testGuild, ann, "123", config.EventReactionAdd, false},
	}

	for name, tc := range tests {
		b, remote := newReactionTestBridge()

		var r discordgo.MessageReaction

		r.GuildID, r.UserID, r.ChannelID, r.MessageID = tc.guild, tc.user, testChannel, "msg"
		r.Emoji.ID, r.Emoji.Name = tc.emojiID, "👍"

		b.handleReaction(&r, tc.event)

		if !tc.forwarded {
			assert.Emptyf(t, remote, "case '%s' failed", name)
			continue
		}

		if !assert.Lenf(t, remote, 1, "case '%s' failed", name) {
			continue
		}

		msg := <-remote
		assert.Equalf(t, tc.event, msg.Event, "case '%s' failed", name)
		assert.Equalf(t, "msg", msg.ID, "case '%s' failed", name)
		assert.Equalf(t, "👍", msg.Text, "case '%s' failed", name)
		assert.Equalf(t, tc.user, msg.UserID, "case '%s' failed", name)
		assert.Equalf(t, "ID:"+testChannel, msg.Channel, "case '%s' failed", name)
	}
}
