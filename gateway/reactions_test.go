package gateway

import (
	"testing"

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
