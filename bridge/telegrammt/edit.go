package btelegrammt

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strconv"
	"strings"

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

// bridgedCache remembers what each message bridged from Telegram said, by chat and
// message ID. Telegram also reports reactions as edits with unchanged content: in basic
// groups for every change, in supergroups for the first. Only a real change is bridged.
type bridgedCache = lru.Cache[string, [sha256.Size]byte]

func newBridgedCache() *bridgedCache {
	cache, _ := lru.New[string, [sha256.Size]byte](bridgedCacheSize)

	return cache
}

// bridgedKey identifies a message by its chat, without the topic, and its ID.
func bridgedKey(rmsg config.Message) string {
	chat, _, _ := strings.Cut(rmsg.Channel, "/")

	return chat + " " + rmsg.ID
}

// contentHash identifies what a message says: its text with formatting, and its file.
func contentHash(rmsg config.Message, m *tg.Message) [sha256.Size]byte {
	file := fileHash(m)

	return sha256.Sum256(append([]byte(rmsg.Text+"\x00"), file[:]...))
}

// remember records what a message bridged to the gateway said.
func (b *Btelegrammt) remember(rmsg config.Message, m *tg.Message) {
	b.bridged.Add(bridgedKey(rmsg), contentHash(rmsg, m))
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
	key, hash := bridgedKey(rmsg), contentHash(rmsg, m)

	previous, known := b.bridged.Get(key)

	switch {
	case !known:
		b.Log.Debugf("Not bridging an edit of message %s in %s: not bridged since the start", rmsg.ID, rmsg.Channel)

		return
	case previous == hash:
		// A reaction change, reported as an edit.
		return
	}

	b.bridged.Add(key, hash)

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
