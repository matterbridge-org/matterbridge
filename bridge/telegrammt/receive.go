package btelegrammt

import (
	"context"
	"strconv"

	"github.com/gotd/td/constant"
	"github.com/gotd/td/tg"
	"github.com/matterbridge-org/matterbridge/bridge/config"
)

const (
	unknownUser   = "unknown"
	chatIDCommand = "/chatId"
)

func (b *Btelegrammt) handleNewMessage(ctx context.Context, e tg.Entities, u *tg.UpdateNewMessage) error {
	b.relayNew(ctx, e, u.Message)

	return nil
}

func (b *Btelegrammt) handleNewChannelMessage(ctx context.Context, e tg.Entities, u *tg.UpdateNewChannelMessage) error {
	b.relayNew(ctx, e, u.Message)

	return nil
}

func (b *Btelegrammt) relayNew(ctx context.Context, e tg.Entities, msg tg.MessageClass) {
	if service, ok := msg.(*tg.MessageService); ok {
		b.relayService(e, service)

		return
	}

	b.relay(ctx, e, msg)
}

// relay sends a new Telegram message to the gateway.
func (b *Btelegrammt) relay(ctx context.Context, e tg.Entities, msg tg.MessageClass) {
	rmsg, ok := b.toRemote(e, msg)
	if !ok {
		return
	}

	m, _ := msg.(*tg.Message)
	_, hasFile := messageFile(m)

	// "/chatId" asks for the channel to put in the config, and isn't bridged.
	if rmsg.Text == chatIDCommand && !hasFile {
		_, err := b.sendText(ctx, rmsg.Channel, "", "ID of this chat: "+rmsg.Channel, 0)
		if err != nil {
			b.Log.Warnf("Unable to send the chat ID to %s: %s", rmsg.Channel, err)
		}

		return
	}

	b.remember(rmsg, m)
	b.decorate(ctx, e, m, &rmsg)
	b.attachFile(ctx, m, &rmsg)
	b.attachAvatar(ctx, e, m, &rmsg)

	b.Log.Debugf("<= Sending message from %s on %s to gateway", rmsg.Username, b.Account)

	b.Remote <- rmsg
}

// toRemote turns a Telegram message into a gateway message. It reports false for messages
// that aren't bridged: service messages, the bot's own messages and messages with neither
// text nor a file.
func (b *Btelegrammt) toRemote(e tg.Entities, msg tg.MessageClass) (config.Message, bool) {
	var rmsg config.Message

	m, ok := msg.(*tg.Message)
	if !ok || m.Out {
		return rmsg, false
	}

	if _, hasFile := messageFile(m); m.Message == "" && !hasFile {
		return rmsg, false
	}

	rmsg.Account, rmsg.ID, rmsg.Text = b.Account, strconv.Itoa(m.ID), markEntities(m.Message, m.Entities)
	rmsg.Channel = channelID(m.PeerID, m.ReplyTo)
	rmsg.Username, rmsg.UserID = b.sender(e, m)
	rmsg.Extra = make(map[string][]any)

	return rmsg, true
}

// sender returns the name and ID of whoever sent a message, with the same rules as the Bot
// API bridge: a user's name as UseFirstName or UseFullName ask, else the username, else the
// first name; a chat posting as itself by its username, else its title; then the post's
// author signature.
func (b *Btelegrammt) sender(e tg.Entities, m *tg.Message) (string, string) {
	from, ok := m.GetFromID()
	if !ok {
		// Posts in broadcast channels come from the channel itself.
		from = m.PeerID
	}

	name, id := b.peerName(e, from)

	if name == "" {
		name = m.PostAuthor
	}

	if name == "" {
		name = unknownUser
	}

	return name, id
}

// peerName returns the name and ID of a user or of a chat acting as itself, with the
// sender rules; the name is empty when Telegram didn't send the user or chat.
func (b *Btelegrammt) peerName(e tg.Entities, from tg.PeerClass) (string, string) {
	var name, id string

	switch from := from.(type) {
	case *tg.PeerUser:
		id = strconv.FormatInt(from.UserID, 10)

		if user, ok := e.Users[from.UserID]; ok {
			name = b.userName(user)
		}
	case *tg.PeerChannel:
		var tdlibID constant.TDLibPeerID

		tdlibID.Channel(from.ChannelID)
		id = strconv.FormatInt(int64(tdlibID), 10)

		if channel, ok := e.Channels[from.ChannelID]; ok {
			name = channel.Username
			if name == "" {
				name = channel.Title
			}
		}
	}

	return name, id
}

func (b *Btelegrammt) userName(user *tg.User) string {
	var name string

	if b.GetBool("UseFirstName") {
		name = user.FirstName
	}

	if b.GetBool("UseFullName") && user.FirstName != "" && user.LastName != "" {
		name = user.FirstName + " " + user.LastName
	}

	if name == "" {
		name = user.Username
	}

	if name == "" {
		name = user.FirstName
	}

	return name
}

// channelID returns the chat of a message, from its peer and reply header, in the form
// gateway configs use: the Bot API chat ID, followed by "/<topic ID>" in a forum topic.
func channelID(peer tg.PeerClass, replyTo tg.MessageReplyHeaderClass) string {
	var id constant.TDLibPeerID

	switch peer := peer.(type) {
	case *tg.PeerChannel:
		id.Channel(peer.ChannelID)
	case *tg.PeerChat:
		id.Chat(peer.ChatID)
	case *tg.PeerUser:
		id.User(peer.UserID)
	}

	channel := strconv.FormatInt(int64(id), 10)

	reply, ok := replyTo.(*tg.MessageReplyHeader)
	if !ok || !reply.ForumTopic {
		return channel
	}

	// The topic is the message that started it: a reply inside a topic names the topic in
	// ReplyToTopID, a plain message in a topic only has it in ReplyToMsgID.
	topic := reply.ReplyToTopID
	if topic == 0 {
		topic = reply.ReplyToMsgID
	}

	return channel + "/" + strconv.Itoa(topic)
}
