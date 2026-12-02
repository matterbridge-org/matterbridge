package btelegrammt

import (
	"testing"

	"github.com/gotd/td/tg"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/stretchr/testify/assert"
)

func TestAvatarLocation(t *testing.T) {
	e := testEntities()
	e.Users[testUserID].Photo = &tg.UserProfilePhoto{PhotoID: 11}
	e.Users[testUserID].SetAccessHash(12)
	e.Channels[testChannelID].Photo = &tg.ChatPhoto{PhotoID: 21}
	e.Channels[testChannelID].SetAccessHash(22)

	location, ok := avatarLocation(e, testMessage(&tg.PeerChannel{ChannelID: testChannelID},
		&tg.PeerUser{UserID: testUserID}, "hi"))
	if assert.True(t, ok, "a user's photo") {
		assert.Equal(t, &tg.InputPeerPhotoFileLocation{
			Peer: &tg.InputPeerUser{UserID: testUserID, AccessHash: 12}, PhotoID: 11,
		}, location)
	}

	location, ok = avatarLocation(e, testMessage(&tg.PeerChannel{ChannelID: testChannelID}, nil, "hi"))
	if assert.True(t, ok, "a channel post has the channel's photo") {
		assert.Equal(t, &tg.InputPeerPhotoFileLocation{
			Peer: &tg.InputPeerChannel{ChannelID: testChannelID, AccessHash: 22}, PhotoID: 21,
		}, location)
	}

	_, ok = avatarLocation(testEntities(), testMessage(&tg.PeerChannel{ChannelID: testChannelID},
		&tg.PeerUser{UserID: testUserID}, "hi"))
	assert.False(t, ok, "no photo")
}

func TestAvatarCache(t *testing.T) {
	b := newTestBridge("")
	b.General = &config.Protocol{MediaServerDownload: "https://media.example", MediaDownloadPath: "/srv/media"}

	b.cacheAvatar(&config.Message{UserID: "7", Event: config.EventAvatarDownload, Extra: map[string][]any{
		"file": {config.FileInfo{Name: "7.png", SHA: "abc"}},
	}})

	rmsg := config.Message{UserID: "7"}
	b.attachAvatar(t.Context(), testEntities(), testMessage(&tg.PeerChat{ChatID: testChatID}, nil, ""), &rmsg)
	assert.Equal(t, "https://media.example/abc/7.png", rmsg.Avatar, "a cached avatar is linked")

	b.General = &config.Protocol{MediaServerDownload: "https://media.example"}
	rmsg = config.Message{UserID: "7"}
	b.attachAvatar(t.Context(), testEntities(), testMessage(&tg.PeerChat{ChatID: testChatID}, nil, ""), &rmsg)
	assert.Empty(t, rmsg.Avatar, "without MediaDownloadPath there are no avatars")
}
