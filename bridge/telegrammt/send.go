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
	"github.com/matterbridge-org/matterbridge/bridge/helper"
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

	files := b.messageFiles(&msg)

	switch {
	case msg.Event == config.EventAvatarDownload:
		b.cacheAvatar(&msg)

		return "", nil
	case msg.Event == config.EventMsgDelete && msg.ID == "":
		return "", nil
	case msg.ID == "" && msg.Text == "" && len(files) == 0 && len(msg.Extra[config.EventFileFailureSize]) == 0:
		return "", nil
	}

	if b.client == nil {
		return "", fmt.Errorf("sending to %s: %w", msg.Channel, errNotConnected)
	}

	ctx, cancel := b.connectionContext()
	defer cancel()

	switch {
	case msg.Event == config.EventMsgDelete:
		return "", b.deleteMessage(ctx, msg)
	case msg.IsReaction():
		return "", b.sendReaction(ctx, msg)
	}

	return b.sendMessage(ctx, msg, files)
}

// sendMessage sends a new message with its files, or the edit of one.
func (b *Btelegrammt) sendMessage(ctx context.Context, msg config.Message, files []config.FileInfo) (string, error) {
	// Checked before the prefix below changes the text.
	textInCaption := textInComments(&msg, files)

	// A reply whose parent has no copy here says so instead.
	if msg.ParentNotFound() {
		msg.ParentID = ""
		msg.Text = replyNotFound + msg.Text
	}

	// The gateway gives an edit the ID of the message this bridge sent. For files that's
	// the first file's message, so an edit changes its caption; the files aren't sent again.
	if msg.ID != "" {
		return b.editText(ctx, msg)
	}

	parent, _ := strconv.Atoi(msg.ParentID)

	// Notes about files too large to bridge.
	for _, note := range helper.HandleExtra(&msg, b.General) {
		_, err := b.sendText(ctx, msg.Channel, note.Username, note.Text, parent)
		if err != nil {
			b.Log.Errorf("Unable to send a file note to %s: %s", msg.Channel, err)
		}
	}

	var (
		id  string
		err error
	)

	switch {
	case len(files) == 0 && msg.Text == "":
		return "", nil
	case len(files) == 0:
		id, err = b.sendText(ctx, msg.Channel, msg.Username, msg.Text, parent)
	case msg.Text != "" && !textInCaption:
		_, err = b.sendText(ctx, msg.Channel, msg.Username, msg.Text, parent)
	}

	if err == nil && len(files) > 0 {
		id, err = b.sendFiles(ctx, &msg, files, parent)
	}

	// Reactions on the message name no topic.
	b.rememberSent(msg.Channel, id)

	return id, err
}

// sendText sends a text message to a channel in the config form, as a reply to parent if
// it isn't 0, and returns its ID.
func (b *Btelegrammt) sendText(ctx context.Context, channel, username, text string, parent int) (string, error) {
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

	if reply := replyTo(topic, parent); reply != nil {
		req.ReplyTo = reply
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

// formatText applies MessageFormat to a message and cleans it, as the Bot API does with
// the Bot API bridge's parse modes. Over MTProto the client turns formatting into message
// entities, so it's done here.
func (b *Btelegrammt) formatText(username, text string) (string, []tg.MessageEntityClass, error) {
	message, entities, err := b.parseText(username, text)
	if err != nil {
		return "", nil, err
	}

	message, entities, err = fixFormattedText(message, entities)
	if err != nil {
		return "", nil, err
	}

	return message, inputEntities(entities), nil
}

func (b *Btelegrammt) parseText(username, text string) (string, []parsedEntity, error) {
	format := b.GetString(cfgMessageFormat)

	switch {
	case format == formatHTML:
		return parseHTML(username + makeHTML(html.EscapeString(text)))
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

// parseHTML parses the HTML the Bot API accepts with gotd's parser, which follows TDLib's.
func parseHTML(text string) (string, []parsedEntity, error) {
	var builder entity.Builder

	err := tghtml.HTML(strings.NewReader(text), &builder, tghtml.Options{})
	if err != nil {
		return "", nil, fmt.Errorf("%w: %w", errParseEntities, err)
	}

	// Raw, not Complete: fixFormattedText does TDLib's trimming instead of gotd's.
	message, telegramEntities := builder.Raw()

	entities := make([]parsedEntity, 0, len(telegramEntities))

	for _, e := range telegramEntities {
		if parsed, ok := fromTelegram(e); ok {
			entities = append(entities, parsed)
		}
	}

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
