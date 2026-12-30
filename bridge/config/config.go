package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify" // TODO: lock viper for writing when the config file changes, as that is not concurrency safe
	"github.com/sirupsen/logrus"
	"github.com/spf13/viper"
)

const (
	EventJoinLeave         = "join_leave" // left for backwards compatibility
	EventJoin              = "join"
	EventLeave             = "leave"
	EventTopicChange       = "topic_change"
	EventFailure           = "failure"
	EventFileFailureSize   = "file_failure_size"
	EventAvatarDownload    = "avatar_download"
	EventRejoinChannels    = "rejoin_channels"
	EventUserAction        = "user_action"
	EventMsgDelete         = "msg_delete"
	EventFileDelete        = "file_delete"
	EventAPIConnected      = "api_connected"
	EventUserTyping        = "user_typing"
	EventGetChannelMembers = "get_channel_members"
	EventNoticeIRC         = "notice_irc"
	// EventReactionAdd and EventReactionRemove carry a reaction (emoji) added to
	// or removed from the message with ID: Text is the emoji name, in the Slack
	// format ("+1", "wave::skin-tone-2").
	EventReactionAdd    = "reaction_add"
	EventReactionRemove = "reaction_remove"
)

const ParentIDNotFound = "msg-parent-not-found"

type Message struct {
	Text      string    `json:"text"`
	Channel   string    `json:"channel"`
	Username  string    `json:"username"`
	UserID    string    `json:"userid"` // userid on the bridge
	Avatar    string    `json:"avatar"`
	Account   string    `json:"account"`
	Event     string    `json:"event"`
	Protocol  string    `json:"protocol"`
	Gateway   string    `json:"gateway"`
	ParentID  string    `json:"parent_id"`
	Timestamp time.Time `json:"timestamp"`
	ID        string    `json:"id"`
	Extra     map[string][]any
}

func (m Message) ParentNotFound() bool {
	return m.ParentID == ParentIDNotFound
}

// IsReaction returns true if the message is a reaction added or removed.
func (m Message) IsReaction() bool {
	return m.Event == EventReactionAdd || m.Event == EventReactionRemove
}

func (m Message) ParentValid() bool {
	return m.ParentID != "" && !m.ParentNotFound()
}

// GetFileInfos extracts typed FileInfo list from the message.
//
// This method is guaranteed not to fail. The inner type casting should never
// fail, but will simply produce a warning if that's the case.
func (m Message) GetFileInfos(log *logrus.Entry) *[]*FileInfo {
	var fileInfos []*FileInfo

	for _, file := range m.Extra["file"] {
		fileInfo, ok := file.(FileInfo)
		if !ok {
			// This should never happen, unless a bridge receiving an external message
			// produces an invalid Extra field where the File is not valid FileInfo.
			// TODO: log more information about the message for debugging.
			log.Warn(FileCastError())
			continue
		}

		fileInfos = append(fileInfos, &fileInfo)
	}

	return &fileInfos
}

// FileInfo is an attachment contained in a message.
//
// When receiving an attachment (eg. an image), a bridge should populate the
// Data/Size fields.
//
// When the media server is enabled, for services that don't support file upload
// (such as IRC), the gateway router will upload the file to the media server
// and populate the URL/SHA fields. The Data/Size fields are not removed
// in this process. See handleFiles in gateway/handlers.go
type FileInfo struct {
	Name     string
	Data     *[]byte
	Comment  string
	URL      string
	Size     int64
	Avatar   bool
	SHA      string
	NativeID string
}

var errFileCast = errors.New("failed to cast config.FileInfo")

func FileCastError() error {
	return fmt.Errorf("%w", errFileCast)
}

type ChannelInfo struct {
	Name        string
	Account     string
	Direction   string
	ID          string
	SameChannel map[string]bool
	Options     ChannelOptions
}

type ChannelMember struct {
	Username    string
	Nick        string
	UserID      string
	ChannelID   string
	ChannelName string
}

type ChannelMembers []ChannelMember

type Protocol struct {
	AllowMention           []string // discord
	BindAddress            string   // mattermost, slack // DEPRECATED
	Buffer                 int      // api
	Charset                string   // irc
	ClientID               string   // msteams
	Casemapping            string   // IRC, auto-configured setting for allowable characters in nicks, not configurable
	ColorNicks             bool     // only irc for now
	CustomStatus           string   // discord
	Debug                  bool     // general
	DebugLevel             int      // only for irc now
	DeviceID               string   // matrix
	DisableMarkdownParsing bool     // matrix
	DisableWebPagePreview  bool     // telegram
	EditSuffix             string   // mattermost, slack, discord, telegram
	EditDisable            bool     // mattermost, slack, discord, telegram
	EditMaxDays            int      // discord
	EmbedFormat            string   // discord
	HTMLDisable            bool     // matrix
	IconURL                string   // mattermost, slack
	IgnoreFailureOnStart   bool     // general
	IgnoreNicks            string   // all protocols
	IgnoreMessages         string   // all protocols
	Jid                    string   // xmpp
	JoinDelay              string   // all protocols
	Label                  string   // all protocols
	Login                  string   // mattermost, matrix
	LogFile                string   // general
	MediaDownloadBlackList []string
	MediaDownloadPath      string // Write upload to a file on the same server.
	MediaDownloadSize      int    // all protocols
	MediaServerDownload    string
	MediaConvertTgs        string     // telegram
	MediaConvertWebPToPNG  bool       // telegram
	MessageDelay           int        // IRC, time in millisecond to wait between messages
	MessageFormat          string     // telegram
	MessageLength          int        // IRC, max length of a message allowed, defaults to 512 (counting CRLF)
	MessagePrefix          int        // IRC, current length of message prefix for bot, not configurable
	MessageQueue           int        // IRC, size of message queue for flood control
	MessageSplit           bool       // IRC, split long messages, default true.  If set false, let the irc library handle splitting
	MessageSplitMaxCount   int        // discord, split long messages into at most this many messages instead of clipping (MessageLength=1950 cannot be configured)
	Muc                    string     // xmpp
	MxID                   string     // matrix
	Name                   string     // all protocols
	Nick                   string     // all protocols
	NickFormatter          string     // mattermost, slack
	NickServNick           string     // IRC
	NickServUsername       string     // IRC
	NickServPassword       string     // IRC
	NicksPerRow            int        // mattermost, slack
	NoHomeServerSuffix     bool       // matrix
	NoSendJoinPart         bool       // all protocols
	NoTLS                  bool       // mattermost, xmpp
	Password               string     // IRC,mattermost,XMPP,matrix
	PickleKey              string     // matrix
	PrefixMessagesWithNick bool       // mattemost, slack
	PreserveThreading      bool       // slack
	Protocol               string     // all protocols
	QuoteDisable           bool       // telegram,discord
	QuoteFormat            string     // telegram,discord
	QuoteLengthLimit       int        // telegram,discord
	RealName               string     // IRC
	RecoveryKey            string     // matrix
	RejoinDelay            int        // IRC
	RelayFallbackNick      string     // IRC, fallback nick to use when SanitizeNick results in an empty message
	RelayMsgSep            string     // IRC, autodetected, required separator char(s) in relayed nicks, not configurable
	ReplaceMessages        [][]string // all protocols
	ReplaceNicks           [][]string // all protocols
	RemoteNickFormat       string     // all protocols
	RunCommands            []string   // IRC
	Server                 string     // IRC,mattermost,XMPP,discord,matrix
	SessionFile            string     // msteams,whatsapp
	ShowJoinPart           bool       // all protocols
	ShowTopicChange        bool       // slack
	ShowUserTyping         bool       // slack
	ShowEmbeds             bool       // discord
	SkipEncrypted          bool       // xmpp
	SkipTLSVerify          bool       // IRC, mattermost
	SkipVersionCheck       bool       // mattermost
	StripNick              bool       // all protocols
	StripMarkdown          bool       // irc
	SyncTopic              bool       // slack
	TengoModifyMessage     string     // general
	Team                   string     // mattermost
	TeamID                 string     // msteams
	TenantID               string     // msteams
	Token                  string     // slack, discord, api, matrix
	Topic                  string     // zulip
	URL                    string     // mattermost, slack // DEPRECATED
	UseAPI                 bool       // mattermost, slack
	UseLocalAvatar         []string   // discord
	UseSASL                bool       // IRC
	UseTLS                 bool       // IRC
	UseDiscriminator       bool       // discord
	UseFirstName           bool       // telegram
	UseUserName            bool       // discord, matrix, mattermost
	UseInsecureURL         bool       // telegram
	UseMSC4144             bool       // matrix
	UserName               string     // IRC
	UseRelayFallback       bool       // IRC, controls whether RelayFallbackNick is used, defaults to true
	UseRelayMsg            bool       // IRC
	VerboseJoinPart        bool       // IRC
	WebhookBindAddress     string     // mattermost, slack
	WebhookURL             string     // mattermost, slack
}

type ChannelOptions struct {
	Key        string // irc, xmpp
	WebhookURL string // discord
	Topic      string // zulip
}

type Bridge struct {
	Account     string
	Channel     string
	Options     ChannelOptions
	SameChannel bool
}

type Gateway struct {
	Name   string
	Enable bool
	In     []Bridge
	Out    []Bridge
	InOut  []Bridge
}

type Tengo struct {
	InMessage        string
	Message          string
	RemoteNickFormat string
	OutMessage       string
}

type SameChannelGateway struct {
	Name     string
	Enable   bool
	Channels []string
	Accounts []string
}

type BridgeValues struct {
	API                map[string]Protocol
	IRC                map[string]Protocol
	Mattermost         map[string]Protocol
	Matrix             map[string]Protocol
	Slack              map[string]Protocol
	SlackLegacy        map[string]Protocol
	Steam              map[string]Protocol
	XMPP               map[string]Protocol
	Discord            map[string]Protocol
	Telegram           map[string]Protocol
	Rocketchat         map[string]Protocol
	SSHChat            map[string]Protocol
	WhatsApp           map[string]Protocol // TODO is this struct used? Search for "SlackLegacy" for example didn't return any results
	Zulip              map[string]Protocol
	Keybase            map[string]Protocol
	Mumble             map[string]Protocol
	Fluxer             map[string]Protocol
	Stoat              map[string]Protocol
	General            Protocol
	Tengo              Tengo
	Gateway            []Gateway
	SameChannelGateway []SameChannelGateway
}

type Config interface {
	Viper() *viper.Viper
	BridgeValues() *BridgeValues
	IsKeySet(key string) bool
	GetBool(key string) (bool, bool)
	GetInt(key string) (int, bool)
	GetString(key string) (string, bool)
	GetStringSlice(key string) ([]string, bool)
	GetStringSlice2D(key string) ([][]string, bool)
	IsFilenameBlacklisted(filename string) bool
	SetVal(key string, value any)
}

type config struct {
	sync.RWMutex

	logger                        *logrus.Entry
	v                             *viper.Viper
	cv                            *BridgeValues
	MediaDownloadBlackListRegexes *[]*regexp.Regexp
}

// NewConfig instantiates a new configuration based on the specified configuration file path.
func NewConfig(rootLogger *logrus.Logger, cfgfile string) Config {
	logger := rootLogger.WithFields(logrus.Fields{"prefix": "config"})

	viper.SetConfigFile(cfgfile)

	input, err := os.ReadFile(cfgfile) //nolint:gosec
	if err != nil {
		logger.Fatalf("Failed to read configuration file: %#v", err)
	}

	cfgtype := detectConfigType(cfgfile)
	mycfg := newConfigFromString(logger, input, cfgtype)
	if mycfg.cv.General.LogFile != "" {
		logfile, err := os.OpenFile(mycfg.cv.General.LogFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
		if err == nil {
			logger.Info("Opening log file ", mycfg.cv.General.LogFile)
			rootLogger.Out = logfile
		} else {
			logger.Warn("Failed to open ", mycfg.cv.General.LogFile)
		}
	}
	if mycfg.cv.General.MediaDownloadSize == 0 {
		mycfg.cv.General.MediaDownloadSize = 1000000
	}

	// Precompile MediaBlackList regexes so we make sure they're correct,
	// and they don't have to be compiled on every file attachment, because
	// that's a slow operation.
	mycfg.compileMediaDownloadBlackListRegexes()

	viper.WatchConfig()
	viper.OnConfigChange(func(e fsnotify.Event) {
		logger.Println("Config file changed:", e.Name)
	})

	return mycfg
}

// NewConfigFromString instantiates a new configuration based on the specified string.
func NewConfigFromString(rootLogger *logrus.Logger, input []byte) Config {
	logger := rootLogger.WithFields(logrus.Fields{"prefix": "config"})
	return newConfigFromString(logger, input, "toml")
}

func (c *config) BridgeValues() *BridgeValues {
	return c.cv
}

func (c *config) Viper() *viper.Viper {
	return c.v
}

func (c *config) IsKeySet(key string) bool {
	defer c.handlePanic()

	c.RLock()
	isset := c.v.IsSet(key)
	c.RUnlock()

	return isset
}

func (c *config) GetBool(key string) (bool, bool) {
	defer c.handlePanic()

	c.RLock()
	mykey := c.v.GetBool(key)
	isset := c.v.IsSet(key)
	c.RUnlock()

	return mykey, isset
}

func (c *config) GetInt(key string) (int, bool) {
	defer c.handlePanic()

	c.RLock()
	mykey := c.v.GetInt(key)
	isset := c.v.IsSet(key)
	c.RUnlock()

	return mykey, isset
}

func (c *config) GetString(key string) (string, bool) {
	defer c.handlePanic()

	c.RLock()
	mykey := c.v.GetString(key)
	isset := c.v.IsSet(key)
	c.RUnlock()

	return mykey, isset
}

func (c *config) GetStringSlice(key string) ([]string, bool) {
	defer c.handlePanic()

	c.RLock()
	mykey := c.v.GetStringSlice(key)
	isset := c.v.IsSet(key)
	c.RUnlock()

	return mykey, isset
}

func (c *config) GetStringSlice2D(key string) ([][]string, bool) {
	defer c.handlePanic()

	var result [][]string

	c.RLock()
	defer c.RUnlock()

	raw := c.v.Get(key)
	if raw == nil {
		// The key is simply not configured (e.g. optional ReplaceMessages,
		// ExtractNicks), this is not an error.
		return nil, false
	}

	res, ok := raw.([]any)
	if !ok {
		c.logger.Errorf("GetStringSlice2D: key %s should be an array of strings", key)

		return nil, false
	}

	for idx, entry := range res {
		values := []string{}

		if entries, ok := entry.([]any); ok {
			for jdx, entry := range entries {
				val, ok := entry.(string)
				if !ok {
					c.logger.Errorf("GetStringSlice2D: key %s[%d][%d] should be a string", key, idx, jdx)

					return nil, false
				}

				values = append(values, val)
			}
		} else {
			c.logger.Errorf("GetStringSlice2D: key %s[%d] should be an array of strings", key, idx)
		}

		result = append(result, values)
	}

	return result, true
}

func (c *config) SetVal(key string, value any) {
	defer c.handlePanic()

	c.Lock()
	c.v.Set(key, value)
	c.Unlock()
}

// IsFilenameBlackListed checks if a given file name matches the
// configured blacklist. This is useful to filter potentially-harmful
// files that could be served over HTTP (eg. `.html` with XSS).
func (c *config) IsFilenameBlacklisted(filename string) bool {
	defer c.handlePanic()

	c.RLock()
	for _, re := range *c.MediaDownloadBlackListRegexes {
		if re.MatchString(filename) {
			c.RUnlock()

			return true
		}
	}

	c.RUnlock()

	return false
}

func GetIconURL(msg *Message, iconURL string) string {
	info := strings.Split(msg.Account, ".")
	protocol := info[0]
	name := info[1]
	iconURL = strings.ReplaceAll(iconURL, "{NICK}", msg.Username)
	iconURL = strings.ReplaceAll(iconURL, "{BRIDGE}", name)
	iconURL = strings.ReplaceAll(iconURL, "{PROTOCOL}", protocol)

	return iconURL
}

type TestConfig struct {
	Config

	Overrides map[string]any
}

func (c *TestConfig) IsKeySet(key string) bool {
	_, ok := c.Overrides[key]
	return ok || c.Config.IsKeySet(key)
}

func (c *TestConfig) GetBool(key string) (bool, bool) {
	val, ok := c.Overrides[key]
	if ok {
		return val.(bool), true
	}
	return c.Config.GetBool(key)
}

func (c *TestConfig) GetInt(key string) (int, bool) {
	if val, ok := c.Overrides[key]; ok {
		return val.(int), true
	}
	return c.Config.GetInt(key)
}

func (c *TestConfig) GetString(key string) (string, bool) {
	if val, ok := c.Overrides[key]; ok {
		return val.(string), true
	}
	return c.Config.GetString(key)
}

func (c *TestConfig) GetStringSlice(key string) ([]string, bool) {
	if val, ok := c.Overrides[key]; ok {
		return val.([]string), true
	}
	return c.Config.GetStringSlice(key)
}

func (c *TestConfig) GetStringSlice2D(key string) ([][]string, bool) {
	if val, ok := c.Overrides[key]; ok {
		return val.([][]string), true
	}
	return c.Config.GetStringSlice2D(key)
}

func (c *config) compileMediaDownloadBlackListRegexes() {
	regexes := []*regexp.Regexp{}

	// TODO: apparently c.cv.General does not get updated when config reloads
	// see https://github.com/matterbridge-org/matterbridge/issues/57
	// for _, regex := range c.cv.General.MediaDownloadBlackList {
	for _, regex := range c.v.GetStringSlice("general.MediaDownloadBlackList") {
		c.logger.Debugf("Found blacklist regex %s", regex)

		re, err := regexp.Compile(regex)
		if err != nil {
			c.logger.Errorf("incorrect regexp %s for MediaDownloadBlackList", regex)
			continue
		}

		regexes = append(regexes, re)
	}

	c.MediaDownloadBlackListRegexes = &regexes
	c.logger.Debug("Successfully applied new `MediaDownloadBlackList` regexes")
}

// detectConfigType detects JSON and YAML formats, defaults to TOML.
func detectConfigType(cfgfile string) string {
	fileExt := filepath.Ext(cfgfile)
	switch fileExt {
	case ".json":
		return "json"
	case ".yaml", ".yml":
		return "yaml"
	}
	return "toml"
}

// TODO: Detect whether any locks are currently set (a feature for debug mode only)
func (c *config) handlePanic() {
	r := recover()
	if r != nil {
		c.logger.Warnf("Recovered from panic: %#v", r)
	}
}

func newConfigFromString(logger *logrus.Entry, input []byte, cfgtype string) *config {
	viper.SetConfigType(cfgtype)
	viper.SetDefault("General.RemoteNickFormat", "[{PROTOCOL}] <{NICK}> ") // fixes #162
	viper.SetDefault("General.Charset", "utf-8")                           // fixes #120 (it's irc-only, but shouldn't hurt to put it here)
	viper.SetDefault("General.MessageSplit", true)                         // fixes #190 (irc-only, but should be fine here.  Override it to prefer the girc split function)
	viper.SetEnvPrefix("matterbridge")
	viper.SetEnvKeyReplacer(strings.NewReplacer(".", "_", "-", "_"))
	viper.AutomaticEnv()

	err := viper.ReadConfig(bytes.NewBuffer(input))
	if err != nil {
		logger.Fatalf("Failed to parse the configuration: %s", err)
	}

	cfg := &BridgeValues{}
	err = viper.Unmarshal(cfg)
	if err != nil {
		logger.Fatalf("Failed to load the configuration: %s", err)
	}
	return &config{
		logger: logger,
		v:      viper.GetViper(),
		cv:     cfg,
	}
}
