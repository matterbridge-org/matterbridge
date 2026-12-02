package btelegrammt

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	gotdlog "github.com/gotd/log"
	"github.com/gotd/td/session"
	"github.com/gotd/td/tg"
	"github.com/matterbridge-org/matterbridge/bridge"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/sirupsen/logrus"
	logrustest "github.com/sirupsen/logrus/hooks/test"
	"github.com/stretchr/testify/assert"
)

const testToken = "123456:secret"

func newTestBridge(settings string) *Btelegrammt {
	logger := logrus.New()
	logger.SetOutput(io.Discard)

	var br bridge.Bridge

	br.Account, br.Log = "telegrammt.test", logrus.NewEntry(logger)
	br.Config = config.NewConfigFromString(logger, []byte("[telegrammt.test]\n"+settings))

	var cfg bridge.Config

	cfg.Bridge = &br

	b, _ := New(&cfg).(*Btelegrammt)

	return b
}

func TestReadSettings(t *testing.T) {
	tests := map[string]struct {
		settings string
		err      error
	}{
		"complete":        {"Token=\"" + testToken + "\"\nApiID=42\nApiHash=\"hash\"\n", nil},
		"no token":        {"ApiID=42\nApiHash=\"hash\"\n", errMissingSetting},
		"no api id":       {"Token=\"" + testToken + "\"\nApiHash=\"hash\"\n", errMissingSetting},
		"no api hash":     {"Token=\"" + testToken + "\"\nApiID=42\n", errMissingSetting},
		"not a bot token": {"Token=\"secret\"\nApiID=42\nApiHash=\"hash\"\n", errBadToken},
	}

	for name, tc := range tests {
		_, err := newTestBridge(tc.settings).readSettings()
		if tc.err == nil {
			assert.NoErrorf(t, err, "case '%s' failed", name)
		} else {
			assert.ErrorIsf(t, err, tc.err, "case '%s' failed", name)
		}
	}
}

func TestTokenBotID(t *testing.T) {
	id, err := tokenBotID(testToken)
	assert.NoError(t, err)
	assert.Equal(t, int64(123456), id, "the bot's ID is the part before the colon")

	for _, token := range []string{"", "secret", "abc:secret"} {
		_, err = tokenBotID(token)
		assert.ErrorIsf(t, err, errBadToken, "%q is not a bot token", token)
	}
}

func TestSessionStorage(t *testing.T) {
	b := newTestBridge("")

	storage, err := b.sessionStorage("")
	assert.NoError(t, err)

	_, inMemory := storage.(*session.StorageMemory)
	assert.True(t, inMemory, "without SessionFile the session is kept in memory")

	folder := filepath.Join(t.TempDir(), "sessions")
	path := filepath.Join(folder, "session.json")

	storage, err = b.sessionStorage(path)
	assert.NoError(t, err)

	file, ok := storage.(*session.FileStorage)
	if assert.True(t, ok, "with SessionFile the session is kept in that file") {
		assert.Equal(t, path, file.Path)
		assert.NoError(t, file.StoreSession(t.Context(), []byte("{}")), "a missing folder is created")
	}

	info, err := os.Stat(folder)
	if assert.NoError(t, err) {
		assert.Equal(t, os.FileMode(0o700), info.Mode().Perm(), "only the owner can open the session folder")
	}

	info, err = os.Stat(path)
	if assert.NoError(t, err) {
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "only the owner can read the session file")
	}

	blocker := filepath.Join(t.TempDir(), "file")
	assert.NoError(t, os.WriteFile(blocker, nil, 0o600))

	_, err = b.sessionStorage(filepath.Join(blocker, "session.json"))
	assert.Error(t, err, "a folder that can't be created is an error")
}

func TestUpdateNames(t *testing.T) {
	var deleted tg.UpdateDeleteChannelMessages

	var edited tg.UpdateEditMessage

	var updates tg.Updates

	updates.Updates = []tg.UpdateClass{&deleted, &edited}

	var short tg.UpdateShort

	short.Update = &deleted

	var tooLong tg.UpdatesTooLong

	assert.Equal(t, []string{deleted.TypeName(), edited.TypeName()}, updateNames(&updates), "every update in a container")
	assert.Equal(t, []string{deleted.TypeName()}, updateNames(&short), "the update in a short container")
	assert.Equal(t, []string{tooLong.TypeName()}, updateNames(&tooLong), "a container without updates names itself")
}

func TestGotdLogger(t *testing.T) {
	logger, hook := logrustest.NewNullLogger()
	logger.SetLevel(logrus.InfoLevel)

	l := gotdLogger{log: logrus.NewEntry(logger)}

	assert.False(t, l.Enabled(t.Context(), gotdlog.LevelInfo), "gotd's info is debug level here")
	assert.True(t, l.Enabled(t.Context(), gotdlog.LevelWarn))

	l.Log(t.Context(), gotdlog.LevelError, "failed", gotdlog.String("dc", "2"))

	entry := hook.LastEntry()
	if assert.NotNil(t, entry) {
		assert.Equal(t, logrus.ErrorLevel, entry.Level, "errors keep their level")
		assert.Equal(t, "gotd: failed", entry.Message)
		assert.Equal(t, "2", entry.Data["dc"], "attributes become log fields")
	}

	assert.Equal(t, logrus.WarnLevel, logrusLevel(gotdlog.LevelWarn))
	assert.Equal(t, logrus.DebugLevel, logrusLevel(gotdlog.LevelDebug))
}

func TestGotdLoggerNoCallback(t *testing.T) {
	logger, hook := logrustest.NewNullLogger()
	logger.SetLevel(logrus.DebugLevel)

	l := gotdLogger{log: logrus.NewEntry(logger)}

	l.Log(t.Context(), gotdlog.LevelWarn, gotdNoCallback, gotdlog.Int64("msg_id", 1))

	if entry := hook.LastEntry(); assert.NotNil(t, entry) {
		assert.Equal(t, logrus.DebugLevel, entry.Level, "a bad message about a ping nobody waits for is no warning")
	}

	l.Log(t.Context(), gotdlog.LevelWarn, gotdNoCallback+" (result for unknown/expired request)")

	if entry := hook.LastEntry(); assert.NotNil(t, entry) {
		assert.Equal(t, logrus.WarnLevel, entry.Level, "a late result of a call stays a warning")
	}
}
