package btelegrammt

import (
	"context"
	"sync"

	"github.com/gotd/td/tg"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/matterbridge-org/matterbridge/bridge/helper"
)

// avatarCache maps senders' IDs to the SHA the media server stored their avatar under.
// The gateway fills it: it returns each avatar sent to it once the media server has it.
type avatarCache struct {
	mu  sync.Mutex
	sha map[string]string
}

func newAvatarCache() *avatarCache {
	return &avatarCache{mu: sync.Mutex{}, sha: make(map[string]string)}
}

// attachAvatar gives a message its sender's avatar on the media server, as the Bot API
// bridge did. An avatar not there yet is sent to the gateway to put it there, so later
// messages have it; this needs MediaServerDownload and MediaDownloadPath.
func (b *Btelegrammt) attachAvatar(ctx context.Context, e tg.Entities, m *tg.Message, rmsg *config.Message) {
	if b.General == nil || b.General.MediaServerDownload == "" || b.General.MediaDownloadPath == "" {
		return
	}

	b.avatars.mu.Lock()
	rmsg.Avatar = helper.GetAvatar(b.avatars.sha, rmsg.UserID, b.General)
	b.avatars.mu.Unlock()

	if rmsg.Avatar != "" {
		return
	}

	location, ok := avatarLocation(e, m)
	if !ok {
		return
	}

	data, err := b.download(ctx, location)
	if err != nil {
		b.Log.Errorf("Unable to download the avatar of %s: %s", rmsg.UserID, err)

		return
	}

	var avatar config.Message

	avatar.Account, avatar.Channel, avatar.UserID = b.Account, rmsg.Channel, rmsg.UserID
	avatar.Username, avatar.Text, avatar.Event = "system", "avatar", config.EventAvatarDownload
	avatar.Extra = make(map[string][]any)

	// helper.GetAvatar names every avatar <user ID>.png. Telegram doesn't give the size
	// of a profile photo before it's downloaded, so the limits are checked afterwards.
	name := rmsg.UserID + ".png"

	err = helper.HandleDownloadSize(b.Log, &avatar, name, int64(len(data)), b.General)
	if err != nil {
		b.Log.Errorf("Not bridging the avatar of %s: %s", rmsg.UserID, err)

		return
	}

	helper.HandleDownloadData(b.Log, &avatar, name, avatar.Text, "", &data, b.General)

	b.Remote <- avatar
}

// avatarLocation returns the small profile photo of a message's sender: a user, or a chat
// posting as itself.
func avatarLocation(e tg.Entities, m *tg.Message) (tg.InputFileLocationClass, bool) {
	from, ok := m.GetFromID()
	if !ok {
		from = m.PeerID
	}

	switch from := from.(type) {
	case *tg.PeerUser:
		user, ok := e.Users[from.UserID]
		if !ok {
			return nil, false
		}

		if photo, ok := user.Photo.(*tg.UserProfilePhoto); ok {
			return &tg.InputPeerPhotoFileLocation{Peer: user.AsInputPeer(), PhotoID: photo.PhotoID}, true
		}
	case *tg.PeerChannel:
		channel, ok := e.Channels[from.ChannelID]
		if !ok {
			return nil, false
		}

		if photo, ok := channel.Photo.(*tg.ChatPhoto); ok {
			return &tg.InputPeerPhotoFileLocation{Peer: channel.AsInputPeer(), PhotoID: photo.PhotoID}, true
		}
	}

	return nil, false
}

// cacheAvatar records where the media server put an avatar the gateway returned.
func (b *Btelegrammt) cacheAvatar(msg *config.Message) {
	b.avatars.mu.Lock()
	defer b.avatars.mu.Unlock()

	for _, f := range msg.Extra["file"] {
		if fi, ok := f.(config.FileInfo); ok && fi.SHA != "" {
			b.Log.Debugf("Avatar of %s is %s on the media server", msg.UserID, fi.SHA)
			b.avatars.sha[msg.UserID] = fi.SHA
		}
	}
}
