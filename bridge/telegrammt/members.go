package btelegrammt

import (
	"strconv"

	"github.com/gotd/td/tg"
	"github.com/matterbridge-org/matterbridge/bridge/config"
)

const (
	joinedText = "joined chat"
	leftText   = "left chat"
)

// relayService sends members joining and leaving a chat to the gateway, as the Bot API
// bridge did with new_chat_members and left_chat_member. Other service messages, such as
// pinned messages or title changes, aren't bridged.
func (b *Btelegrammt) relayService(e tg.Entities, m *tg.MessageService) {
	if m.Out {
		return
	}

	for _, rmsg := range b.memberEvents(e, m) {
		b.Log.Debugf("<= Sending %s of %s on %s to gateway", rmsg.Event, rmsg.Username, b.Account)

		b.Remote <- rmsg
	}
}

// memberEvents returns a join or leave event for each member a service message names.
func (b *Btelegrammt) memberEvents(e tg.Entities, m *tg.MessageService) []config.Message {
	var (
		users       []int64
		event, text string
	)

	switch action := m.Action.(type) {
	case *tg.MessageActionChatAddUser:
		users, event, text = action.Users, config.EventJoin, joinedText
	case *tg.MessageActionChatJoinedByLink, *tg.MessageActionChatJoinedByRequest:
		// The member who joined sent the service message.
		if from, ok := m.FromID.(*tg.PeerUser); ok {
			users = []int64{from.UserID}
		}

		event, text = config.EventJoin, joinedText
	case *tg.MessageActionChatDeleteUser:
		users, event, text = []int64{action.UserID}, config.EventLeave, leftText
	default:
		return nil
	}

	channel := channelID(m.PeerID, m.ReplyTo)
	events := make([]config.Message, 0, len(users))

	for _, id := range users {
		var rmsg config.Message

		rmsg.Account, rmsg.Protocol, rmsg.Channel = b.Account, b.Protocol, channel
		rmsg.Event, rmsg.Text, rmsg.UserID = event, text, strconv.FormatInt(id, 10)

		rmsg.Username = unknownUser
		if user, ok := e.Users[id]; ok && b.userName(user) != "" {
			rmsg.Username = b.userName(user)
		}

		events = append(events, rmsg)
	}

	return events
}
