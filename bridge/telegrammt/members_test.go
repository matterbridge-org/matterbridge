package btelegrammt

import (
	"strconv"
	"testing"

	"github.com/gotd/td/tg"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/stretchr/testify/assert"
)

func serviceMessage(action tg.MessageActionClass, from tg.PeerClass) *tg.MessageService {
	var m tg.MessageService

	m.ID, m.PeerID, m.Action = 5, &tg.PeerChannel{ChannelID: testChannelID}, action
	if from != nil {
		m.SetFromID(from)
	}

	return &m
}

func TestMemberEvents(t *testing.T) {
	const otherUser = 99

	b := newTestBridge("")
	user := strconv.FormatInt(testUserID, 10)

	tests := map[string]struct {
		message *tg.MessageService
		event   string
		users   []string
		names   []string
	}{
		"members added": {
			serviceMessage(&tg.MessageActionChatAddUser{Users: []int64{testUserID, otherUser}}, nil),
			config.EventJoin, []string{user, "99"}, []string{testUsername, unknownUser},
		},
		"joined by link": {
			serviceMessage(&tg.MessageActionChatJoinedByLink{}, &tg.PeerUser{UserID: testUserID}),
			config.EventJoin, []string{user}, []string{testUsername},
		},
		"joined by request": {
			serviceMessage(&tg.MessageActionChatJoinedByRequest{}, &tg.PeerUser{UserID: testUserID}),
			config.EventJoin, []string{user}, []string{testUsername},
		},
		"left": {
			serviceMessage(&tg.MessageActionChatDeleteUser{UserID: testUserID}, nil),
			config.EventLeave, []string{user}, []string{testUsername},
		},
	}

	for name, tc := range tests {
		events := b.memberEvents(testEntities(), tc.message)
		if !assert.Lenf(t, events, len(tc.users), "case '%s' failed", name) {
			continue
		}

		for i, rmsg := range events {
			assert.Equalf(t, tc.event, rmsg.Event, "case '%s' failed", name)
			assert.Equalf(t, tc.users[i], rmsg.UserID, "case '%s' failed", name)
			assert.Equalf(t, tc.names[i], rmsg.Username, "case '%s' failed", name)
			assert.Equalf(t, "-1005643173600", rmsg.Channel, "case '%s' failed", name)
			assert.Equalf(t, b.Account, rmsg.Account, "case '%s' failed", name)
		}
	}

	assert.Empty(t, b.memberEvents(testEntities(), serviceMessage(&tg.MessageActionPinMessage{}, nil)),
		"other service messages aren't bridged")
}
