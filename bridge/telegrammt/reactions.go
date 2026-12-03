package btelegrammt

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/gotd/td/constant"
	"github.com/gotd/td/tg"
	lru "github.com/hashicorp/golang-lru/v2"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/matterbridge-org/matterbridge/bridge/helper"
)

const (
	cfgReactions = "Reactions"

	variationSelector = "\U0000FE0F"
)

// reactionEmoji is the standard emoji Telegram accepts as reactions, as the Bot API lists
// them for ReactionTypeEmoji (Bot API 10.5): without variation selectors.
var reactionEmoji = []string{
	"\U00002764", "\U0001F44D", "\U0001F44E", "\U0001F525", "\U0001F970", "\U0001F44F",
	"\U0001F601", "\U0001F914", "\U0001F92F", "\U0001F631", "\U0001F92C", "\U0001F622",
	"\U0001F389", "\U0001F929", "\U0001F92E", "\U0001F4A9", "\U0001F64F", "\U0001F44C",
	"\U0001F54A", "\U0001F921", "\U0001F971", "\U0001F974", "\U0001F60D", "\U0001F433",
	"\U00002764\U0000200D\U0001F525", "\U0001F31A", "\U0001F32D", "\U0001F4AF", "\U0001F923",
	"\U000026A1", "\U0001F34C", "\U0001F3C6", "\U0001F494", "\U0001F928", "\U0001F610",
	"\U0001F353", "\U0001F37E", "\U0001F48B", "\U0001F595", "\U0001F608", "\U0001F634",
	"\U0001F62D", "\U0001F913", "\U0001F47B", "\U0001F468\U0000200D\U0001F4BB", "\U0001F440",
	"\U0001F383", "\U0001F648", "\U0001F607", "\U0001F628", "\U0001F91D", "\U0000270D",
	"\U0001F917", "\U0001FAE1", "\U0001F385", "\U0001F384", "\U00002603", "\U0001F485",
	"\U0001F92A", "\U0001F5FF", "\U0001F192", "\U0001F498", "\U0001F649", "\U0001F984",
	"\U0001F618", "\U0001F48A", "\U0001F64A", "\U0001F60E", "\U0001F47E",
	"\U0001F937\U0000200D\U00002642", "\U0001F937", "\U0001F937\U0000200D\U00002640", "\U0001F621",
}

// telegramReaction returns an emoji in the form Telegram accepts as a reaction, and false
// for emoji Telegram doesn't offer as reactions.
func telegramReaction(emoji string) (string, bool) {
	emoji = strings.ReplaceAll(emoji, variationSelector, "")

	return emoji, slices.Contains(reactionEmoji, emoji)
}

// sentCache remembers the channel of each message the bridge sent, as reaction updates
// name no topic. Messages bridged from Telegram are in bridgedCache.
type sentCache = lru.Cache[string, string]

func newSentCache() *sentCache {
	cache, _ := lru.New[string, string](bridgedCacheSize)

	return cache
}

// rememberSent records the channel of a message the bridge sent there.
func (b *Btelegrammt) rememberSent(channel, id string) {
	chat, _, err := parseChannel(channel)
	if err != nil || id == "" {
		return
	}

	messageID, err := strconv.Atoi(id)
	if err != nil {
		return
	}

	b.sent.Add(messageKey(chatPeer(chat), messageID), channel)
}

// chatPeer returns the peer of a chat's Bot API ID, as far as messageKey needs it: only
// supergroups and channels number their own messages.
func chatPeer(chat constant.TDLibPeerID) tg.PeerClass {
	if chat.IsChannel() {
		return &tg.PeerChannel{ChannelID: chat.ToPlain()}
	}

	return nil
}

// messageChannel returns the channel of a message bridged since the start, in either
// direction.
func (b *Btelegrammt) messageChannel(peer tg.PeerClass, id int) (string, bool) {
	key := messageKey(peer, id)

	if bridged, ok := b.bridged.Peek(key); ok {
		return bridged.channel, true
	}

	return b.sent.Peek(key)
}

func (b *Btelegrammt) handleBotMessageReaction(
	_ context.Context, e tg.Entities, u *tg.UpdateBotMessageReaction,
) error {
	if !b.GetBool(cfgReactions) {
		return nil
	}

	for _, rmsg := range b.reactionEvents(e, u) {
		b.Log.Debugf("<= Sending %s %s on message %s in %s to gateway", rmsg.Event, rmsg.Text, rmsg.ID, rmsg.Channel)

		b.Remote <- rmsg
	}

	return nil
}

// reactionEvents turns a change of someone's reactions on a message into the removals and
// additions the gateway expects. The bot's own reactions and custom emoji aren't bridged.
func (b *Btelegrammt) reactionEvents(e tg.Entities, u *tg.UpdateBotMessageReaction) []config.Message {
	if user, ok := u.Actor.(*tg.PeerUser); ok && user.UserID == b.selfID {
		return nil
	}

	channel, ok := b.messageChannel(u.Peer, u.MsgID)
	if !ok {
		b.Log.Debugf("Not bridging a reaction on message %d: not bridged since the start", u.MsgID)

		return nil
	}

	old, current := reactionEmojiOf(u.OldReactions), reactionEmojiOf(u.NewReactions)

	var template config.Message

	template.Account, template.Protocol, template.Channel = b.Account, b.Protocol, channel
	template.ID = strconv.Itoa(u.MsgID)

	template.Username, template.UserID = b.peerName(e, u.Actor)
	if template.Username == "" {
		template.Username = unknownUser
	}

	var events []config.Message

	for _, emoji := range old {
		if !slices.Contains(current, emoji) {
			rmsg := template
			rmsg.Event, rmsg.Text = config.EventReactionRemove, emoji
			events = append(events, rmsg)
		}
	}

	for _, emoji := range current {
		if !slices.Contains(old, emoji) {
			rmsg := template
			rmsg.Event, rmsg.Text = config.EventReactionAdd, emoji
			events = append(events, rmsg)
		}
	}

	return events
}

// reactionEmojiOf returns the standard emoji among reactions, leaving out custom emoji and
// paid reactions.
func reactionEmojiOf(reactions []tg.ReactionClass) []string {
	var emoji []string

	for _, reaction := range reactions {
		if r, ok := reaction.(*tg.ReactionEmoji); ok {
			emoji = append(emoji, r.Emoticon)
		}
	}

	return emoji
}

// sendReaction shows the reaction the gateway wants most recently on a message, as a bot
// can only set one reaction per message. Emoji Telegram doesn't offer are skipped.
func (b *Btelegrammt) sendReaction(ctx context.Context, msg config.Message) error {
	if msg.ID == "" {
		return nil
	}

	if _, ok := telegramReaction(msg.Text); !ok {
		b.Log.Debugf("Not showing reaction %s on message %s: Telegram doesn't offer it", msg.Text, msg.ID)

		return nil
	}

	shown, changed := b.reactions.Update(msg.Channel+" "+msg.ID, msg.Text, msg.Event == config.EventReactionAdd)
	if !changed {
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

	var req tg.MessagesSendReactionRequest

	req.Peer, req.MsgID = peer.InputPeer(), id

	// No reactions removes the bot's reaction.
	req.Reaction = []tg.ReactionClass{}

	if shown != "" {
		emoji, _ := telegramReaction(shown)
		req.Reaction = append(req.Reaction, &tg.ReactionEmoji{Emoticon: emoji})
	}

	_, err = b.client.API().MessagesSendReaction(ctx, &req)
	if err != nil {
		return fmt.Errorf("setting the reaction on message %s in %s: %w", msg.ID, msg.Channel, err)
	}

	return nil
}

// newBotReactions remembers the reactions the gateway wants on as many messages as the
// gateway remembers.
func newBotReactions() *helper.SingleReaction {
	return helper.NewSingleReaction(bridgedCacheSize)
}
