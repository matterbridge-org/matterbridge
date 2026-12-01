package bmatrix

import (
	"context"

	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/matterbridge-org/matterbridge/bridge/helper"
	mautrix "maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

// receivedReaction is a reaction someone made in Matrix. It is kept because Matrix removes
// a reaction by redacting its event, and the redaction only names that event.
type receivedReaction struct {
	target  id.EventID
	key     string
	sender  id.UserID
	channel string
}

func (b *Bmatrix) handleReactionEvent(ctx context.Context, ev *event.Event) {
	b.Log.Debugf("== Receiving reaction event: %#v", ev)

	// The bot's own reactions are the ones bridged from elsewhere.
	if ev.Sender == b.UserID {
		return
	}

	b.RLock()
	channel, ok := b.RoomMap[ev.RoomID]
	b.RUnlock()

	if !ok {
		b.Log.Debugf("Unknown room %s", ev.RoomID)
		return
	}

	content := ev.Content.AsReaction()

	target, key := content.RelatesTo.GetAnnotationID(), content.RelatesTo.GetAnnotationKey()
	if target == "" || key == "" {
		return
	}

	r := receivedReaction{target: target, key: key, sender: ev.Sender, channel: channel}
	b.reactionsIn.Add(ev.ID, r)

	b.Remote <- b.reactionMessage(config.EventReactionAdd, r)
}

// handleReactionRedaction bridges the redaction of a reaction as its removal. It returns
// false when the redacted event isn't a reaction received since the bridge started.
func (b *Bmatrix) handleReactionRedaction(ev *event.Event) bool {
	r, ok := b.reactionsIn.Get(ev.Redacts)
	if !ok {
		return false
	}

	b.reactionsIn.Remove(ev.Redacts)

	b.Remote <- b.reactionMessage(config.EventReactionRemove, r)

	return true
}

func (b *Bmatrix) reactionMessage(eventType string, r receivedReaction) config.Message {
	var rmsg config.Message

	rmsg.Account, rmsg.Event, rmsg.Channel = b.Account, eventType, r.channel
	rmsg.ID, rmsg.UserID, rmsg.Text = r.target.String(), r.sender.String(), r.key

	return rmsg
}

func sentReactionKey(roomID id.RoomID, target, emoji string) string {
	return roomID.String() + " " + target + " " + emoji
}

// sendReaction adds the bot's reaction, or redacts it to remove it.
func (b *Bmatrix) sendReaction(msg *config.Message, roomID id.RoomID) error {
	key := sentReactionKey(roomID, msg.ID, msg.Text)

	if msg.Event == config.EventReactionAdd {
		var resp *mautrix.RespSendEvent

		err := b.retry(func() error {
			var err error

			// Matrix clients use the fully qualified emoji as the key.
			resp, err = b.mc.SendReaction(context.TODO(), roomID, id.EventID(msg.ID), helper.QualifyEmoji(msg.Text))

			return err
		})
		if err != nil {
			return err
		}

		b.reactionsOut.Add(key, resp.EventID)

		return nil
	}

	reactionID, ok := b.reactionsOut.Get(key)
	if !ok {
		b.Log.Debugf("Can't remove %s from %s: the reaction was sent before the bridge started", msg.Text, msg.ID)
		return nil
	}

	err := b.retry(func() error {
		_, err := b.mc.RedactEvent(context.TODO(), roomID, reactionID)

		return err
	})
	if err != nil {
		return err
	}

	b.reactionsOut.Remove(key)

	return nil
}
