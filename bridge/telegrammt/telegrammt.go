// Package btelegrammt is the Telegram bridge over MTProto, Telegram's full client API. It
// runs next to the Bot API bridge under the protocol name "telegrammt" until it replaces it.
package btelegrammt

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	gotdlog "github.com/gotd/log"
	"github.com/gotd/td/session"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/peers"
	"github.com/gotd/td/telegram/updates"
	"github.com/gotd/td/telegram/updates/hook"
	"github.com/gotd/td/tg"
	"github.com/matterbridge-org/matterbridge/bridge"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/matterbridge-org/matterbridge/bridge/helper"
	"github.com/sirupsen/logrus"
)

const (
	cfgToken       = "Token"
	cfgAPIID       = "ApiID"
	cfgAPIHash     = "ApiHash"
	cfgSessionFile = "SessionFile"

	connectTimeout = time.Minute
)

var (
	errMissingSetting = errors.New("missing setting")
	errBadToken       = errors.New("token is not a bot token")
	errOtherBot       = errors.New("the session file belongs to another bot")
	errConnectTimeout = errors.New("timed out connecting to Telegram")
	errBadSetting     = errors.New("bad setting")
)

type Btelegrammt struct {
	*bridge.Config

	client     *telegram.Client
	gaps       *updates.Manager
	peers      *peers.Manager
	dispatcher tg.UpdateDispatcher
	bridged    *bridgedCache
	sent       *sentCache
	avatars    *avatarCache
	reactions  *helper.SingleReaction
	selfID     int64
	cancel     context.CancelFunc
	done       chan struct{}
}

type settings struct {
	token       string
	apiID       int
	apiHash     string
	sessionFile string
}

func New(cfg *bridge.Config) bridge.Bridger {
	return &Btelegrammt{
		Config: cfg, client: nil, gaps: nil, peers: nil, dispatcher: tg.UpdateDispatcher{}, bridged: newBridgedCache(),
		sent: newSentCache(), avatars: newAvatarCache(), reactions: newBotReactions(), selfID: 0, cancel: nil, done: nil,
	}
}

func (b *Btelegrammt) Connect() error {
	s, err := b.readSettings()
	if err != nil {
		return err
	}

	err = b.checkMediaSettings()
	if err != nil {
		return err
	}

	b.registerHandlers()

	err = b.setUpClient(s)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan error, 1)
	done := make(chan struct{})

	go b.run(ctx, s.token, ready, done)

	select {
	case err = <-ready:
	case <-time.After(connectTimeout):
		err = errConnectTimeout
	}

	if err != nil {
		cancel()
		<-done

		return err
	}

	b.cancel, b.done = cancel, done

	return nil
}

func (b *Btelegrammt) Disconnect() error {
	if b.cancel == nil {
		return nil
	}

	b.cancel()
	<-b.done

	b.cancel, b.done = nil, nil

	return nil
}

func (b *Btelegrammt) JoinChannel(_ config.ChannelInfo) error {
	return nil
}

func (b *Btelegrammt) readSettings() (settings, error) {
	var s settings

	s.token, s.apiID, s.apiHash = b.GetString(cfgToken), b.GetInt(cfgAPIID), b.GetString(cfgAPIHash)
	s.sessionFile = b.GetString(cfgSessionFile)

	switch {
	case s.token == "":
		return s, fmt.Errorf("%w: %s", errMissingSetting, cfgToken)
	case s.apiID == 0:
		return s, fmt.Errorf("%w: %s (from https://my.telegram.org/apps)", errMissingSetting, cfgAPIID)
	case s.apiHash == "":
		return s, fmt.Errorf("%w: %s (from https://my.telegram.org/apps)", errMissingSetting, cfgAPIHash)
	}

	_, err := tokenBotID(s.token)

	return s, err
}

// sessionStorage keeps the login in SessionFile, so the bot doesn't log in again on every
// start. gotd writes the file with owner-only permissions but doesn't create its folder:
// a failed save drops the connection, so the folder is created here.
func (b *Btelegrammt) sessionStorage(path string) (telegram.SessionStorage, error) {
	if path == "" {
		b.Log.Warnf("%s is not set: the bot logs in again on every start", cfgSessionFile)

		var memory session.StorageMemory

		return &memory, nil
	}

	err := os.MkdirAll(filepath.Dir(path), 0o700)
	if err != nil {
		return nil, fmt.Errorf("creating the folder for %s: %w", cfgSessionFile, err)
	}

	info, err := os.Stat(path)
	if err == nil && info.Mode().Perm()&0o077 != 0 {
		b.Log.Warnf("%s can be read by other users, but it holds the bot's login: chmod 600 it", path)
	}

	return &session.FileStorage{Path: path}, nil
}

// registerHandlers routes the updates the bridge handles to their handlers.
func (b *Btelegrammt) registerHandlers() {
	b.dispatcher = tg.NewUpdateDispatcher()
	b.dispatcher.OnNewMessage(b.handleNewMessage)
	b.dispatcher.OnNewChannelMessage(b.handleNewChannelMessage)
	b.dispatcher.OnEditMessage(b.handleEditMessage)
	b.dispatcher.OnEditChannelMessage(b.handleEditChannelMessage)
	b.dispatcher.OnDeleteMessages(b.handleDeleteMessages)
	b.dispatcher.OnDeleteChannelMessages(b.handleDeleteChannelMessages)
	b.dispatcher.OnBotMessageReaction(b.handleBotMessageReaction)
}

// setUpClient creates the MTProto client with its peers and updates managers.
func (b *Btelegrammt) setUpClient(s settings) error {
	logger := gotdLogger{log: b.Log}

	var (
		options telegram.Options
		err     error
	)

	options.SessionStorage, err = b.sessionStorage(s.sessionFile)
	if err != nil {
		return err
	}

	// Pushed updates, and the updates in the results of our own calls, go through the
	// updates manager, which fetches what Telegram reports as missed (updatesTooLong,
	// gaps) before passing updates on.
	options.UpdateHandler = telegram.UpdateHandlerFunc(func(ctx context.Context, u tg.UpdatesClass) error {
		return b.gaps.Handle(ctx, u)
	})
	options.Middlewares = []telegram.Middleware{hook.UpdateHook(b.handleResultUpdates)}
	options.Logger = logger

	b.client = telegram.NewClient(s.apiID, s.apiHash, options)

	// The peers manager keeps the users and chats seen in updates, with their access
	// hashes, so sending to a configured chat ID needs no lookup once the chat was seen.
	var peersOptions peers.Options

	peersOptions.Logger = logger
	b.peers = peersOptions.Build(b.client.API())

	var gapsConfig updates.Config

	gapsConfig.Handler = b.peers.UpdateHook(telegram.UpdateHandlerFunc(b.handleUpdates))
	gapsConfig.AccessHasher, gapsConfig.Logger = b.peers, logger
	b.gaps = updates.New(gapsConfig)

	return nil
}

// run keeps the connection until ctx is cancelled. It reports on ready whether the login
// and the start of the updates manager worked, and asks the gateway to reconnect when the
// connection ends on its own afterwards.
func (b *Btelegrammt) run(ctx context.Context, token string, ready chan<- error, done chan<- struct{}) {
	defer close(done)

	loggedIn := false

	err := b.client.Run(ctx, func(ctx context.Context) error {
		selfID, loginErr := b.login(ctx, token)
		if loginErr != nil {
			return loginErr
		}

		// Set before the updates manager starts the handlers that read it.
		b.selfID = selfID

		var opts updates.AuthOptions

		// Start from the current state: messages sent while the bridge was offline
		// aren't replayed into the gateway.
		opts.IsBot, opts.Forget = true, true
		opts.OnStart = func(context.Context) {
			b.Log.Info("Receiving Telegram updates")

			loggedIn = true

			ready <- nil
		}

		return b.gaps.Run(ctx, b.client.API(), selfID, opts)
	})

	if !loggedIn {
		ready <- err
		return
	}

	if ctx.Err() == nil {
		b.Log.Errorf("Connection to Telegram ended: %s", err)

		var rmsg config.Message

		rmsg.Account, rmsg.Event = b.Account, config.EventFailure
		b.Remote <- rmsg
	}
}

// login logs in as the bot unless the session already is, and returns the bot's user ID.
func (b *Btelegrammt) login(ctx context.Context, token string) (int64, error) {
	b.Log.Info("Connected to Telegram, checking the saved login")

	status, err := b.client.Auth().Status(ctx)
	if err != nil {
		return 0, fmt.Errorf("checking the login: %w", err)
	}

	if !status.Authorized {
		b.Log.Info("Logging in with the bot token")

		_, err = b.client.Auth().Bot(ctx, token)
		if err != nil {
			return 0, fmt.Errorf("bot login: %w", err)
		}
	}

	// Through the peers manager, which needs the bot's own ID to keep access hashes.
	self, err := b.peers.Self(ctx)
	if err != nil {
		return 0, fmt.Errorf("reading the bot's own user: %w", err)
	}

	// A session file saved for another bot would silently log in as that bot.
	botID, _ := tokenBotID(token)
	if self.ID() != botID {
		return 0, fmt.Errorf("%w: delete %s or set another one", errOtherBot, cfgSessionFile)
	}

	username, _ := self.Username()
	b.Log.Infof("Logged in as @%s", username)

	return self.ID(), nil
}

func (b *Btelegrammt) handleUpdates(ctx context.Context, u tg.UpdatesClass) error {
	b.Log.Debugf("== Receiving updates %v", updateNames(u))

	return b.dispatcher.Handle(ctx, u)
}

// gotdLogger passes gotd's log to the bridge's logger. gotd's info messages are about
// connection details, so they go out at debug level; warnings and errors keep theirs.
type gotdLogger struct {
	log *logrus.Entry
}

func (l gotdLogger) Enabled(_ context.Context, level gotdlog.Level) bool {
	return l.log.Logger.IsLevelEnabled(logrusLevel(level))
}

func (l gotdLogger) Log(_ context.Context, level gotdlog.Level, msg string, attrs ...gotdlog.Attr) {
	fields := make(logrus.Fields, len(attrs))
	for _, attr := range attrs {
		fields[attr.Key] = attr.Value.String()
	}

	logLevel := logrusLevel(level)

	// gotd warns when Telegram reports a bad message that no call waits for. That's every
	// keep-alive ping caught by a server salt change, which gotd then sends again by
	// itself (mtproto/handle_bad_msg.go, as of gotd v0.166.1), so nothing is lost.
	if msg == gotdNoCallback && logLevel == logrus.WarnLevel {
		logLevel = logrus.DebugLevel
	}

	l.log.WithFields(fields).Log(logLevel, "gotd: "+msg)
}

// gotdNoCallback is gotd's warning for an error about a message no call waits for.
const gotdNoCallback = "rpc callback not set"

func logrusLevel(level gotdlog.Level) logrus.Level {
	switch {
	case level >= gotdlog.LevelError:
		return logrus.ErrorLevel
	case level >= gotdlog.LevelWarn:
		return logrus.WarnLevel
	default:
		return logrus.DebugLevel
	}
}

// tokenBotID returns the bot's user ID, which is the part of a bot token before the colon.
func tokenBotID(token string) (int64, error) {
	id, _, ok := strings.Cut(token, ":")
	if !ok {
		return 0, errBadToken
	}

	botID, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		return 0, errBadToken
	}

	return botID, nil
}

// updateNames lists the type names of the updates in a container, for debug logs.
func updateNames(u tg.UpdatesClass) []string {
	var list []tg.UpdateClass

	switch u := u.(type) {
	case *tg.Updates:
		list = u.Updates
	case *tg.UpdatesCombined:
		list = u.Updates
	case *tg.UpdateShort:
		list = []tg.UpdateClass{u.Update}
	default:
		return []string{u.TypeName()}
	}

	names := make([]string, 0, len(list))
	for _, update := range list {
		names = append(names, update.TypeName())
	}

	return names
}
