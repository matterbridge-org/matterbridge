package gateway

import (
	"slices"
	"strings"
	"testing"

	"github.com/matterbridge-org/matterbridge/bridge"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/matterbridge-org/matterbridge/gateway/bridgemap"
	"github.com/stretchr/testify/assert"
)

var reactionTestConfig = []byte(`
[discord.test]
server=""
Reactions=true
[slack.test]
server=""
Reactions=true
[mattermost.test]
server=""
[irc.test]
server=""
Reactions=true

[[gateway]]
    name = "bridge1"
    enable=true

    [[gateway.inout]]
    account = "discord.test"
    channel = "general"

    [[gateway.inout]]
    account = "discord.test"
    channel = "other"

    [[gateway.inout]]
    account = "slack.test"
    channel = "testing"

    [[gateway.inout]]
    account = "mattermost.test"
    channel = "town"

    [[gateway.inout]]
    account = "irc.test"
    channel = "#test"
`)

const (
	testDiscord    = "discord"
	testMattermost = "mattermost"
	testSlack      = "slack"

	testDiscordChannel    = "general"
	testDiscordAccount    = "discord.test"
	testSlackAccount      = "slack.test"
	testMattermostAccount = "mattermost.test"

	testOriginalID = "orig"
)

// withReactionSupport marks protocols as supporting reactions for the length of a test.
func withReactionSupport(t *testing.T, protocols ...string) {
	t.Helper()

	for _, p := range protocols {
		if _, ok := bridgemap.ReactionSupport[p]; ok {
			continue
		}

		bridgemap.ReactionSupport[p] = struct{}{}

		t.Cleanup(func() { delete(bridgemap.ReactionSupport, p) })
	}
}

func TestReactionsEnabled(t *testing.T) {
	withReactionSupport(t, testDiscord, testMattermost)

	gw := maketestRouter(reactionTestConfig).Gateways["bridge1"]

	tests := map[string]struct {
		account string
		enabled bool
	}{
		"supported and turned on":         {account: testDiscordAccount, enabled: true},
		"supported but not turned on":     {account: testMattermostAccount, enabled: false},
		"turned on but not supported":     {account: "irc.test", enabled: false},
		"turned on, support not declared": {account: testSlackAccount, enabled: false},
	}

	for name, tc := range tests {
		assert.Equalf(t, tc.enabled, reactionsEnabled(gw.Bridges[tc.account]), "case '%s' failed", name)
	}
}

func TestReactionDestMsgID(t *testing.T) {
	gw := maketestRouter(reactionTestConfig).Gateways["bridge1"]

	discord := gw.Bridges[testDiscordAccount]
	slack := gw.Bridges[testSlackAccount]
	general := gw.Channels["generaldiscord.test"]
	other := gw.Channels["otherdiscord.test"]
	slackChannel := gw.Channels["testingslack.test"]

	// A message posted in Discord #general, copied to Discord #other and Slack, as the
	// router records it.
	gw.Messages.Add("discord orig", []*BrMsgID{
		{br: discord, ID: "discord copy-other", ChannelID: other.ID},
		{br: slack, ID: "slack copy-slack", ChannelID: slackChannel.ID},
	})
	gw.Origins.Add("discord orig", general.ID)

	var onOriginal, onSlackCopy, unknown config.Message

	onOriginal.Protocol, onOriginal.ID = testDiscord, testOriginalID
	onSlackCopy.Protocol, onSlackCopy.ID = testSlack, "copy-slack"
	unknown.Protocol, unknown.ID = testDiscord, "missing"

	tests := map[string]struct {
		msg  *config.Message
		dest *config.ChannelInfo
		want string
	}{
		"reaction on the original reaches a copy":        {msg: &onOriginal, dest: slackChannel, want: "copy-slack"},
		"reaction on a copy reaches the original":        {msg: &onSlackCopy, dest: general, want: testOriginalID},
		"same protocol, other channel gets its own copy": {msg: &onSlackCopy, dest: other, want: "copy-other"},
		"unknown message reaches nothing":                {msg: &unknown, dest: slackChannel, want: ""},
		"channel with no copy that isn't the origin":     {msg: &onOriginal, dest: gw.Channels["townmattermost.test"], want: ""},
	}

	for name, tc := range tests {
		dest := gw.Bridges[tc.dest.Account]
		assert.Equalf(t, tc.want, gw.reactionDestMsgID(tc.msg, dest, tc.dest), "case '%s' failed", name)
	}
}

func TestIgnoreReactionFromDisabledBridge(t *testing.T) {
	withReactionSupport(t, testDiscord, testMattermost)

	gw := maketestRouter(reactionTestConfig).Gateways["bridge1"]

	tests := map[string]struct {
		account string
		event   string
		ignored bool
	}{
		"reaction from a bridge with reactions on":   {account: testDiscordAccount, event: config.EventReactionAdd, ignored: false},
		"reaction from a bridge with reactions off":  {account: testMattermostAccount, event: config.EventReactionRemove, ignored: true},
		"normal message from a bridge with them off": {account: testMattermostAccount, event: "", ignored: false},
	}

	for name, tc := range tests {
		var msg config.Message

		msg.Account, msg.Event, msg.Text = tc.account, tc.event, "👍"

		assert.Equalf(t, tc.ignored, gw.ignoreMessage(&msg), "case '%s' failed", name)
	}
}

// recordingBridger logs what a destination was asked to send, as
// "account channel event ID emoji".
type recordingBridger struct {
	bridge.Bridger

	account string
	sent    *[]string
}

func (r *recordingBridger) Send(msg config.Message) (string, error) {
	*r.sent = append(*r.sent, strings.Join([]string{r.account, msg.Channel, msg.Event, msg.ID, msg.Text}, " "))

	return "", nil
}

// reactionTestGateway returns a gateway with a message posted in Discord #general and
// copied to Discord #other and Slack, and the log its Discord and Slack bridges send to.
func reactionTestGateway(t *testing.T) (*Gateway, *[]string) {
	t.Helper()

	withReactionSupport(t, testDiscord, testSlack)

	gw := maketestRouter(reactionTestConfig).Gateways["bridge1"]
	sent := &[]string{}

	for _, account := range []string{testDiscordAccount, testSlackAccount} {
		br := gw.Bridges[account]
		br.Bridger = &recordingBridger{Bridger: br.Bridger, account: account, sent: sent}
	}

	gw.Messages.Add("discord orig", []*BrMsgID{
		{br: gw.Bridges[testDiscordAccount], ID: "discord copy-other", ChannelID: "otherdiscord.test"},
		{br: gw.Bridges[testSlackAccount], ID: "slack copy-slack", ChannelID: "testingslack.test"},
	})
	gw.Origins.Add("discord orig", "generaldiscord.test")

	return gw, sent
}

// routeReaction passes a reaction through the gateway as the router does and returns
// what was sent, sorted.
func routeReaction(gw *Gateway, sent *[]string, account, channel, user, event, id, emoji string) []string {
	var msg config.Message

	msg.Account, msg.Channel, msg.UserID = account, channel, user
	msg.Protocol = gw.Bridges[account].Protocol
	msg.Event, msg.ID, msg.Text = event, id, emoji

	*sent = nil

	if gw.ignoreMessage(&msg) {
		return nil
	}

	gw.modifyMessage(&msg)
	gw.recordReaction(&msg)

	for _, br := range gw.Bridges {
		gw.handleMessage(&msg, br)
	}

	slices.Sort(*sent)

	return *sent
}

// What reactionTestGateway's bridges log for the bot's reactions.
const (
	sentSlackAdd      = "slack.test testing reaction_add copy-slack 👍"
	sentGeneralAdd    = "discord.test general reaction_add orig 👍"
	sentGeneralRemove = "discord.test general reaction_remove orig 👍"
	sentOtherAdd      = "discord.test other reaction_add copy-other 👍"
	sentOtherRemove   = "discord.test other reaction_remove copy-other 👍"

	testSlackChannel = "testing"
	testSlackCopy    = "copy-slack"
	testAnn          = "ann"
)

type reactionStep struct {
	account, channel, user, event, id string
	want                              []string
}

var reactionStateTests = map[string][]reactionStep{
	"first reactor adds, last removal removes": {
		{testSlackAccount, testSlackChannel, testAnn, config.EventReactionAdd, testSlackCopy, []string{sentGeneralAdd, sentOtherAdd}},
		{testSlackAccount, testSlackChannel, "bob", config.EventReactionAdd, testSlackCopy, nil},
		{testSlackAccount, testSlackChannel, testAnn, config.EventReactionRemove, testSlackCopy, nil},
		{testSlackAccount, testSlackChannel, "bob", config.EventReactionRemove, testSlackCopy, []string{sentGeneralRemove, sentOtherRemove}},
	},
	"a reactor on the destination itself doesn't count": {
		{testSlackAccount, testSlackChannel, testAnn, config.EventReactionAdd, testSlackCopy, []string{sentGeneralAdd, sentOtherAdd}},
		{testDiscordAccount, testDiscordChannel, "cat", config.EventReactionAdd, testOriginalID, []string{sentSlackAdd}},
		// Only cat's reaction is left, and it is in #general already.
		{testSlackAccount, testSlackChannel, testAnn, config.EventReactionRemove, testSlackCopy, []string{sentGeneralRemove}},
	},
	"the same user on another bridge is another reactor": {
		{testSlackAccount, testSlackChannel, testAnn, config.EventReactionAdd, testSlackCopy, []string{sentGeneralAdd, sentOtherAdd}},
		{testDiscordAccount, "other", testAnn, config.EventReactionAdd, "copy-other", []string{sentSlackAdd}},
	},
	"unknown removal removes": {
		{testSlackAccount, testSlackChannel, "dan", config.EventReactionRemove, testSlackCopy, []string{sentGeneralRemove, sentOtherRemove}},
	},
}

func TestReactionState(t *testing.T) {
	for name, steps := range reactionStateTests {
		gw, sent := reactionTestGateway(t)

		for i, s := range steps {
			got := routeReaction(gw, sent, s.account, s.channel, s.user, s.event, s.id, "👍")
			assert.Equalf(t, s.want, got, "case '%s' step %d failed", name, i+1)
		}
	}
}

func TestReactionEmojiNormalised(t *testing.T) {
	tests := map[string]struct {
		emoji string
		want  []string
	}{
		"name becomes the character": {emoji: "thumbsup", want: []string{sentSlackAdd}},
		"character stays":            {emoji: "👍", want: []string{sentSlackAdd}},
		"custom emoji is dropped":    {emoji: "blobcat:123456789", want: nil},
	}

	for name, tc := range tests {
		gw, sent := reactionTestGateway(t)
		got := routeReaction(gw, sent, testDiscordAccount, testDiscordChannel, testAnn, config.EventReactionAdd, testOriginalID, tc.emoji)

		// Discord #other gets the reaction too; only Slack matters here.
		got = slices.DeleteFunc(got, func(s string) bool { return strings.HasPrefix(s, testDiscordAccount) })
		assert.Equalf(t, tc.want, got, "case '%s' failed", name)
	}
}
