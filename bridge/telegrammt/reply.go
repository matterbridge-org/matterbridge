package btelegrammt

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/gotd/td/tg"
	"github.com/matterbridge-org/matterbridge/bridge/config"
)

const (
	cfgQuoteDisable     = "QuoteDisable"
	cfgQuoteFormat      = "quoteformat"
	cfgQuoteLengthLimit = "QuoteLengthLimit"

	defaultQuoteFormat = "{MESSAGE} (re @{QUOTENICK}: {QUOTEMESSAGE})"
	replyNotFound      = "[reply]: "
)

// replyParent returns the message a message replies to in the same chat. A plain
// message in a forum topic only points at the topic, which isn't a reply.
func replyParent(m *tg.Message) (int, bool) {
	header, ok := m.ReplyTo.(*tg.MessageReplyHeader)
	if !ok || header.ReplyToMsgID == 0 || header.ReplyToPeerID != nil {
		return 0, false
	}

	if header.ForumTopic && (header.ReplyToTopID == 0 || header.ReplyToMsgID == header.ReplyToTopID) {
		return 0, false
	}

	return header.ReplyToMsgID, true
}

// decorate adds what the Bot API bridge adds to a message going to the gateway: the
// message it replies to as ParentID, "Forwarded from" for a forward, and a quote of the
// replied message unless QuoteDisable is set.
func (b *Btelegrammt) decorate(ctx context.Context, e tg.Entities, m *tg.Message, rmsg *config.Message) {
	parent, isReply := replyParent(m)
	if isReply {
		rmsg.ParentID = strconv.Itoa(parent)
	}

	if from, ok := b.forwardedFrom(e, m); ok {
		rmsg.Text = "Forwarded from " + from + ": " + rmsg.Text
	}

	if !isReply || b.GetBool(cfgQuoteDisable) {
		return
	}

	nick, quote, err := b.repliedTo(ctx, m)
	if err != nil {
		b.Log.Debugf("Not quoting the message %s replies to in %s: %s", rmsg.ID, rmsg.Channel, err)

		return
	}

	rmsg.Text = b.quote(rmsg.Text, nick, quote)
}

// forwardedFrom returns who a forwarded message came from: a user's name by the same rules
// as senders, a chat's title, or the name of a user who hides their account.
func (b *Btelegrammt) forwardedFrom(e tg.Entities, m *tg.Message) (string, bool) {
	forward, ok := m.GetFwdFrom()
	if !ok {
		return "", false
	}

	var name string

	switch from := forward.FromID.(type) {
	case *tg.PeerUser:
		if user, ok := e.Users[from.UserID]; ok {
			name = b.userName(user)
		}
	case *tg.PeerChannel:
		if channel, ok := e.Channels[from.ChannelID]; ok {
			name = channel.Title
		}
	case *tg.PeerChat:
		if chat, ok := e.Chats[from.ChatID]; ok {
			name = chat.Title
		}
	}

	if name == "" {
		name = forward.FromName
	}

	if name == "" {
		name = unknownUser
	}

	return name, true
}

// repliedTo fetches the message m replies to and returns its sender's name and its text.
// The Bot API sends it with every reply; over MTProto it takes a call.
func (b *Btelegrammt) repliedTo(ctx context.Context, m *tg.Message) (string, string, error) {
	ids := []tg.InputMessageClass{&tg.InputMessageReplyTo{ID: m.ID}}

	var (
		result tg.MessagesMessagesClass
		err    error
	)

	if peer, ok := m.PeerID.(*tg.PeerChannel); ok {
		channel, resolveErr := b.peers.ResolveChannelID(ctx, peer.ChannelID)
		if resolveErr != nil {
			return "", "", fmt.Errorf("finding the chat: %w", resolveErr)
		}

		result, err = b.client.API().ChannelsGetMessages(ctx,
			&tg.ChannelsGetMessagesRequest{Channel: channel.InputChannel(), ID: ids})
	} else {
		result, err = b.client.API().MessagesGetMessages(ctx, ids)
	}

	if err != nil {
		return "", "", fmt.Errorf("fetching it: %w", err)
	}

	return b.quoted(result)
}

// quoted returns the sender's name and text of the message in a getMessages result.
func (b *Btelegrammt) quoted(result tg.MessagesMessagesClass) (string, string, error) {
	modified, ok := result.AsModified()
	if !ok {
		return "", "", fmt.Errorf("%w: unexpected result %T", errNoReplied, result)
	}

	for _, message := range modified.GetMessages() {
		replied, ok := message.(*tg.Message)
		if !ok {
			continue
		}

		var e tg.Entities

		users, chats := tg.UserClassArray(modified.GetUsers()), tg.ChatClassArray(modified.GetChats())
		e.Users, e.Chats, e.Channels = users.UserToMap(), chats.ChatToMap(), chats.ChannelToMap()

		nick, _ := b.sender(e, replied)

		return nick, replied.Message, nil
	}

	return "", "", errNoReplied
}

var errNoReplied = errors.New("no replied message")

// quote formats a reply with quoteformat and QuoteLengthLimit, as the Bot API bridge does.
func (b *Btelegrammt) quote(message, quoteNick, quoteMessage string) string {
	format := b.GetString(cfgQuoteFormat)
	if format == "" {
		format = defaultQuoteFormat
	}

	limit := b.GetInt(cfgQuoteLengthLimit)

	runes := []rune(quoteMessage)
	if limit != 0 && len(runes) >= limit {
		quoteMessage = string(runes[:limit])
		if len(runes) > limit {
			quoteMessage += "..."
		}
	}

	format = strings.ReplaceAll(format, "{MESSAGE}", message)
	format = strings.ReplaceAll(format, "{QUOTENICK}", quoteNick)

	return strings.ReplaceAll(format, "{QUOTEMESSAGE}", quoteMessage)
}

// replyTo returns where a message goes in its chat: a reply to parent, if any, inside
// topic, if any. The General topic takes messages like a chat without topics.
func replyTo(topic, parent int) *tg.InputReplyToMessage {
	inTopic := topic != 0 && topic != generalTopic

	switch {
	case parent != 0 && inTopic && parent != topic:
		return &tg.InputReplyToMessage{ReplyToMsgID: parent, TopMsgID: topic}
	case parent != 0:
		return &tg.InputReplyToMessage{ReplyToMsgID: parent}
	case inTopic:
		return &tg.InputReplyToMessage{ReplyToMsgID: topic}
	default:
		return nil
	}
}
