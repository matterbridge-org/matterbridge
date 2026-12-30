package bslack

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/sirupsen/logrus"
	"github.com/slack-go/slack"
)

// populateReceivedMessage shapes the initial Matterbridge message that we will forward to the
// router before we apply message-dependent modifications.
func (b *Bslack) populateReceivedMessage(msg *slack.Msg, channel string, edited bool) (*config.Message, error) {
	// Use our own func because rtm.GetChannelInfo doesn't work for private channels.
	schan, err := b.channels.getChannelByID(channel)
	if err != nil {
		return nil, err
	}

	rmsg := &config.Message{
		Text:     msg.Text,
		Channel:  schan.Name,
		Account:  b.Account,
		ID:       msg.Timestamp,
		Extra:    make(map[string][]any),
		ParentID: msg.ThreadTimestamp,
		Protocol: b.Protocol,
	}
	if b.useChannelID {
		rmsg.Channel = "ID:" + schan.ID
	}

	// Handle 'edit' messages
	if edited {
		// For edits, only submessage has thread ts. (and previous message too?)
		// Ensures edits to threaded messages maintain their prefix hint on the
		// unthreaded end.
		rmsg.ParentID = msg.ThreadTimestamp

		if !b.GetBool(editDisableConfig) {
			rmsg.ID = msg.Timestamp
			if msg.ThreadTimestamp != msg.Timestamp {
				b.Log.Debugf("edited msg %#v", msg)
				rmsg.Text = msg.Text + b.GetString(editSuffixConfig)
			}
		}
	}

	if err = b.populateMessageWithUserInfo(msg, rmsg); err != nil {
		return nil, err
	}
	return rmsg, err
}

var ErrNoUserInfo = errors.New("could not find information for user")

func (b *Bslack) populateMessageWithUserInfo(msg *slack.Msg, rmsg *config.Message) error {
	if msg.SubType == sMessageDeleted || msg.SubType == sFileComment {
		return nil
	}

	// First, deal with bot-originating messages but only do so when not using webhooks:
	// we would not be able to distinguish which bot would be sending them.
	if err := b.populateMessageWithBotInfo(msg.BotID, msg.Username, rmsg); err != nil {
		return err
	}

	// Second, deal with "real" users if we have the necessary information.
	var userID string
	switch {
	case msg.User != "":
		userID = msg.User
	default:
		return nil
	}

	user := b.users.getUser(userID)
	if user == nil {
		return fmt.Errorf("%w: id %s", ErrNoUserInfo, msg.User)
	}

	rmsg.UserID = user.ID
	rmsg.Username = user.Name
	if user.Profile.DisplayName != "" {
		rmsg.Username = user.Profile.DisplayName
	}
	if b.GetBool("UseFullName") && user.Profile.RealName != "" {
		rmsg.Username = user.Profile.RealName
	}
	return nil
}

func (b *Bslack) populateMessageWithBotInfo(botID string, username string, rmsg *config.Message) error {
	if botID == "" || b.GetString(outgoingWebhookConfig) != "" {
		return nil
	}

	var err error
	var bot *slack.Bot
	for {
		bot, err = b.sc.GetBotInfo(slack.GetBotInfoParameters{
			Bot: botID,
		})
		if err == nil {
			break
		}

		if err = handleRateLimit(b.Log, err); err != nil {
			b.Log.Errorf("Could not retrieve bot information: %#v", err)
			return err
		}
	}
	b.Log.Debugf("Found bot %#v", bot)

	if bot.Name != "" {
		rmsg.Username = bot.Name
		if username != "" {
			rmsg.Username = username
		}
		rmsg.UserID = bot.ID
	}
	return nil
}

var (
	mentionRE        = regexp.MustCompile(`<@([a-zA-Z0-9]+)>`)
	channelRE        = regexp.MustCompile(`<#[a-zA-Z0-9]+\|(.+?)>`)
	variableRE       = regexp.MustCompile(`<!((?:subteam\^)?[a-zA-Z0-9]+)(?:\|@?(.+?))?>`)
	urlRE            = regexp.MustCompile(`<([^<\|]+)\|([^>]+)>`)
	codeFenceRE      = regexp.MustCompile(`(?m)^` + "```" + `\w+$`)
	topicOrPurposeRE = regexp.MustCompile(`(?s)(@.+) (cleared|set)(?: the)? channel (topic|purpose)(?:: (.*))?`)
)

func (b *Bslack) extractTopicOrPurpose(text string) (string, string) {
	r := topicOrPurposeRE.FindStringSubmatch(text)
	if len(r) == 5 {
		action, updateType, extracted := r[2], r[3], r[4]
		switch action {
		case "set":
			return updateType, extracted
		case "cleared":
			return updateType, ""
		}
	}
	b.Log.Warnf("Encountered channel topic or purpose change message with unexpected format: %s", text)
	return "unknown", ""
}

// @see https://api.slack.com/docs/message-formatting#linking_to_channels_and_users
func (b *Bslack) replaceMention(text string) string {
	replaceFunc := func(match string) string {
		userID := strings.Trim(match, "@<>")
		if username := b.users.getUsername(userID); userID != "" {
			return "@" + username
		}
		return match
	}
	return mentionRE.ReplaceAllStringFunc(text, replaceFunc)
}

// @see https://api.slack.com/docs/message-formatting#linking_to_channels_and_users
func (b *Bslack) replaceChannel(text string) string {
	for _, r := range channelRE.FindAllStringSubmatch(text, -1) {
		text = strings.Replace(text, r[0], "#"+r[1], 1)
	}
	return text
}

// @see https://api.slack.com/docs/message-formatting#variables
func (b *Bslack) replaceVariable(text string) string {
	for _, r := range variableRE.FindAllStringSubmatch(text, -1) {
		if r[2] != "" {
			text = strings.Replace(text, r[0], "@"+r[2], 1)
		} else {
			text = strings.Replace(text, r[0], "@"+r[1], 1)
		}
	}
	return text
}

// @see https://api.slack.com/docs/message-formatting#linking_to_urls
func (b *Bslack) replaceURL(text string) string {
	return urlRE.ReplaceAllString(text, "[${2}](${1})")
}

func (b *Bslack) replaceb0rkedMarkDown(text string) string {
	// taken from https://github.com/mattermost/mattermost-server/blob/master/app/slackimport.go
	//
	regexReplaceAllString := []struct {
		regex *regexp.Regexp
		rpl   string
	}{
		// bold
		{
			regexp.MustCompile(`(^|[\s.;,])\*(\S[^*\n]+)\*`),
			"$1**$2**",
		},
		// strikethrough
		{
			regexp.MustCompile(`(^|[\s.;,])\~(\S[^~\n]+)\~`),
			"$1~~$2~~",
		},
		// single paragraph blockquote
		// Slack converts > character to &gt;
		{
			regexp.MustCompile(`(?sm)^&gt;`),
			">",
		},
	}
	for _, rule := range regexReplaceAllString {
		text = rule.regex.ReplaceAllString(text, rule.rpl)
	}
	return text
}

func (b *Bslack) replaceCodeFence(text string) string {
	return codeFenceRE.ReplaceAllString(text, "```")
}

// getUsersInConversation returns an array of userIDs that are members of channelID
func (b *Bslack) getUsersInConversation(channelID string) ([]string, error) {
	channelMembers := []string{}
	for {
		queryParams := &slack.GetUsersInConversationParameters{
			ChannelID: channelID,
		}

		members, nextCursor, err := b.sc.GetUsersInConversation(queryParams)
		if err != nil {
			if err = handleRateLimit(b.Log, err); err != nil {
				return channelMembers, fmt.Errorf("Could not retrieve users in channels: %#v", err)
			}
			continue
		}

		channelMembers = append(channelMembers, members...)

		if nextCursor == "" {
			break
		}
		queryParams.Cursor = nextCursor
	}
	return channelMembers, nil
}

func handleRateLimit(log *logrus.Entry, err error) error {
	rateLimit, ok := err.(*slack.RateLimitedError)
	if !ok {
		return err
	}
	log.Infof("Rate-limited by Slack. Sleeping for %v", rateLimit.RetryAfter)
	time.Sleep(rateLimit.RetryAfter)
	return nil
}

// smlog slack socketmode logger shim for logrus logger
// all messages will be logged with level debug
//
// CAVEAT: due to logrus' limitation, the logged source location is inaccurate
// and it's impossible to inject custom caller location information for logging
type smlog struct {
	*logrus.Entry
}

// Output output given message to the logger
func (l *smlog) Output(skip int, msg string) error {
	l.Debug(msg)

	return nil
}

// blockID is the ID of the blocks of the messages we send.
func (b *Bslack) blockID() string {
	return "matterbridge_" + b.uuid
}

// setActingBotID stores the bot ID of our token, if it is a bot token.
func (b *Bslack) setActingBotID() {
	si, err := b.sc.AuthTest()
	if err != nil {
		b.Log.Errorf("Slack AuthTest failed %#v", err)

		return
	}

	b.actingBotID = si.BotID
}

// isOwnMessage tells whether we posted msg: Slack can rewrite the markdown
// block we send into other blocks, losing its ID, so the bot ID is checked too.
func (b *Bslack) isOwnMessage(msg *slack.Msg) bool {
	if b.actingBotID != "" && msg.BotID == b.actingBotID {
		return true
	}

	for _, block := range msg.Blocks.BlockSet {
		if block.ID() == b.blockID() {
			return true
		}
	}

	return false
}

// clipMessage clips text to length characters (Slack counts characters, not
// bytes), ending it with the clipping message.
func clipMessage(text string, length int, clippingMessage string) string {
	if clippingMessage == "" {
		clippingMessage = " <clipped message>"
	}

	runes := []rune(text)
	if len(runes) <= length {
		return text
	}

	return string(runes[:length-len([]rune(clippingMessage))]) + clippingMessage
}
