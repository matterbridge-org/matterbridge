package stoat

import (
	"testing"

	"codeberg.org/jersey/lightning/pkg/lightning"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/stretchr/testify/assert"
)

// reactionPlugin keeps the reactions it was asked to send.
type reactionPlugin struct {
	lightning.Plugin

	reactions []lightning.ReactionEvent
}

func (p *reactionPlugin) ReactMessage(react *lightning.ReactionEvent, _ *lightning.MessageOptions) error {
	p.reactions = append(p.reactions, *react)

	return nil
}

func TestSendReaction(t *testing.T) {
	plugin := &reactionPlugin{Plugin: nil, reactions: nil}

	var b Bstoat

	b.plugin = plugin

	for _, event := range []string{config.EventReactionAdd, config.EventReactionRemove} {
		var msg config.Message

		msg.Event, msg.Channel, msg.ID, msg.Text = event, "channel", "message", "❤"

		_, err := b.Send(msg)
		assert.NoError(t, err)
	}

	if !assert.Len(t, plugin.reactions, 2) {
		return
	}

	for i, added := range []bool{true, false} {
		react := plugin.reactions[i]
		assert.Equal(t, added, react.Added, "an addition adds and a removal removes the bot's own reaction")
		assert.Equal(t, "channel", react.ChannelID)
		assert.Equal(t, "message", react.EventID)
		assert.Equal(t, "❤️", react.Emoji.Name, "the emoji is fully qualified")
		assert.Equal(t, lightning.MentionEmoji, react.Emoji.Type)
	}
}
