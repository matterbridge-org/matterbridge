package bwhatsapp

import (
	"context"

	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/matterbridge-org/matterbridge/bridge/helper"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// handleReaction forwards a reaction. WhatsApp allows one reaction per person and message:
// a new emoji replaces the old one without removing it, and an empty one removes it. So the
// bridge remembers each person's reaction to send the removal the gateway expects.
func (b *Bwhatsapp) handleReaction(message *events.Message) {
	if !b.GetBool("Reactions") {
		return
	}

	reaction := message.Message.GetReactionMessage()
	key := reaction.GetKey()

	// The sender of the message reacted to: the bot itself for its own copies.
	var target types.JID

	if key.GetFromMe() {
		target = *b.wc.Store.ID
	} else {
		participant, err := types.ParseJID(key.GetParticipant())
		if err != nil {
			b.Log.Debugf("Reaction to a message from an unknown sender: %s", err)
			return
		}

		target = participant
	}

	var rmsg config.Message

	rmsg.Account, rmsg.Protocol, rmsg.Channel = b.Account, b.Protocol, message.Info.Chat.String()
	rmsg.ID, rmsg.UserID = getMessageIdFormat(target, key.GetID()), message.Info.Sender.String()

	reactorKey := rmsg.ID + " " + rmsg.UserID

	if previous, ok := b.reactions.Get(reactorKey); ok && previous != reaction.GetText() {
		rmsg.Event, rmsg.Text = config.EventReactionRemove, previous
		b.Remote <- rmsg
	}

	if reaction.GetText() == "" {
		b.reactions.Remove(reactorKey)
		return
	}

	b.reactions.Add(reactorKey, reaction.GetText())

	rmsg.Event, rmsg.Text = config.EventReactionAdd, reaction.GetText()
	b.Remote <- rmsg
}

// sendReaction shows the reaction the gateway wants most recently on the message, as the
// bot can only have one there.
func (b *Bwhatsapp) sendReaction(msg *config.Message, target *Replyable) error {
	shown, changed := b.botReactions.Update(msg.ID, msg.Text, msg.Event == config.EventReactionAdd)
	if !changed {
		return nil
	}

	if shown != "" {
		shown = helper.QualifyEmoji(shown)
	}

	chat, err := types.ParseJID(msg.Channel)
	if err != nil {
		return err
	}

	reaction := b.wc.BuildReaction(chat, target.Sender, target.MessageID, shown)

	var extra whatsmeow.SendRequestExtra

	_, err = b.wc.SendMessage(context.Background(), chat, reaction, extra)

	return err
}
