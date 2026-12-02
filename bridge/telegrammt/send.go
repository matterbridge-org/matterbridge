package btelegrammt

import (
	"context"
	"errors"
	"fmt"
	"html"
	"strconv"
	"strings"

	"github.com/gotd/td/constant"
	"github.com/gotd/td/crypto"
	"github.com/gotd/td/telegram/message/entity"
	tghtml "github.com/gotd/td/telegram/message/html"
	"github.com/gotd/td/telegram/message/unpack"
	"github.com/gotd/td/telegram/updates"
	"github.com/gotd/td/tg"
	"github.com/matterbridge-org/matterbridge/bridge/config"
)

const (
	cfgMessageFormat         = "MessageFormat"
	cfgDisableWebPagePreview = "DisableWebPagePreview"

	formatHTML       = "HTML"
	formatHTMLNick   = "htmlnick"
	formatMarkdown   = "Markdown"
	formatMarkdownV2 = "MarkdownV2"

	// generalTopic is the ID of a forum's General topic, which takes messages like a
	// supergroup without topics.
	generalTopic = 1
)

var (
	errBadChannel   = errors.New("channel is not a Telegram chat ID or chatid/topicid")
	errNotConnected = errors.New("not connected")
)

func (b *Btelegrammt) Send(msg config.Message) (string, error) {
	b.Log.Debugf("=> Receiving %#v", msg)

	switch {
	case msg.Event == config.EventAvatarDownload:
		return "", nil
	case msg.Event == config.EventMsgDelete:
		return "", fmt.Errorf("deleting: %w", errNotImplemented)
	case msg.ID != "":
		return "", fmt.Errorf("editing: %w", errNotImplemented)
	case msg.Text == "":
		return "", nil
	}

	if b.client == nil {
		return "", fmt.Errorf("sending to %s: %w", msg.Channel, errNotConnected)
	}

	ctx, cancel := b.connectionContext()
	defer cancel()

	return b.sendText(ctx, msg.Channel, msg.Username, msg.Text)
}

// sendText sends a text message to a channel in the config form and returns its ID.
func (b *Btelegrammt) sendText(ctx context.Context, channel, username, text string) (string, error) {
	chat, topic, err := parseChannel(channel)
	if err != nil {
		return "", err
	}

	peer, err := b.peers.ResolveTDLibID(ctx, chat)
	if err != nil {
		return "", fmt.Errorf("finding chat %s: %w", channel, err)
	}

	var req tg.MessagesSendMessageRequest

	req.Peer, req.NoWebpage = peer.InputPeer(), b.GetBool(cfgDisableWebPagePreview)

	req.Message, req.Entities, err = b.formatText(username, text)
	if err != nil {
		return "", fmt.Errorf("sending to %s: %w", channel, err)
	}

	if topic != 0 && topic != generalTopic {
		req.ReplyTo = &tg.InputReplyToMessage{ReplyToMsgID: topic}
	}

	req.RandomID, err = crypto.RandInt64(crypto.DefaultRand())
	if err != nil {
		return "", fmt.Errorf("sending to %s: %w", channel, err)
	}

	id, err := unpack.MessageID(b.client.API().MessagesSendMessage(ctx, &req))
	if err != nil {
		return "", fmt.Errorf("sending to %s: %w", channel, err)
	}

	return strconv.Itoa(id), nil
}

// formatText applies MessageFormat to a message, as the Bot API bridge's parse modes do.
// Over MTProto the client turns formatting into message entities, so it's parsed here.
func (b *Btelegrammt) formatText(username, text string) (string, []tg.MessageEntityClass, error) {
	format := b.GetString(cfgMessageFormat)

	switch {
	case format == formatHTML:
		// The renderer ends each block with a newline, which would end up in the message.
		return parseHTML(username + strings.TrimSpace(makeHTML(html.EscapeString(text))))
	case strings.EqualFold(format, formatHTMLNick):
		return parseHTML(username + html.EscapeString(text))
	case format == formatMarkdown:
		return parseMarkdown(username + text)
	case format == formatMarkdownV2:
		return parseMarkdownV2(username + text)
	default:
		return username + text, nil, nil
	}
}

func parseHTML(text string) (string, []tg.MessageEntityClass, error) {
	var builder entity.Builder

	err := tghtml.HTML(strings.NewReader(text), &builder, tghtml.Options{})
	if err != nil {
		return "", nil, fmt.Errorf("%w: %w", errParseEntities, err)
	}

	message, entities := builder.Complete()

	return message, entities, nil
}

// parseChannel splits a channel in the config form, "chatid" or "chatid/topicid", into the
// chat's Bot API ID and the topic ID, 0 without a topic.
func parseChannel(channel string) (constant.TDLibPeerID, int, error) {
	chatPart, topicPart, hasTopic := strings.Cut(channel, "/")

	chat, err := strconv.ParseInt(chatPart, 10, 64)
	if err != nil {
		return 0, 0, fmt.Errorf("%w: %q", errBadChannel, channel)
	}

	if !hasTopic {
		return constant.TDLibPeerID(chat), 0, nil
	}

	topic, err := strconv.Atoi(topicPart)
	if err != nil || topic < 1 {
		return 0, 0, fmt.Errorf("%w: %q", errBadChannel, channel)
	}

	return constant.TDLibPeerID(chat), topic, nil
}

// connectionContext returns a context that ends when the connection does, for calls made
// outside the connection's own goroutines.
func (b *Btelegrammt) connectionContext() (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.Background())
	done := b.done

	go func() {
		select {
		case <-done:
		case <-ctx.Done():
		}

		cancel()
	}()

	return ctx, cancel
}

// handleResultUpdates passes the updates in a call's result, such as a sent message, to the
// updates manager, so its sequence numbers stay in step. It doesn't wait: the manager's
// queue is drained by the loop that runs the update handlers, so a send made while a
// handler waits on the gateway could otherwise wait for good. The manager orders updates.
func (b *Btelegrammt) handleResultUpdates(ctx context.Context, u tg.UpdatesClass) error {
	gaps := b.gaps

	go func() {
		err := gaps.Handle(context.WithoutCancel(ctx), u)
		if err != nil && !errors.Is(err, updates.ErrStopped) {
			b.Log.Debugf("Passing a call's updates to the updates manager: %s", err)
		}
	}()

	return nil
}
