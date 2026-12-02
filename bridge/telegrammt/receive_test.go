package btelegrammt

import (
	"testing"

	"github.com/gotd/td/tg"
	"github.com/stretchr/testify/assert"
)

const (
	testChannelID = 5643173600
	testChatID    = 5469998695
	testUserID    = 2072504908
	testUsername  = "joe"
)

func testMessage(peer tg.PeerClass, from tg.PeerClass, text string) *tg.Message {
	var m tg.Message

	m.ID, m.PeerID, m.Message = 4, peer, text
	if from != nil {
		m.SetFromID(from)
	}

	return &m
}

func testEntities() tg.Entities {
	var user tg.User

	user.ID, user.Username, user.FirstName, user.LastName = testUserID, testUsername, "Joe", "Example"

	var channel tg.Channel

	channel.ID, channel.Title = testChannelID, "Test channel"

	var e tg.Entities

	e.Users = map[int64]*tg.User{user.ID: &user}
	e.Channels = map[int64]*tg.Channel{channel.ID: &channel}

	return e
}

func TestChannelID(t *testing.T) {
	channelID := func(m *tg.Message) string { return channelID(m.PeerID, m.ReplyTo) }

	assert.Equal(t, "-5469998695", channelID(testMessage(&tg.PeerChat{ChatID: testChatID}, nil, "")),
		"a basic group has the Bot API form -<id>")
	assert.Equal(t, "-1005643173600", channelID(testMessage(&tg.PeerChannel{ChannelID: testChannelID}, nil, "")),
		"a supergroup or channel has the Bot API form -100<id>")

	inTopic := testMessage(&tg.PeerChannel{ChannelID: testChannelID}, nil, "")
	inTopic.ReplyTo = &tg.MessageReplyHeader{ForumTopic: true, ReplyToMsgID: 2}
	assert.Equal(t, "-1005643173600/2", channelID(inTopic), "a message in a topic names the topic")

	replyInTopic := testMessage(&tg.PeerChannel{ChannelID: testChannelID}, nil, "")
	replyInTopic.ReplyTo = &tg.MessageReplyHeader{ForumTopic: true, ReplyToMsgID: 3, ReplyToTopID: 2}
	assert.Equal(t, "-1005643173600/2", channelID(replyInTopic), "a reply in a topic names the topic, not the replied message")

	reply := testMessage(&tg.PeerChannel{ChannelID: testChannelID}, nil, "")
	reply.ReplyTo = &tg.MessageReplyHeader{ReplyToMsgID: 3}
	assert.Equal(t, "-1005643173600", channelID(reply), "a reply outside topics names no topic")
}

func TestToRemote(t *testing.T) {
	b := newTestBridge("")
	e := testEntities()
	user := &tg.PeerUser{UserID: testUserID}

	rmsg, ok := b.toRemote(e, testMessage(&tg.PeerChat{ChatID: testChatID}, user, "hello"))
	if assert.True(t, ok, "a text message is bridged") {
		assert.Equal(t, "telegrammt.test", rmsg.Account)
		assert.Equal(t, "-5469998695", rmsg.Channel)
		assert.Equal(t, "4", rmsg.ID)
		assert.Equal(t, "hello", rmsg.Text)
		assert.Equal(t, "2072504908", rmsg.UserID)
	}

	own := testMessage(&tg.PeerChat{ChatID: testChatID}, user, "hello")
	own.Out = true

	_, ok = b.toRemote(e, own)
	assert.False(t, ok, "the bot's own messages aren't bridged back")

	_, ok = b.toRemote(e, testMessage(&tg.PeerChat{ChatID: testChatID}, user, ""))
	assert.False(t, ok, "messages without text aren't bridged yet")

	_, ok = b.toRemote(e, &tg.MessageService{ID: 1, PeerID: &tg.PeerChat{ChatID: testChatID}})
	assert.False(t, ok, "service messages aren't bridged")
}

func TestSender(t *testing.T) {
	e := testEntities()
	inGroup := &tg.PeerChat{ChatID: testChatID}
	byUser := testMessage(inGroup, &tg.PeerUser{UserID: testUserID}, "hi")

	tests := map[string]struct {
		settings string
		want     string
	}{
		"username by default": {"", "joe"},
		"first name":          {"UseFirstName=true\n", "Joe"},
		"full name":           {"UseFullName=true\n", "Joe Example"},
	}

	for name, tc := range tests {
		got, id := newTestBridge(tc.settings).sender(e, byUser)
		assert.Equalf(t, tc.want, got, "case '%s' failed", name)
		assert.Equalf(t, "2072504908", id, "case '%s' failed", name)
	}

	b := newTestBridge("")

	noUsername := testEntities()
	noUsername.Users[testUserID].Username = ""
	got, _ := b.sender(noUsername, byUser)
	assert.Equal(t, "Joe", got, "without a username the first name is used")

	asChannel := testMessage(inGroup, &tg.PeerChannel{ChannelID: testChannelID}, "hi")
	got, id := b.sender(e, asChannel)
	assert.Equal(t, "Test channel", got, "a chat posting as itself without a username shows its title")
	assert.Equal(t, "-1005643173600", id, "a chat's ID has the Bot API form")

	withUsername := testEntities()
	withUsername.Channels[testChannelID].Username = "testchannel"
	got, _ = b.sender(withUsername, asChannel)
	assert.Equal(t, "testchannel", got, "a chat posting as itself shows its username first")

	post := testMessage(&tg.PeerChannel{ChannelID: testChannelID}, nil, "news")
	got, _ = b.sender(e, post)
	assert.Equal(t, "Test channel", got, "a broadcast post comes from the channel")

	var empty tg.Entities

	post.PostAuthor = "Editor"
	got, _ = b.sender(empty, post)
	assert.Equal(t, "Editor", got, "without the channel's details the post's signature is used")

	got, _ = b.sender(empty, byUser)
	assert.Equal(t, unknownUser, got, "without any details the sender is unknown")
}
