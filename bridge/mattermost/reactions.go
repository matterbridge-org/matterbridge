package bmattermost

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/matterbridge-org/matterbridge/bridge/helper"
	"github.com/matterbridge/matterclient"
	"github.com/mattermost/mattermost/server/public/model"
)

// skinToneSuffixes are Mattermost's emoji name suffixes for skin tones 1 (lightest) to 5.
var skinToneSuffixes = []string{
	"_light_skin_tone",
	"_medium_light_skin_tone",
	"_medium_skin_tone",
	"_medium_dark_skin_tone",
	"_dark_skin_tone",
}

func isReactionEvent(message *matterclient.Message) bool {
	eventType := message.Raw.EventType()

	return eventType == model.WebsocketEventReactionAdded || eventType == model.WebsocketEventReactionRemoved
}

// handleReaction turns a reaction websocket event into a reaction message, or returns nil
// when it isn't one to bridge.
func (b *Bmattermost) handleReaction(message *matterclient.Message) *config.Message {
	if !b.GetBool("Reactions") {
		return nil
	}

	data, ok := message.Raw.GetData()["reaction"].(string)
	if !ok {
		return nil
	}

	var reaction model.Reaction

	err := json.Unmarshal([]byte(data), &reaction)
	if err != nil {
		b.Log.Errorf("Could not decode reaction: %s", err)
		return nil
	}

	// The bot's own reactions are the ones bridged from elsewhere. Custom emoji can't be
	// shown on other platforms.
	if reaction.UserId == b.mc.User.Id || !model.IsSystemEmojiName(reaction.EmojiName) {
		return nil
	}

	channel := b.getChannelName(reaction.ChannelId)
	if channel == "" {
		channel = b.mc.GetChannelName(reaction.ChannelId)
	}

	var rmsg config.Message

	rmsg.Account, rmsg.Channel, rmsg.ID = b.Account, channel, reaction.PostId
	rmsg.UserID, rmsg.Text = reaction.UserId, gatewayEmojiName(reaction.EmojiName)

	rmsg.Event = config.EventReactionAdd
	if message.Raw.EventType() == model.WebsocketEventReactionRemoved {
		rmsg.Event = config.EventReactionRemove
	}

	return &rmsg
}

// onlyReactionsChanged reports whether an edit leaves the post with the text it was last
// bridged with, as happens when its reactions change. For posts not seen since the bridge
// started, edits to posts with reactions are skipped, as they always were.
func (b *Bmattermost) onlyReactionsChanged(message *matterclient.Message) bool {
	if message.Raw.EventType() != model.WebsocketEventPostEdited {
		return false
	}

	text, ok := b.postTexts.Get(message.Post.Id)
	if !ok {
		return message.Post.HasReactions
	}

	return text == message.Text
}

// rememberPostText keeps the text of a bridged post for onlyReactionsChanged.
func (b *Bmattermost) rememberPostText(message *matterclient.Message) {
	if message.Raw.EventType() == model.WebsocketEventPostDeleted {
		b.postTexts.Remove(message.Post.Id)
		return
	}

	b.postTexts.Add(message.Post.Id, message.Text)
}

// gatewayEmojiName writes a skin tone the way the gateway reads it ("+1::skin-tone-4").
func gatewayEmojiName(name string) string {
	tone := -1

	// The longest match wins: "_medium_light_skin_tone" also ends in "_light_skin_tone".
	for i, suffix := range skinToneSuffixes {
		if strings.HasSuffix(name, suffix) && (tone < 0 || len(suffix) > len(skinToneSuffixes[tone])) {
			tone = i
		}
	}

	if tone < 0 {
		return name
	}

	return fmt.Sprintf("%s::skin-tone-%d", strings.TrimSuffix(name, skinToneSuffixes[tone]), tone+2)
}

// mattermostEmojiName returns a name Mattermost knows for the emoji, or "".
func mattermostEmojiName(emoji string) string {
	suffix := ""
	if tone := helper.SkinTone(emoji); tone > 0 {
		suffix = skinToneSuffixes[tone-1]
	}

	for _, name := range helper.EmojiNames(emoji) {
		if model.IsSystemEmojiName(name + suffix) {
			return name + suffix
		}
	}

	return ""
}

// sendReaction adds or removes the bot's reaction on a post.
func (b *Bmattermost) sendReaction(msg *config.Message) error {
	name := mattermostEmojiName(msg.Text)
	if name == "" {
		b.Log.Debugf("Mattermost has no name for %q", msg.Text)
		return nil
	}

	var reaction model.Reaction

	reaction.UserId, reaction.PostId, reaction.EmojiName = b.mc.User.Id, msg.ID, name

	if msg.Event == config.EventReactionAdd {
		_, _, err := b.mc.Client.SaveReaction(context.TODO(), &reaction)

		return err
	}

	_, err := b.mc.Client.DeleteReaction(context.TODO(), &reaction)

	return err
}
