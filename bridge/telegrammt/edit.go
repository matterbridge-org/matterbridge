package btelegrammt

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strconv"

	"github.com/gotd/td/tg"
	lru "github.com/hashicorp/golang-lru/v2"
	"github.com/matterbridge-org/matterbridge/bridge/config"
)

const (
	cfgEditDisable = "EditDisable"
	cfgEditSuffix  = "EditSuffix"

	// bridgedCacheSize matches the gateway's cache of message IDs: an edit of a message
	// the gateway has forgotten would reach the other chats as a new message anyway.
	bridgedCacheSize = 5000
)

// bridgedCache remembers the messages bridged from Telegram. Telegram also reports
// reactions as edits with unchanged content: in basic groups for every change, in
// supergroups for the first, so an edit is only bridged when the content changed.
// Deletions name no topic, and in basic groups no chat, so the cache keeps the channel.
type bridgedCache = lru.Cache[string, bridgedMessage]

// bridgedMessage is what a message bridged from Telegram said, and where it was.
type bridgedMessage struct {
	hash    [sha256.Size]byte
	channel string
}

func newBridgedCache() *bridgedCache {
	cache, _ := lru.New[string, bridgedMessage](bridgedCacheSize)

	return cache
}

// messageKey identifies a message the way Telegram numbers them: messages in supergroups
// and channels by their channel and ID, all others by their ID alone, as private chats
// and basic groups share one sequence of IDs.
func messageKey(peer tg.PeerClass, id int) string {
	if channel, ok := peer.(*tg.PeerChannel); ok {
		return strconv.FormatInt(channel.ChannelID, 10) + " " + strconv.Itoa(id)
	}

	return strconv.Itoa(id)
}

// contentHash identifies what a message says: its text with formatting, and its file.
func contentHash(rmsg config.Message, m *tg.Message) [sha256.Size]byte {
	file := fileHash(m)

	return sha256.Sum256(append([]byte(rmsg.Text+"\x00"), file[:]...))
}

// remember records what a message bridged to the gateway said.
func (b *Btelegrammt) remember(rmsg config.Message, m *tg.Message) {
	b.bridged.Add(messageKey(m.PeerID, m.ID), bridgedMessage{hash: contentHash(rmsg, m), channel: rmsg.Channel})
}

func (b *Btelegrammt) handleEditMessage(ctx context.Context, e tg.Entities, u *tg.UpdateEditMessage) error {
	b.relayEdit(ctx, e, u.Message)

	return nil
}

func (b *Btelegrammt) handleEditChannelMessage(ctx context.Context, e tg.Entities, u *tg.UpdateEditChannelMessage) error {
	b.relayEdit(ctx, e, u.Message)

	return nil
}

// relayEdit sends an edited Telegram message to the gateway, with EditSuffix, unless
// EditDisable is set, its content is unchanged, or it wasn't bridged since the bridge
// started (the gateway couldn't match it to the copies in other chats either).
func (b *Btelegrammt) relayEdit(ctx context.Context, e tg.Entities, msg tg.MessageClass) {
	if b.GetBool(cfgEditDisable) {
		return
	}

	rmsg, ok := b.toRemote(e, msg)
	if !ok {
		return
	}

	m, _ := msg.(*tg.Message)
	key, hash := messageKey(m.PeerID, m.ID), contentHash(rmsg, m)

	previous, known := b.bridged.Get(key)

	switch {
	case !known:
		b.Log.Debugf("Not bridging an edit of message %s in %s: not bridged since the start", rmsg.ID, rmsg.Channel)

		return
	case previous.hash == hash:
		// A reaction change, reported as an edit.
		return
	}

	b.bridged.Add(key, bridgedMessage{hash: hash, channel: rmsg.Channel})

	// The text is complete before the file's comment is set, so the comment repeats it
	// and bridges sending both skip it.
	rmsg.Text += b.GetString(cfgEditSuffix)

	b.decorate(ctx, e, m, &rmsg)
	b.attachFile(ctx, m, &rmsg)
	b.attachAvatar(ctx, e, m, &rmsg)

	b.Log.Debugf("<= Sending edit of message %s from %s on %s to gateway", rmsg.ID, rmsg.Username, b.Account)

	b.Remote <- rmsg
}

// editText replaces the text of a message the bridge sent, formatted as a new message.
func (b *Btelegrammt) editText(ctx context.Context, msg config.Message) (string, error) {
	req, err := b.editRequest(msg)
	if err != nil {
		return "", fmt.Errorf("editing message %s in %s: %w", msg.ID, msg.Channel, err)
	}

	chat, _, err := parseChannel(msg.Channel)
	if err != nil {
		return "", err
	}

	peer, err := b.peers.ResolveTDLibID(ctx, chat)
	if err != nil {
		return "", fmt.Errorf("finding chat %s: %w", msg.Channel, err)
	}

	req.Peer = peer.InputPeer()

	_, err = b.client.API().MessagesEditMessage(ctx, req)
	if err != nil {
		return "", fmt.Errorf("editing message %s in %s: %w", msg.ID, msg.Channel, err)
	}

	return "", nil
}

// editRequest builds the edit of a message, without its chat.
func (b *Btelegrammt) editRequest(msg config.Message) (*tg.MessagesEditMessageRequest, error) {
	id, err := strconv.Atoi(msg.ID)
	if err != nil {
		return nil, fmt.Errorf("message ID %q: %w", msg.ID, err)
	}

	var req tg.MessagesEditMessageRequest

	req.ID = id

	req.Message, req.Entities, err = b.formatText(msg.Username, msg.Text)
	if err != nil {
		return nil, err
	}

	return &req, nil
}
