package btelegrammt

import (
	"context"
	"fmt"
	"strconv"

	"github.com/gotd/td/tg"
	"github.com/matterbridge-org/matterbridge/bridge/config"
)

func (b *Btelegrammt) handleDeleteMessages(_ context.Context, _ tg.Entities, u *tg.UpdateDeleteMessages) error {
	// Private chats and basic groups: Telegram doesn't say which chat.
	b.relayDeletes(nil, u.Messages)

	return nil
}

func (b *Btelegrammt) handleDeleteChannelMessages(
	_ context.Context, _ tg.Entities, u *tg.UpdateDeleteChannelMessages,
) error {
	b.relayDeletes(&tg.PeerChannel{ChannelID: u.ChannelID}, u.Messages)

	return nil
}

// relayDeletes sends deletions of messages bridged since the start to the gateway, which
// couldn't match other messages to their copies either. Telegram reports deletions in
// supergroups and channels to bots late, with the chat's next update.
func (b *Btelegrammt) relayDeletes(peer tg.PeerClass, ids []int) {
	for _, id := range ids {
		key := messageKey(peer, id)

		bridged, ok := b.bridged.Peek(key)
		if !ok {
			b.Log.Debugf("Not bridging the deletion of message %d: not bridged since the start", id)

			continue
		}

		b.bridged.Remove(key)

		var rmsg config.Message

		rmsg.Account, rmsg.Channel, rmsg.ID = b.Account, bridged.channel, strconv.Itoa(id)
		rmsg.Event, rmsg.Text = config.EventMsgDelete, config.EventMsgDelete

		b.Log.Debugf("<= Sending deletion of message %s in %s to gateway", rmsg.ID, rmsg.Channel)

		b.Remote <- rmsg
	}
}

// deleteMessage deletes a message the bridge sent, for everyone, as the Bot API does.
func (b *Btelegrammt) deleteMessage(ctx context.Context, msg config.Message) error {
	if msg.ID == "" {
		return nil
	}

	id, err := strconv.Atoi(msg.ID)
	if err != nil {
		return fmt.Errorf("message ID %q: %w", msg.ID, err)
	}

	chat, _, err := parseChannel(msg.Channel)
	if err != nil {
		return err
	}

	peer, err := b.peers.ResolveTDLibID(ctx, chat)
	if err != nil {
		return fmt.Errorf("finding chat %s: %w", msg.Channel, err)
	}

	if channel, ok := peer.InputPeer().(*tg.InputPeerChannel); ok {
		_, err = b.client.API().ChannelsDeleteMessages(ctx, &tg.ChannelsDeleteMessagesRequest{
			Channel: &tg.InputChannel{ChannelID: channel.ChannelID, AccessHash: channel.AccessHash}, ID: []int{id},
		})
	} else {
		_, err = b.client.API().MessagesDeleteMessages(ctx, &tg.MessagesDeleteMessagesRequest{
			Revoke: true, ID: []int{id},
		})
	}

	if err != nil {
		return fmt.Errorf("deleting message %s in %s: %w", msg.ID, msg.Channel, err)
	}

	return nil
}
