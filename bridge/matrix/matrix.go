package bmatrix

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"image"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	// Initialize specific format decoders,
	// see https://pkg.go.dev/image
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"

	"github.com/matterbridge-org/matterbridge/bridge"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/matterbridge-org/matterbridge/bridge/helper"

	mautrix "maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto/cryptohelper"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

var Audio_MimeTypes = []string{"aac", "flac", "matroska", "mp4", "mpeg", "ogg", "opus", "vorbis", "wav"}

var (
	htmlTag            = regexp.MustCompile("</.*?>")
	htmlReplacementTag = regexp.MustCompile("<[^>]*>")
)

type NicknameCacheEntry struct {
	displayName string
	lastUpdated time.Time
}

type Bmatrix struct {
	mc          *mautrix.Client
	UserID      id.UserID
	NicknameMap map[string]NicknameCacheEntry
	RoomMap     map[id.RoomID]string
	rateMutex   sync.RWMutex
	sync.RWMutex
	*bridge.Config
}

type httpError struct {
	Errcode      string `json:"errcode"`
	Err          string `json:"error"`
	RetryAfterMs int    `json:"retry_after_ms"`
}

type matrixUsername struct {
	plain     string
	formatted string
}

// SubTextMessage represents the new content of the message in edit messages.
type SubTextMessage struct {
	MsgType       string `json:"msgtype"`
	Body          string `json:"body"`
	FormattedBody string `json:"formatted_body,omitempty"`
	Format        string `json:"format,omitempty"`
}

// MessageRelation explains how the current message relates to a previous message.
// Notably used for message edits.
type MessageRelation struct {
	EventID string            `json:"event_id"`
	Type    event.MessageType `json:"rel_type"`
}

type EditedMessage struct {
	event.MessageEventContent

	NewContent SubTextMessage  `json:"m.new_content"`
	RelatedTo  MessageRelation `json:"m.relates_to"`
}

type InReplyToRelationContent struct {
	EventID string `json:"event_id"`
}

type InReplyToRelation struct {
	InReplyTo InReplyToRelationContent `json:"m.in_reply_to"`
}

type ReplyMessage struct {
	event.MessageEventContent

	RelatedTo InReplyToRelation `json:"m.relates_to"`
}

func New(cfg *bridge.Config) bridge.Bridger {
	b := &Bmatrix{Config: cfg}
	b.RoomMap = make(map[id.RoomID]string)
	b.NicknameMap = make(map[string]NicknameCacheEntry)
	return b
}

func (b *Bmatrix) Connect() error {
	var err error
	b.Log.Infof("Connecting %s", b.GetString("Server"))

	if b.GetString("MxID") != "" && b.GetString("Token") != "" && b.GetString("DeviceID") != "" {
		userID := id.UserID(b.GetString("MxID"))

		b.mc, err = mautrix.NewClient(
			b.GetString("Server"), userID, b.GetString("Token"),
		)
		if err != nil {
			return err
		}

		b.UserID = userID
		b.Log.Info("Using existing Matrix credentials")

		b.mc.DeviceID = id.DeviceID(b.GetString("DeviceID"))
	} else {
		b.mc, err = mautrix.NewClient(b.GetString("Server"), "", "")
		if err != nil {
			return err
		}

		resp, err2 := b.mc.Login(
			context.TODO(),
			&mautrix.ReqLogin{
				Type:             mautrix.AuthTypePassword,
				Identifier:       mautrix.UserIdentifier{Type: mautrix.IdentifierTypeUser, User: b.GetString("Login")},
				Password:         b.GetString("Password"),
				StoreCredentials: true,
			},
		)
		if err2 != nil {
			return err2
		}
		b.UserID = resp.UserID
	}

	b.Log.Info("Connection succeeded")

	b.Log.Infof("MxID: %s", b.mc.UserID)
	b.Log.Infof("Token: %s", b.mc.AccessToken)
	b.Log.Infof("Device ID: %s", b.mc.DeviceID)

	go b.handlematrix()
	return nil
}

func (b *Bmatrix) Disconnect() error {
	return nil
}

func (b *Bmatrix) JoinChannel(channel config.ChannelInfo) error {
	return b.retry(func() error {
		resp, err := b.mc.JoinRoom(context.TODO(), channel.Name, nil)
		if err != nil {
			return err
		}

		b.Lock()
		b.RoomMap[resp.RoomID] = channel.Name
		b.Unlock()

		return nil
	})
}

// Incoming messages from other bridges
func (b *Bmatrix) Send(msg config.Message) (string, error) {
	b.Log.Debugf("=> Receiving %#v", msg)

	roomID := b.getRoomID(msg.Channel)
	b.Log.Debugf("Channel %s maps to channel id %s", msg.Channel, roomID.String())

	username := newMatrixUsername(msg.Username)

	body := username.plain + msg.Text

	var formattedBody string
	if b.GetBool("DisableMarkdownParsing") {
		formattedBody = username.formatted + msg.Text
	} else {
		formattedBody = username.formatted + helper.ParseMarkdown(msg.Text, b.Log)
	}

	if b.GetBool("SpoofUsername") {
		// https://spec.matrix.org/v1.3/client-server-api/#mroommember
		type stateMember struct {
			AvatarURL   string           `json:"avatar_url,omitempty"`
			DisplayName string           `json:"displayname"`
			Membership  event.Membership `json:"membership"`
		}

		// TODO: reset username afterwards with DisplayName: null ?
		content := stateMember{
			AvatarURL:   "",
			DisplayName: username.plain,
			Membership:  event.MembershipJoin,
		}

		_, err := b.mc.SendStateEvent(context.TODO(), roomID, event.StateMember, b.UserID.String(), content)
		if err == nil {
			body = msg.Text

			if b.GetBool("DisableMarkdownParsing") {
				formattedBody = msg.Text
			} else {
				formattedBody = helper.ParseMarkdown(msg.Text, b.Log)
			}
		}
	}

	// Make a action /me of the message
	if msg.Event == config.EventUserAction {
		var content event.MessageEventContent
		if b.GetBool("UseMSC4144") {
			body, _ = strings.CutPrefix(body, username.plain)
			body = username.plain + ": " + body
			formattedBody, _ = strings.CutPrefix(formattedBody, username.formatted)
			formattedBody = "<strong data-mx-profile-fallback>" + username.formatted + ": </strong>" + formattedBody
			avatar := b.handleAvatar(msg.Avatar)
			content = event.MessageEventContent{
				MsgType:       event.MsgEmote,
				Body:          body,
				FormattedBody: formattedBody,
				Format:        event.FormatHTML,
				BeeperPerMessageProfile: &event.BeeperPerMessageProfile{
					ID:          msg.UserID + "/" + username.plain,
					Displayname: username.plain,
					AvatarURL:   &avatar,
					HasFallback: true,
				},
			}
		} else {
			content = event.MessageEventContent{
				MsgType:       event.MsgEmote,
				Body:          body,
				FormattedBody: formattedBody,
				Format:        event.FormatHTML,
			}
		}

		if b.GetBool("HTMLDisable") {
			content.Format = ""
			content.FormattedBody = ""
		}

		var msgID id.EventID

		err := b.retry(func() error {
			resp, err := b.mc.SendMessageEvent(context.TODO(), roomID, event.EventMessage, content)
			if err != nil {
				return err
			}

			msgID = resp.EventID

			return err
		})

		return msgID.String(), err
	}

	// Delete message
	if msg.Event == config.EventMsgDelete {
		if msg.ID == "" {
			return "", nil
		}

		var msgID id.EventID

		err := b.retry(func() error {
			resp, err := b.mc.RedactEvent(context.TODO(), roomID, id.EventID(msg.ID), mautrix.ReqRedact{})
			if err != nil {
				return err
			}

			msgID = resp.EventID

			return err
		})

		return msgID.String(), err
	}

	// Upload a file if it exists
	if msg.Extra != nil {
		for _, rmsg := range helper.HandleExtra(&msg, b.General) {

			err := b.retry(func() error {
				_, err := b.mc.SendText(context.TODO(), roomID, rmsg.Username+rmsg.Text)

				return err
			})
			if err != nil {
				b.Log.Errorf("sendText failed: %s", err)
			}
		}
		// check if we have files to upload (from slack, telegram or mattermost)
		if len(msg.Extra["file"]) > 0 {
			return b.handleUploadFiles(&msg, roomID)
		}
	}

	// Edit message if we have an ID
	if msg.ID != "" {
		var content event.MessageEventContent
		if b.GetBool("UseMSC4144") {
			body, _ = strings.CutPrefix(body, username.plain)
			body = username.plain + ": " + body
			formattedBody, _ = strings.CutPrefix(formattedBody, username.formatted)
			formattedBody = "<strong data-mx-profile-fallback>" + username.formatted + ": </strong>" + formattedBody
			avatar := b.handleAvatar(msg.Avatar)
			content = event.MessageEventContent{
				Body:          "* " + body,
				FormattedBody: "<b>*</b> " + formattedBody,
				MsgType:       event.MsgText,
				Format:        event.FormatHTML,
				NewContent: &event.MessageEventContent{
					Body:          body,
					FormattedBody: formattedBody,
					Format:        event.FormatHTML,
					MsgType:       event.MsgText,
					BeeperPerMessageProfile: &event.BeeperPerMessageProfile{
						ID:          msg.UserID + "/" + username.plain,
						Displayname: username.plain,
						AvatarURL:   &avatar,
						HasFallback: true,
					},
				},
				RelatesTo: &event.RelatesTo{
					EventID: id.EventID(msg.ID),
					Type:    event.RelReplace,
				},
				BeeperPerMessageProfile: &event.BeeperPerMessageProfile{
					ID:          msg.UserID + "/" + username.plain,
					Displayname: username.plain,
					AvatarURL:   &avatar,
					HasFallback: true,
				},
			}
		} else {
			content = event.MessageEventContent{
				Body:          "* " + body,
				FormattedBody: "<b>*</b> " + formattedBody,
				MsgType:       event.MsgText,
				Format:        event.FormatHTML,
				NewContent: &event.MessageEventContent{
					Body:          body,
					FormattedBody: formattedBody,
					Format:        event.FormatHTML,
					MsgType:       event.MsgText,
				},
				RelatesTo: &event.RelatesTo{
					EventID: id.EventID(msg.ID),
					Type:    event.RelReplace,
				},
			}
		}

		if b.GetBool("HTMLDisable") {
			content.Format = ""
			content.FormattedBody = ""
			content.NewContent.Format = ""
			content.NewContent.FormattedBody = ""
		}

		err := b.retry(func() error {
			_, err := b.mc.SendMessageEvent(context.TODO(), roomID, event.EventMessage, content)

			return err
		})
		if err != nil {
			return "", err
		}

		return msg.ID, nil
	}

	// Use notices to send join/leave events
	if msg.Event == config.EventJoin ||
		msg.Event == config.EventLeave ||
		msg.Event == config.EventJoinLeave {
		content := event.MessageEventContent{
			MsgType:       event.MsgNotice,
			Body:          body,
			FormattedBody: formattedBody,
			Format:        event.FormatHTML,
		}

		if b.GetBool("HTMLDisable") {
			content.Format = ""
			content.FormattedBody = ""
		}

		var (
			resp *mautrix.RespSendEvent
			err  error
		)

		err = b.retry(func() error {
			resp, err = b.mc.SendMessageEvent(context.TODO(), roomID, event.EventMessage, content)

			return err
		})
		if err != nil {
			return "", err
		}

		return resp.EventID.String(), err
	}

	// Reply to parent if message has a parent id
	if msg.ParentValid() {
		var content event.MessageEventContent
		if b.GetBool("UseMSC4144") {
			body, _ = strings.CutPrefix(body, username.plain)
			body = username.plain + ": " + body
			formattedBody, _ = strings.CutPrefix(formattedBody, username.formatted)
			formattedBody = "<strong data-mx-profile-fallback>" + username.formatted + ": </strong>" + formattedBody
			avatar := b.handleAvatar(msg.Avatar)

			content = event.MessageEventContent{
				MsgType:       event.MsgText,
				Body:          body,
				FormattedBody: formattedBody,
				Format:        event.FormatHTML,
				RelatesTo: &event.RelatesTo{
					Type: "m.reply",
					InReplyTo: &event.InReplyTo{
						EventID: id.EventID(msg.ParentID),
					},
				},
				BeeperPerMessageProfile: &event.BeeperPerMessageProfile{
					ID:          msg.UserID + "/" + username.plain,
					Displayname: username.plain,
					AvatarURL:   &avatar,
					HasFallback: true,
				},
			}
		} else {
			content = event.MessageEventContent{
				MsgType:       event.MsgText,
				Body:          body,
				FormattedBody: formattedBody,
				Format:        event.FormatHTML,
				RelatesTo: &event.RelatesTo{
					Type: "m.reply",
					InReplyTo: &event.InReplyTo{
						EventID: id.EventID(msg.ParentID),
					},
				},
			}
		}

		if b.GetBool("HTMLDisable") {
			content.Format = ""
			content.FormattedBody = ""
		}

		var (
			resp *mautrix.RespSendEvent
			err  error
		)

		err = b.retry(func() error {
			resp, err = b.mc.SendMessageEvent(context.TODO(), roomID, event.EventMessage, content)

			return err
		})
		if err != nil {
			return "", err
		}

		return resp.EventID.String(), err
	}
	// Send a normal message
	msgID, err := b.sendNormalMessage(roomID, body, formattedBody, username, &msg)
	if err != nil {
		return "", err
	}

	return msgID, nil
}

func (b *Bmatrix) NewHttpRequest(method, uri string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequest(method, uri, body)
	if err != nil {
		return nil, err
	}

	req.Header.Add("Authorization", "Bearer "+b.mc.AccessToken)

	return req, nil
}

func (b *Bmatrix) handlematrix() {
	var (
		ch  *cryptohelper.CryptoHelper = nil
		err error
	)

	if b.GetString("SessionFile") != "" &&
		b.GetString("PickleKey") != "" {
		// Use a robust key generation method in production (e.g. from environment variable or key management service)
		pickleKey := []byte(b.GetString("PickleKey"))

		ch, err = setupEncryptedClientHelper(b.mc, pickleKey, b.GetString("SessionFile"))
		if err != nil {
			b.Log.Error(err)
		} else {
			b.Log.Info("Encryption subsystem configured and attached.")
		}
	}

	syncer := b.mc.Syncer.(*mautrix.DefaultSyncer) //nolint:forcetypeassert // We're only using DefaultSyncer

	readyChan := make(chan bool)
	var once sync.Once

	// Drop historical messages so they don't get forwarded to other bridges
	syncer.OnSync(b.mc.DontProcessOldEvents)
	// Drop unencrypted room connection so we can reconnect encrypted if we are using encryption
	syncer.OnSync(func(ctx context.Context, resp *mautrix.RespSync, since string) bool {
		once.Do(func() {
			if ch != nil && b.GetString("RecoveryKey") != "" {
				close(readyChan)
			}
		})

		return true
	})
	syncer.OnEventType(event.EventRedaction, b.handleRedactionEvent)
	syncer.OnEventType(event.EventMessage, b.handleMessageEvent)
	syncer.OnEventType(event.EventSticker, b.handleMessageEvent)
	syncer.OnEventType(event.StateMember, b.handleMemberChange)
	go func() {
		for {
			if b == nil {
				return
			}

			err2 := b.mc.Sync()
			if err2 != nil {
				b.Log.Debugf("Sync() returned %v, retrying in 5 seconds...\n", err2)
				time.Sleep(time.Second * 5)

				continue
			}
		}
	}()

	b.Log.Debug("Waiting for sync to receive first event from an encrypted room...")
	<-readyChan
	b.Log.Debug("First sync received")

	err = verifyWithRecoveryKey(context.Background(), ch.Machine(), b.GetString("RecoveryKey"))
	if err != nil {
		panic(err)
	} else {
		b.Log.Info("Verify with recovery key succeeded")
	}
}

func (b *Bmatrix) handleEdit(ev *event.Event, rmsg config.Message) bool {
	relation := ev.Content.AsMessage().OptionalGetRelatesTo()

	if relation == nil {
		return false
	}

	if ev.Content.AsMessage().NewContent == nil {
		return false
	}

	newContent := ev.Content.AsMessage().NewContent

	if relation.Type != event.RelReplace {
		return false
	}

	rmsg.ID = relation.EventID.String()
	rmsg.Text = newContent.Body
	b.Remote <- rmsg

	return true
}

func (b *Bmatrix) handleReply(ev *event.Event, rmsg config.Message) bool {
	relation := ev.Content.AsMessage().OptionalGetRelatesTo()

	if relation == nil || relation.InReplyTo == nil || relation.InReplyTo.EventID == "" {
		return false
	}

	body := rmsg.Text

	if !b.GetBool("keepquotedreply") {
		for strings.HasPrefix(body, "> ") {
			lineIdx := strings.IndexRune(body, '\n')
			if lineIdx == -1 {
				body = ""
			} else {
				body = body[(lineIdx + 1):]
			}
		}
	}

	rmsg.Text = body

	rmsg.ParentID = relation.InReplyTo.EventID.String()
	b.Remote <- rmsg

	return true
}

func (b *Bmatrix) handleAttachment(ev *event.Event, rmsg config.Message) bool {
	// m.sticker events have no msgtype, but always carry an attachment
	sticker := ev.Type == event.EventSticker
	if !sticker && !b.containsAttachment(ev.Content) {
		return false
	}

	go func() {
		// File download is processed in the background to avoid stalling
		err := b.handleDownloadFile(&rmsg, ev.Content, sticker)
		if err != nil {
			b.Log.Errorf("%#v", err)
			return
		}

		b.Remote <- rmsg
	}()

	return true
}

func (b *Bmatrix) handleMemberChange(ctx context.Context, ev *event.Event) {
	b.Log.Debugf("== Receiving member change event: %#v", ev)
	// Update the displayname on join messages, according to https://matrix.org/docs/spec/client_server/r0.6.1#events-on-change-of-profile-information
	content := ev.Content.AsMember()

	if content.Membership == event.MembershipJoin {
		if content.Displayname != "" {
			b.cacheDisplayName(ev.Sender, content.Displayname)
		}
	}

	if b.GetBool("nosendjoinpart") {
		return
	}
	if ev.Sender != b.UserID {
		b.RLock()
		channel, ok := b.RoomMap[ev.RoomID]
		b.RUnlock()
		if !ok {
			b.Log.Debugf("Unknown room %s", ev.RoomID)
			return
		}

		msg := config.Message{
			Username: b.getDisplayName(ctx, ev.Sender),
			Channel:  channel,
			Account:  b.Account,
			UserID:   ev.Sender.String(),
			ID:       ev.ID.String(),
			Avatar:   b.getAvatarURL(ctx, ev.Sender),
			Event:    config.EventJoinLeave,
		}

		switch content.Membership {
		case event.MembershipJoin:
			msg.Text = "joins"
			msg.Event = config.EventJoin
		case event.MembershipLeave:
			msg.Text = "parts"
			msg.Event = config.EventLeave
		case event.MembershipBan:
			return
		case event.MembershipKnock:
			return
		case event.MembershipInvite:
			return
		default:
			b.Log.Debugf("<= Got unknown Membership event from %s to gateway", b.Account)
			b.Log.Debugf("event is: %#v", ev)

			return
		}

		b.Log.Debugf("<= Sending JOIN/LEAVE event from %s to gateway", b.Account)
		b.Remote <- msg
	}
}

//nolint:funlen // This function is necessarily long because it is an event handler
func (b *Bmatrix) handleRedactionEvent(ctx context.Context, ev *event.Event) {
	b.Log.Debugf("== Receiving redaction event: %#v", ev)

	if ev.Sender == b.UserID {
		return
	}

	b.RLock()
	channel, ok := b.RoomMap[ev.RoomID]
	b.RUnlock()

	if !ok {
		b.Log.Debugf("Unknown room %s", ev.RoomID)
		return
	}

	// Create our message
	rmsg := config.Message{
		Username: b.getDisplayName(ctx, ev.Sender),
		Channel:  channel,
		Account:  b.Account,
		UserID:   ev.Sender.String(),
		ID:       ev.ID.String(),
		Avatar:   b.getAvatarURL(ctx, ev.Sender),
	}

	// Remove homeserver suffix if configured
	if b.GetBool("NoHomeServerSuffix") {
		re := regexp.MustCompile(`\s+\(@.*`)
		rmsg.Username = re.ReplaceAllString(rmsg.Username, `$1`)
	}

	// Delete event
	if ev.Type == event.EventRedaction {
		rmsg.Event = config.EventMsgDelete
		rmsg.ID = ev.Redacts.String()

		rmsg.Text = config.EventMsgDelete
		b.Remote <- rmsg

		return
	}

	// Text must be a string
	if rmsg.Text, ok = ev.Content.GetRaw()["body"].(string); !ok {
		contentBytes, err := json.Marshal(ev)
		if err != nil {
			b.Log.Errorf("Error marshalling event content to JSON: %v", err)
			return
		}

		eventString := string(contentBytes)

		b.Log.Errorf("Content[body] is not a string: %T\n%#v", ev.Content.GetRaw()["body"], eventString)

		return
	}

	b.Log.Debugf("<= Sending message from %s on %s to gateway", ev.Sender, b.Account)

	b.Remote <- rmsg

	// not crucial, so no ratelimit check here
	err := b.mc.MarkRead(ctx, ev.RoomID, ev.ID)
	if err != nil {
		b.Log.Errorf("couldn't mark message as read %s", err.Error())
	}
}

// Outgoing messages to other bridges
//
//nolint:funlen // This function is necessarily long because it is an event handler
func (b *Bmatrix) handleMessageEvent(ctx context.Context, ev *event.Event) {
	b.Log.Debugf("== Receiving message event: %#v", ev)

	if ev.Sender == b.UserID {
		return
	}

	b.RLock()
	channel, ok := b.RoomMap[ev.RoomID]
	b.RUnlock()

	if !ok {
		b.Log.Debugf("Unknown room %s", ev.RoomID)
		return
	}

	// Create our message
	rmsg := config.Message{
		Username: b.getDisplayName(ctx, ev.Sender),
		Channel:  channel,
		Account:  b.Account,
		UserID:   ev.Sender.String(),
		ID:       ev.ID.String(),
		Avatar:   b.getAvatarURL(ctx, ev.Sender),
	}

	// Remove homeserver suffix if configured
	if b.GetBool("NoHomeServerSuffix") {
		re := regexp.MustCompile(`\s+\(@.*`)
		rmsg.Username = re.ReplaceAllString(rmsg.Username, `$1`)
	}

	// Delete event as a relation
	if ev.Unsigned.RedactedBecause != nil {
		rmsg.Event = config.EventMsgDelete
		rmsg.ID = ev.Unsigned.RedactedBecause.Redacts.String()

		rmsg.Text = config.EventMsgDelete
		b.Remote <- rmsg

		return
	}

	// Text must be a string
	if rmsg.Text, ok = ev.Content.GetRaw()["body"].(string); !ok {
		contentBytes, err := json.Marshal(ev)
		if err != nil {
			b.Log.Errorf("Error marshalling event content to JSON: %v", err)
			return
		}

		eventString := string(contentBytes)

		b.Log.Errorf("Content[body] is not a string: %T\n%#v", ev.Content.GetRaw()["body"], eventString)

		return
	}

	// Do we have a /me action
	if ev.Content.AsMessage().MsgType == event.MsgEmote {
		rmsg.Event = config.EventUserAction
	}

	// Is it an edit?
	if b.handleEdit(ev, rmsg) {
		return
	}

	// Is it a reply?
	if b.handleReply(ev, rmsg) {
		return
	}

	// Do we have an attachment
	// TODO: does matrix support multiple attachments?
	if b.handleAttachment(ev, rmsg) {
		return
	}

	b.Log.Debugf("<= Sending message from %s on %s to gateway", ev.Sender, b.Account)

	b.Remote <- rmsg

	// not crucial, so no ratelimit check here
	var err = b.mc.MarkRead(ctx, ev.RoomID, ev.ID)
	if err != nil {
		b.Log.Errorf("couldn't mark message as read %s", err.Error())
	}
}

// handleDownloadFile handles file download
func (b *Bmatrix) handleDownloadFile(rmsg *config.Message, content event.Content, sticker bool) error {
	var (
		ok                        bool
		url, name, msgtype, mtype string
		info                      map[string]any
	)

	rmsg.Extra = make(map[string][]any)

	if url, ok = content.Raw["url"].(string); !ok {
		return fmt.Errorf("url isn't a %T", url)
	}
	// Matrix downloads now have to be authenticated with an access token
	// See https://github.com/matrix-org/matrix-spec-proposals/blob/main/proposals/3916-authentication-for-media.md
	// Also see: https://github.com/matterbridge-org/matterbridge/issues/36
	url = strings.ReplaceAll(url, "mxc://", b.GetString("Server")+"/_matrix/client/v1/media/download/")

	if info, ok = content.Raw["info"].(map[string]any); !ok {
		return fmt.Errorf("info isn't a %T", info)
	}

	body, ok := content.Raw["body"].(string)
	if !ok {
		return fmt.Errorf("%w: %T", errBodyNotString, content.Raw["body"])
	}

	// Since MSC2530, "body" is a caption and "filename" holds the real file name.
	// Older clients put the file name in "body".
	filename, _ := content.Raw["filename"].(string)
	name, caption := attachmentNameAndCaption(body, filename)

	// m.sticker content has no msgtype
	if msgtype, ok = content.Raw["msgtype"].(string); !ok && !sticker {
		return fmt.Errorf("msgtype isn't a %T", msgtype)
	}

	if mtype, ok = info["mimetype"].(string); !ok {
		return fmt.Errorf("mtype isn't a %T", mtype)
	}

	b.Log.Debugf("Processing attachment %s with mimetype %s", name, mtype)

	// If the mime library can't guess an appropriate extension for that
	// content-type, we're not going to deal with that content because other
	// bridges will have problems too.
	//
	// TODO: This needs further discussion as it is a breaking change that broke
	// user workflows, see https://github.com/matterbridge-org/matterbridge/issues/178
	//
	// mext, err := mime.ExtensionsByType(mtype)
	// if err != nil {
	// 	return err
	// }

	// Make sure file has an extension matching the mimetype.
	//
	// foundExt := false

	// for _, ext := range mext {
	// 	if strings.HasSuffix(name, ext) {
	// 		foundExt = true
	// 		break
	// 	}
	// }

	// if !foundExt {
	// 	// No extension was found, set the first matching extension
	// 	// according to the mime library.
	// 	name += mext[0]
	// }

	// Until consensus emerges, we simply add an extension matching the mimetype
	// if no extension at all was provided.
	if path.Ext(name) == "" {
		mext, err := mime.ExtensionsByType(mtype)
		if err != nil {
			return err
		}

		if len(mext) > 0 {
			name += mext[0]
		}
	}

	// Now that we have performed sanity checks and edited the filename,
	// remove the message "body" (which was parsed into the filename) so
	// we don't have duplicates later on.
	rmsg.Text = ""

	// TODO: add attachment ID?
	err := b.AddAttachmentFromProtectedURL(rmsg, name, "", caption, url)
	if err != nil {
		return err
	}

	if sticker {
		// Let destination bridges know this image is a sticker
		helper.MarkLastFileAsSticker(rmsg)
	}

	return nil
}

// genericAttachmentName is used when an event gives no usable file name.
const genericAttachmentName = "file"

var errBodyNotString = errors.New("attachment body isn't a string")

var validFileExt = regexp.MustCompile(`^\.[A-Za-z0-9]{1,10}$`)

// attachmentNameAndCaption works out the file name and the caption of an
// attachment event.
//
// With MSC2530, "filename" holds the file name and "body" is the caption.
func attachmentNameAndCaption(body, filename string) (string, string) {
	if filename != "" {
		name := path.Base(strings.ReplaceAll(filename, "\\", "/"))
		if name == "." || name == "/" {
			name = genericAttachmentName
		}

		if body == filename {
			return name, ""
		}

		return name, body
	}

	ext := path.Ext(body)
	if strings.ContainsAny(body, "\r\n/") || len(body) > 100 || (ext != "" && !validFileExt.MatchString(ext)) {
		return genericAttachmentName, body
	}

	// A plain file name in the body is its own label, as it always was.
	return body, body
}

// attachmentLabel is the text shown for an attachment: its caption if it has one, else its file name.
func attachmentLabel(fi *config.FileInfo) string {
	if fi.Comment != "" {
		return fi.Comment
	}

	return fi.Name
}

// handleUploadFiles handles native upload of files.
func (b *Bmatrix) handleUploadFiles(msg *config.Message, roomID id.RoomID) (string, error) {
	if msg.Text != "" {
		username := newMatrixUsername(msg.Username)
		b.Log.Debugf("Sending text message alongside attachment from %s", username.plain)
		body := username.plain + msg.Text
		var formattedBody string
		if b.GetBool("DisableMarkdownParsing") {
			formattedBody = username.formatted + msg.Text
		} else {
			formattedBody = username.formatted + helper.ParseMarkdown(msg.Text, b.Log)
		}

		// TODO: message ID
		_, err := b.sendNormalMessage(roomID, body, formattedBody, username, msg)
		if err != nil {
			// Assume if there was an error sending a simple text message,
			// sending the attachments will not be possible.
			return "", err
		}
	}

	for _, f := range msg.Extra["file"] {
		if fi, ok := f.(config.FileInfo); ok {
			b.handleUploadFile(msg, roomID, &fi)
		}
	}
	return "", nil
}

// handleUploadFile handles native upload of a file.
//
//nolint:funlen // This function is necessarily long because it is an event handler
func (b *Bmatrix) handleUploadFile(msg *config.Message, roomID id.RoomID, fi *config.FileInfo) {
	username := newMatrixUsername(msg.Username)
	content := bytes.NewReader(*fi.Data)
	sp := strings.Split(fi.Name, ".")
	mtype := mime.TypeByExtension("." + sp[len(sp)-1])
	// image and video uploads send no username, we have to do this ourself here #715
	if !b.GetBool("UseMSC4144") {
		err := b.retry(func() error {
			content := event.MessageEventContent{
				MsgType:       event.MsgText,
				Body:          username.plain + fi.Comment,
				FormattedBody: username.formatted + fi.Comment,
				Format:        event.FormatHTML,
			}

			_, err2 := b.mc.SendMessageEvent(context.TODO(), roomID, event.EventMessage, content)

			return err2
		})
		if err != nil {
			b.Log.Errorf("file comment failed: %#v", err)
		}
	}

	b.Log.Debugf("uploading file: %s %s", fi.Name, mtype)

	var res *mautrix.RespMediaUpload

	err := b.retry(func() error {
		media := mautrix.ReqUploadMedia{
			Content:       content,
			ContentType:   mtype,
			ContentLength: int64(len(*fi.Data)),
		}

		var err2 error

		res, err2 = b.mc.UploadMedia(context.TODO(), media)

		return err2
	})

	if err != nil {
		b.Log.Errorf("file upload failed: %#v", err)
		return
	}

	switch {
	case fi.Sticker && strings.HasPrefix(mtype, "image/"):
		b.sendSticker(msg, roomID, fi, res.ContentURI, mtype, username)
	case strings.Contains(mtype, "video"):
		b.Log.Debugf("sendVideo %s", res.ContentURI)
		err = b.retry(func() error {
			var content event.MessageEventContent
			if b.GetBool("UseMSC4144") {
				avatar := b.handleAvatar(msg.Avatar)
				content = event.MessageEventContent{
					MsgType:  event.MsgVideo,
					FileName: fi.Name,
					URL:      id.ContentURIString(res.ContentURI.String()),
					Info: &event.FileInfo{
						MimeType: mtype,
						Size:     len(*fi.Data),
					},
					BeeperPerMessageProfile: &event.BeeperPerMessageProfile{
						ID:          msg.UserID + "/" + username.plain,
						Displayname: username.plain,
						AvatarURL:   &avatar,
						HasFallback: true,
					},
					Format:        event.FormatHTML,
					FormattedBody: "<strong data-mx-profile-fallback>" + username.formatted + ": </strong>" + html.EscapeString(attachmentLabel(fi)),
					Body:          username.plain + ": " + attachmentLabel(fi),
				}
			} else {
				content = event.MessageEventContent{
					MsgType:  event.MsgVideo,
					FileName: fi.Name,
					URL:      id.ContentURIString(res.ContentURI.String()),
					Info: &event.FileInfo{
						MimeType: mtype,
						Size:     len(*fi.Data),
					},
				}
			}

			_, err2 := b.mc.SendMessageEvent(context.TODO(), roomID, event.EventMessage, content)

			return err2
		})
		if err != nil {
			b.Log.Errorf("sendVideo failed: %#v", err)
		}
	case strings.Contains(mtype, "image"):
		b.Log.Debugf("sendImage %s", res.ContentURI)

		cfg, format, err2 := image.DecodeConfig(bytes.NewReader(*fi.Data))
		if err2 != nil {
			b.Log.WithError(err2).Errorf("Failed to decode image %s", fi.Name)
			return
		}

		b.Log.Debugf("Image format detected: %s (%dx%d)", format, cfg.Width, cfg.Height)

		var img event.MessageEventContent
		if b.GetBool("UseMSC4144") {
			avatar := b.handleAvatar(msg.Avatar)
			img = event.MessageEventContent{
				MsgType:  event.MsgImage,
				Body:     username.plain + ": " + attachmentLabel(fi),
				FileName: fi.Name,
				URL:      id.ContentURIString(res.ContentURI.String()),
				Info: &event.FileInfo{
					MimeType: mtype,
					Size:     len(*fi.Data),
					Width:    cfg.Width,  // #nosec G115 -- go std will not returned negative size
					Height:   cfg.Height, // #nosec G115 -- go std will not returned negative size
				},
				BeeperPerMessageProfile: &event.BeeperPerMessageProfile{
					ID:          msg.UserID + "/" + username.plain,
					Displayname: username.plain,
					AvatarURL:   &avatar,
					HasFallback: true,
				},
				Format:        event.FormatHTML,
				FormattedBody: "<strong data-mx-profile-fallback>" + username.formatted + ": </strong>" + html.EscapeString(attachmentLabel(fi)),
			}

			img.AddPerMessageProfileFallback()
		} else {
			img = event.MessageEventContent{
				MsgType: event.MsgImage,
				Body:    fi.Name,
				URL:     id.ContentURIString(res.ContentURI.String()),
				Info: &event.FileInfo{
					MimeType: mtype,
					Size:     len(*fi.Data),
					Width:    cfg.Width,  // #nosec G115 -- go std will not returned negative size
					Height:   cfg.Height, // #nosec G115 -- go std will not returned negative size
				},
			}
		}

		err = b.retry(func() error {
			_, err = b.mc.SendMessageEvent(context.TODO(), roomID, event.EventMessage, img)
			return err
		})
		if err != nil {
			b.Log.Errorf("sendImage failed: %#v", err)
		}
	case func() bool {
		if strings.HasPrefix(mtype, "audio/") {
			s, _ := strings.CutPrefix(mtype, "audio/")
			return slices.Contains(Audio_MimeTypes, s)
		} else {
			return false
		}
	}():
		b.Log.Debugf("sendAudio %s", res.ContentURI)
		err = b.retry(func() error {
			var content event.MessageEventContent
			if b.GetBool("UseMSC4144") {
				avatar := b.handleAvatar(msg.Avatar)
				content = event.MessageEventContent{
					MsgType:  event.MsgAudio,
					FileName: fi.Name,
					URL:      id.ContentURIString(res.ContentURI.String()),
					Info: &event.FileInfo{
						MimeType: mtype,
						Size:     len(*fi.Data),
					},
					BeeperPerMessageProfile: &event.BeeperPerMessageProfile{
						ID:          msg.UserID + "/" + username.plain,
						Displayname: username.plain,
						AvatarURL:   &avatar,
						HasFallback: true,
					},
					Format:        event.FormatHTML,
					FormattedBody: "<strong data-mx-profile-fallback>" + username.formatted + ": </strong>" + html.EscapeString(attachmentLabel(fi)),
					Body:          username.plain + ": " + attachmentLabel(fi),
				}
			} else {
				content = event.MessageEventContent{
					MsgType:  event.MsgAudio,
					FileName: fi.Name,
					URL:      id.ContentURIString(res.ContentURI.String()),
					Info: &event.FileInfo{
						MimeType: mtype,
						Size:     len(*fi.Data),
					},
				}
			}
			_, err2 := b.mc.SendMessageEvent(context.TODO(), roomID, event.EventMessage, content)
			return err2
		})
		if err != nil {
			b.Log.Errorf("sendAudio failed: %#v", err)
		}
	default:
		b.Log.Debugf("sendFile %s", res.ContentURI)
		err = b.retry(func() error {
			var content event.MessageEventContent
			if b.GetBool("UseMSC4144") {
				avatar := b.handleAvatar(msg.Avatar)
				content = event.MessageEventContent{
					MsgType:  event.MsgFile,
					FileName: fi.Name,
					URL:      id.ContentURIString(res.ContentURI.String()),
					Info: &event.FileInfo{
						MimeType: mtype,
						Size:     len(*fi.Data),
					},
					BeeperPerMessageProfile: &event.BeeperPerMessageProfile{
						ID:          msg.UserID + "/" + username.plain,
						Displayname: username.plain,
						AvatarURL:   &avatar,
						HasFallback: true,
					},
					Format:        event.FormatHTML,
					FormattedBody: "<strong data-mx-profile-fallback>" + username.formatted + ": </strong>" + html.EscapeString(attachmentLabel(fi)),
					Body:          username.plain + ": " + attachmentLabel(fi),
				}
			} else {
				content = event.MessageEventContent{
					MsgType:  event.MsgFile,
					FileName: fi.Name,
					URL:      id.ContentURIString(res.ContentURI.String()),
					Info: &event.FileInfo{
						MimeType: mtype,
						Size:     len(*fi.Data),
					},
				}
			}

			_, err2 := b.mc.SendMessageEvent(context.TODO(), roomID, event.EventMessage, content)

			return err2
		})
		if err != nil {
			b.Log.Errorf("sendFile failed: %#v", err)
		}
	}
	b.Log.Debugf("result: %#v", res)
}

// sendSticker sends an already uploaded image as an m.sticker event.
//
// Stickers can't carry a caption, so like images, the nick is sent either as
// a separate message (see handleUploadFile) or as a MSC4144 per-message profile.
func (b *Bmatrix) sendSticker(msg *config.Message, roomID id.RoomID, fi *config.FileInfo, uri id.ContentURI, mtype string, username *matrixUsername) {
	b.Log.Debugf("sendSticker %s", uri)

	info := &event.FileInfo{
		MimeType: mtype,
		Size:     len(*fi.Data),
	}

	// Dimensions are optional for stickers, don't fail if we can't decode them
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(*fi.Data)); err == nil {
		info.Width = cfg.Width   // #nosec G115 -- go std will not returned negative size
		info.Height = cfg.Height // #nosec G115 -- go std will not returned negative size
	} else {
		b.Log.Debugf("Could not decode sticker dimensions for %s: %v", fi.Name, err)
	}

	content := event.MessageEventContent{
		Body: fi.Name,
		URL:  id.ContentURIString(uri.String()),
		Info: info,
	}

	if b.GetBool("UseMSC4144") {
		avatar := b.handleAvatar(msg.Avatar)
		content.Body = username.plain + ": " + fi.Name
		content.BeeperPerMessageProfile = &event.BeeperPerMessageProfile{
			ID:          msg.UserID + "/" + username.plain,
			Displayname: username.plain,
			AvatarURL:   &avatar,
			HasFallback: true,
		}
		content.Format = event.FormatHTML
		content.FormattedBody = "<strong data-mx-profile-fallback>" + username.formatted + ": </strong>" + fi.Name

		content.AddPerMessageProfileFallback()
	}

	err := b.retry(func() error {
		_, err2 := b.mc.SendMessageEvent(context.TODO(), roomID, event.EventSticker, content)

		return err2
	})
	if err != nil {
		b.Log.Errorf("sendSticker failed: %#v", err)
	}
}

func (b *Bmatrix) sendNormalMessage(roomID id.RoomID, body string, formattedBody string, username *matrixUsername, msg *config.Message) (string, error) {
	if b.GetBool("HTMLDisable") {
		// Send a plain text message if html is disabled
		return b.sendNormalMessagePlaintext(roomID, body, username, msg)
	} else {
		// Post normal message with HTML support (eg riot.im)
		return b.sendNormalMessageHTML(roomID, body, formattedBody, username, msg)
	}
}

func (b *Bmatrix) sendNormalMessagePlaintext(roomID id.RoomID, body string, username *matrixUsername, msg *config.Message) (string, error) {
	var (
		resp *mautrix.RespSendEvent
		err  error
	)

	err = b.retry(func() error {
		if b.GetBool("UseMSC4144") {
			avatar := b.handleAvatar(msg.Avatar)
			body, _ = strings.CutPrefix(body, username.plain)
			body = username.plain + ": " + body
			content := event.MessageEventContent{
				MsgType: event.MsgText,
				Body:    body,
				BeeperPerMessageProfile: &event.BeeperPerMessageProfile{
					ID:          msg.UserID + "/" + username.plain,
					Displayname: username.plain,
					AvatarURL:   &avatar,
					HasFallback: true,
				},
			}
			resp, err = b.mc.SendMessageEvent(context.TODO(), roomID, event.EventMessage, content)
		} else {
			resp, err = b.mc.SendText(context.TODO(), roomID, body)
		}
		return err
	})
	if err != nil {
		return "", err
	}

	return resp.EventID.String(), err
}

func (b *Bmatrix) sendNormalMessageHTML(roomID id.RoomID, body string, formattedBody string, username *matrixUsername, msg *config.Message) (string, error) {
	var (
		resp *mautrix.RespSendEvent
		err  error
	)

	err = b.retry(func() error {
		var content event.MessageEventContent
		if b.GetBool("UseMSC4144") {
			body, _ = strings.CutPrefix(body, username.plain)
			body = username.plain + ": " + body
			formattedBody, _ = strings.CutPrefix(formattedBody, username.formatted)
			formattedBody = "<strong data-mx-profile-fallback>" + username.formatted + ": </strong>" + formattedBody
			avatar := b.handleAvatar(msg.Avatar)
			content = event.MessageEventContent{
				MsgType:       event.MsgText,
				Body:          body,
				FormattedBody: formattedBody,
				Format:        event.FormatHTML,
				BeeperPerMessageProfile: &event.BeeperPerMessageProfile{
					ID:          msg.UserID + "/" + username.plain,
					Displayname: username.plain,
					AvatarURL:   &avatar,
					HasFallback: true,
				},
			}
		} else {
			content = event.MessageEventContent{
				MsgType:       event.MsgText,
				Body:          body,
				FormattedBody: formattedBody,
				Format:        event.FormatHTML,
			}
		}

		resp, err = b.mc.SendMessageEvent(context.TODO(), roomID, event.EventMessage, content)

		return err
	})
	if err != nil {
		return "", err
	}

	return resp.EventID.String(), err
}

func (b *Bmatrix) handleAvatar(urlS string) id.ContentURIString {
	u, err := url.Parse(urlS)
	if err != nil {
		b.Log.Debugf("URL parse for avatar error: %#v", err)
		return ""
	}
	req, err2 := http.NewRequest(http.MethodGet, u.String(), nil)
	if err2 != nil {
		b.Log.Debugf("HTTP GET for avatar error: %#v", err)
		return ""
	}
	client := &http.Client{}
	resp, err3 := client.Do(req)
	if err3 != nil {
		b.Log.Debugf("HTTP GET for avatar error: %#v", err)
		return ""
	}
	defer func() {
		if err4 := resp.Body.Close(); err4 != nil {
			b.Log.Debugf("Error closing HTTP body: %#v", err)
		}
	}()

	if resp.StatusCode != http.StatusOK {
		b.Log.Debugf("HTTP GET for avatar error: status code %#v", resp.StatusCode)
		return ""
	}
	sp := strings.Split(urlS, ".")
	mtype := mime.TypeByExtension("." + sp[len(sp)-1])
	media := mautrix.ReqUploadMedia{
		Content:       resp.Body,
		ContentType:   mtype,
		ContentLength: resp.ContentLength,
	}

	res, err5 := b.mc.UploadMedia(context.TODO(), media)
	if err5 != nil {
		b.Log.Debugf("error uploading avatar to matrix homeserver: %#v", err)
		return ""
	}
	return id.ContentURIString(res.ContentURI.String())
}
