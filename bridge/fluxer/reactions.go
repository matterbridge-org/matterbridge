package bfluxer

import (
	"context"

	"github.com/fluxer-flo/flo"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/matterbridge-org/matterbridge/bridge/helper"
)

// sendReaction adds or removes the bot's reaction on a message. Reactions made on Fluxer
// aren't bridged: flo's gateway doesn't deliver reaction events.
func (b *Bfluxer) sendReaction(msg *config.Message, channelID flo.ID) error {
	messageID, err := flo.ParseID(msg.ID)
	if err != nil {
		return err
	}

	emoji := helper.QualifyEmoji(msg.Text)

	if msg.Event == config.EventReactionAdd {
		return b.rest.CreateReaction(context.TODO(), channelID, messageID, emoji)
	}

	return b.rest.RemoveOwnReaction(context.TODO(), channelID, messageID, emoji)
}
