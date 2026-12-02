package btelegrammt

import (
	"testing"

	"github.com/gotd/td/tg"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReplyParent(t *testing.T) {
	inChannel := &tg.PeerChannel{ChannelID: testChannelID}

	tests := map[string]struct {
		header *tg.MessageReplyHeader
		want   int
		reply  bool
	}{
		"not a reply":                 {nil, 0, false},
		"a reply":                     {&tg.MessageReplyHeader{ReplyToMsgID: 3}, 3, true},
		"a plain message in a topic":  {&tg.MessageReplyHeader{ForumTopic: true, ReplyToMsgID: 2}, 0, false},
		"a reply in a topic":          {&tg.MessageReplyHeader{ForumTopic: true, ReplyToMsgID: 3, ReplyToTopID: 2}, 3, true},
		"a reply to the topic itself": {&tg.MessageReplyHeader{ForumTopic: true, ReplyToMsgID: 2, ReplyToTopID: 2}, 0, false},
		"a reply to another chat": {
			&tg.MessageReplyHeader{ReplyToMsgID: 3, ReplyToPeerID: &tg.PeerChannel{ChannelID: 1}}, 0, false,
		},
	}

	for name, tc := range tests {
		m := testMessage(inChannel, nil, "hi")
		if tc.header != nil {
			m.ReplyTo = tc.header
		}

		parent, ok := replyParent(m)
		assert.Equalf(t, tc.reply, ok, "case '%s' failed", name)
		assert.Equalf(t, tc.want, parent, "case '%s' failed", name)
	}
}

func TestForwardedFrom(t *testing.T) {
	b := newTestBridge("")
	e := testEntities()

	forwarded := func(header tg.MessageFwdHeader) *tg.Message {
		m := testMessage(&tg.PeerChat{ChatID: testChatID}, nil, "hi")
		m.SetFwdFrom(header)

		return m
	}

	_, ok := b.forwardedFrom(e, testMessage(&tg.PeerChat{ChatID: testChatID}, nil, "hi"))
	assert.False(t, ok, "a message that isn't forwarded")

	from, _ := b.forwardedFrom(e, forwarded(tg.MessageFwdHeader{FromID: &tg.PeerUser{UserID: testUserID}}))
	assert.Equal(t, "joe", from, "a user by the sender rules")

	from, _ = b.forwardedFrom(e, forwarded(tg.MessageFwdHeader{FromID: &tg.PeerChannel{ChannelID: testChannelID}}))
	assert.Equal(t, "Test channel", from, "a chat by its title")

	from, _ = b.forwardedFrom(e, forwarded(tg.MessageFwdHeader{FromName: "Hidden"}))
	assert.Equal(t, "Hidden", from, "a user who hides their account by the name they show")

	from, _ = b.forwardedFrom(e, forwarded(tg.MessageFwdHeader{}))
	assert.Equal(t, unknownUser, from)
}

func TestQuote(t *testing.T) {
	assert.Equal(t, "hi (re @joe: hello)", newTestBridge("").quote("hi", "joe", "hello"), "the default format")
	assert.Equal(t, "joe said hello; hi",
		newTestBridge("quoteformat=\"{QUOTENICK} said {QUOTEMESSAGE}; {MESSAGE}\"\n").quote("hi", "joe", "hello"))

	limited := newTestBridge("QuoteLengthLimit=3\n")
	assert.Equal(t, "hi (re @joe: hél...)", limited.quote("hi", "joe", "héllo"), "cut at QuoteLengthLimit characters")
	assert.Equal(t, "hi (re @joe: hél)", limited.quote("hi", "joe", "hél"), "no ... when nothing was cut")
}

func TestQuoted(t *testing.T) {
	b := newTestBridge("")
	user := testEntities().Users[testUserID]

	replied := testMessage(&tg.PeerChat{ChatID: testChatID}, &tg.PeerUser{UserID: testUserID}, "the original")

	nick, text, err := b.quoted(&tg.MessagesMessages{
		Messages: []tg.MessageClass{replied}, Users: []tg.UserClass{user},
	})
	require.NoError(t, err)
	assert.Equal(t, user.Username, nick, "the sender by the sender rules")
	assert.Equal(t, "the original", text)

	_, _, err = b.quoted(&tg.MessagesMessages{Messages: []tg.MessageClass{&tg.MessageEmpty{ID: 3}}})
	assert.ErrorIs(t, err, errNoReplied, "a deleted message isn't quoted")
}

func TestDecorate(t *testing.T) {
	b := newTestBridge("")
	m := testMessage(&tg.PeerChat{ChatID: testChatID}, &tg.PeerUser{UserID: testUserID}, "hi")
	m.SetFwdFrom(tg.MessageFwdHeader{FromID: &tg.PeerChannel{ChannelID: testChannelID}})

	rmsg := config.Message{Text: "hi"}
	b.decorate(t.Context(), testEntities(), m, &rmsg)
	assert.Equal(t, "Forwarded from Test channel: hi", rmsg.Text)
	assert.Empty(t, rmsg.ParentID, "a forward isn't a reply")
}

func TestReplyTo(t *testing.T) {
	assert.Nil(t, replyTo(0, 0), "a plain message")
	assert.Nil(t, replyTo(generalTopic, 0), "the General topic takes plain messages")
	assert.Equal(t, &tg.InputReplyToMessage{ReplyToMsgID: 2}, replyTo(2, 0), "a message in a topic")
	assert.Equal(t, &tg.InputReplyToMessage{ReplyToMsgID: 5}, replyTo(0, 5), "a reply")
	assert.Equal(t, &tg.InputReplyToMessage{ReplyToMsgID: 5, TopMsgID: 2}, replyTo(2, 5),
		"a reply in a topic names the topic too")
	assert.Equal(t, &tg.InputReplyToMessage{ReplyToMsgID: 5}, replyTo(generalTopic, 5), "a reply in General")
}
