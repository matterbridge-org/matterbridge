package stoat

import (
	"fmt"

	"codeberg.org/jersey/lightning/pkg/lightning"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/matterbridge-org/matterbridge/bridge/helper"
)

// sendReaction adds or removes the bot's own reaction on a message. Reactions made on Stoat
// aren't bridged: lightning's reaction listener only passes custom emoji, and stops when it
// sees the bot's own reaction.
func (b *Bstoat) sendReaction(msg *config.Message) error {
	var react lightning.ReactionEvent

	react.ChannelID, react.EventID, react.Added = msg.Channel, msg.ID, msg.Event == config.EventReactionAdd

	// Lightning knows emoji in their fully qualified form.
	react.Emoji.Name, react.Emoji.Type = helper.QualifyEmoji(msg.Text), lightning.MentionEmoji

	var opts lightning.MessageOptions

	err := b.plugin.ReactMessage(&react, &opts)
	if err != nil {
		return fmt.Errorf("failed to react to message: %w", err)
	}

	return nil
}
