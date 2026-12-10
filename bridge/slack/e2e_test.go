//go:build e2e

// End-to-end test of the Slack bridge against a real Slack workspace.
//
// It feeds the bridge markdown messages as the gateway hands them over from
// Mattermost (formatting, thread reply, edit, long and non-ASCII messages),
// checks them through the Slack API, and checks that the bridge does not relay
// its own messages back. The messages are left in the channel for a visual
// check unless SLACK_E2E_CLEANUP=1.
//
//	SLACK_E2E_TOKEN=<bot token> SLACK_E2E_CHANNEL=mb-test \
//	go test -tags 'goolm e2e' -run E2E -v ./bridge/slack/
package bslack

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/matterbridge-org/matterbridge/bridge"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/sirupsen/logrus"
	"github.com/slack-go/slack"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const e2eMarkdown = `**Markdown test %[1]s**: **bold**, *italic*, ~~strike~~, ` + "`code`" + `, [a link](https://example.com)

# Heading

- bullet one
- bullet **two**

1. first
2. second

> a quote

| name | value |
|------|-------|
| a    | 1     |
| b    | 2     |

- [ ] task to do
- [x] task done

` + "```go\nfmt.Println(\"hello\")\n```" + `

Special characters: a < b && c > d, <b>not html</b>, <https://example.org>, 100%% sure`

type e2eSlack struct {
	b       *Bslack
	channel string
	chID    string
	run     string
	sent    []string
	rec     *e2eRecorder
}

// e2eRecorder keeps the messages Slack returns for chat.postMessage and
// chat.update (the bot may lack the scope to read the history), and the
// events the bridge skipped.
type e2eRecorder struct {
	mu       sync.Mutex
	next     http.RoundTripper
	messages map[string]json.RawMessage
	skipped  []string
}

func (r *e2eRecorder) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := r.next.RoundTrip(req)
	if err != nil || (!strings.HasSuffix(req.URL.Path, "/chat.postMessage") && !strings.HasSuffix(req.URL.Path, "/chat.update")) {
		return resp, err
	}

	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(body))

	var v struct {
		TS      string          `json:"ts"`
		Message json.RawMessage `json:"message"`
	}
	if json.Unmarshal(body, &v) == nil && v.TS != "" {
		r.mu.Lock()
		r.messages[v.TS] = v.Message
		r.mu.Unlock()
	}

	return resp, err
}

func (r *e2eRecorder) Levels() []logrus.Level { return logrus.AllLevels }

func (r *e2eRecorder) Fire(entry *logrus.Entry) error {
	if strings.HasPrefix(entry.Message, "Skipped message") {
		r.mu.Lock()
		r.skipped = append(r.skipped, entry.Message)
		r.mu.Unlock()
	} else if entry.Level <= logrus.WarnLevel {
		fmt.Fprintf(os.Stderr, "%s: %s\n", entry.Level, entry.Message)
	}

	return nil
}

// wasSkipped tells whether the bridge received and skipped an event of the
// message ts (containing text, to distinguish an edit).
func (r *e2eRecorder) wasSkipped(ts, text string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	for _, s := range r.skipped {
		if strings.Contains(s, ts) && strings.Contains(s, text) {
			return true
		}
	}

	return false
}

func newE2ESlack(t *testing.T) *e2eSlack {
	t.Helper()

	token, channel := os.Getenv("SLACK_E2E_TOKEN"), os.Getenv("SLACK_E2E_CHANNEL")
	if token == "" || channel == "" {
		t.Skip("SLACK_E2E_TOKEN and SLACK_E2E_CHANNEL must be set")
	}

	rec := &e2eRecorder{next: http.DefaultTransport, messages: map[string]json.RawMessage{}}
	http.DefaultTransport = rec

	logger := logrus.New()
	logger.SetLevel(logrus.DebugLevel)
	logger.SetOutput(io.Discard)
	logger.AddHook(rec)
	cfg := config.NewConfigFromString(logger, fmt.Appendf(nil, "[slack.e2e]\nToken=%q\nPreserveThreading=true\n", token))

	br := bridge.New(&config.Bridge{Account: "slack.e2e"})
	br.Config = cfg
	br.Log = logger.WithField("prefix", "slack")
	br.General = &config.Protocol{}

	b, ok := New(&bridge.Config{Bridge: br, Remote: make(chan config.Message, 100)}).(*Bslack)
	require.True(t, ok)
	require.NoError(t, b.Connect())
	t.Cleanup(func() { _ = b.Disconnect() })

	require.Eventually(t, func() bool { return b.actingBotID != "" }, 30*time.Second, 200*time.Millisecond,
		"the bot ID of the token is not known")
	require.Eventually(t, func() bool {
		return b.JoinChannel(config.ChannelInfo{Name: channel, ID: "e2e"}) == nil
	}, 30*time.Second, time.Second, "the bot cannot see channel %s", channel)

	chInfo, err := b.channels.getChannel(channel)
	require.NoError(t, err)

	return &e2eSlack{b: b, channel: channel, chID: chInfo.ID, run: time.Now().UTC().Format("15:04:05"), rec: rec}
}

func (e *e2eSlack) send(t *testing.T, text, id, parentID string) string {
	t.Helper()

	newID, err := e.b.Send(config.Message{
		Text: text, ID: id, ParentID: parentID,
		Channel: e.channel, Account: "slack.e2e", Protocol: "mattermost",
		Username: "Matterbridge test",
	})
	require.NoError(t, err)
	require.NotEmpty(t, newID)

	if id == "" {
		e.sent = append(e.sent, newID)
	}

	return newID
}

// fetch returns the message ts as Slack stored it, from the reply to its
// chat.postMessage or last chat.update.
func (e *e2eSlack) fetch(t *testing.T, ts string) slack.Message {
	t.Helper()

	e.rec.mu.Lock()
	raw, ok := e.rec.messages[ts]
	e.rec.mu.Unlock()
	require.True(t, ok, "no reply recorded for message %s", ts)

	var msg slack.Message
	require.NoError(t, json.Unmarshal(raw, &msg), "%s", raw)

	blocks, err := json.Marshal(msg.Blocks)
	require.NoError(t, err)

	if len(blocks) > 4000 { // only the end of long messages
		blocks = append([]byte("..."), blocks[len(blocks)-1500:]...)
	}

	t.Logf("message %s: bot_id=%s username=%q thread_ts=%s text=%d chars\nblocks: %s",
		ts, msg.BotID, msg.Username, msg.ThreadTimestamp, len([]rune(msg.Text)), blocks)

	return msg
}

// skipped checks that the bridge received our message ts back from Slack and
// skipped it.
func (e *e2eSlack) skipped(t *testing.T, ts, text string) {
	t.Helper()

	assert.Eventually(t, func() bool { return e.rec.wasSkipped(ts, text) }, 15*time.Second, 200*time.Millisecond,
		"the bridge did not receive and skip message %s (%s)", ts, text)
}

// noEcho checks that the bridge relays none of the messages it posted.
func (e *e2eSlack) noEcho(t *testing.T) {
	t.Helper()

	deadline := time.After(8 * time.Second)

	for {
		select {
		case msg := <-e.b.Remote:
			assert.NotContains(t, msg.Text, e.run, "our own message was relayed back: %#v", msg)
		case <-deadline:
			return
		}
	}
}

func TestE2ESlackMarkdown(t *testing.T) {
	e := newE2ESlack(t)

	t.Cleanup(func() {
		if os.Getenv("SLACK_E2E_CLEANUP") != "1" {
			return
		}

		for _, ts := range e.sent {
			_, _, _ = e.b.sc.DeleteMessage(e.chID, ts)
		}
	})

	t.Run("markdown is rendered and our message is not relayed back", func(t *testing.T) {
		id := e.send(t, fmt.Sprintf(e2eMarkdown, e.run), "", "")

		msg := e.fetch(t, id)
		assert.Equal(t, e.b.actingBotID, msg.BotID)
		assert.Equal(t, "Matterbridge test", msg.Username)
		assert.True(t, e.b.isOwnMessage(&msg.Msg))
		assert.NotEmpty(t, msg.Blocks.BlockSet)

		e.skipped(t, id, "Markdown test")
		e.noEcho(t)

		t.Run("thread reply, then edit", func(t *testing.T) {
			reply := e.send(t, "Thread reply **"+e.run+"**", "", id)
			assert.Equal(t, id, e.fetch(t, reply).ThreadTimestamp)
			e.skipped(t, reply, "Thread reply")

			e.send(t, "Thread reply **"+e.run+"** (edited with a [link](https://example.com))", reply, id)
			edited := e.fetch(t, reply)
			assert.Contains(t, edited.Text, "edited")
			assert.True(t, e.b.isOwnMessage(&edited.Msg))
			e.skipped(t, reply, "edited with a")

			e.noEcho(t)
		})
	})

	e.lengthTests(t)
	e.noEcho(t)
}

// lengthTests checks where long messages are clipped.
func (e *e2eSlack) lengthTests(t *testing.T) {
	t.Helper()

	t.Run("long messages are no longer clipped at 3000 characters", func(t *testing.T) {
		var sb strings.Builder

		fmt.Fprintf(&sb, "**Long message %s** (about 11000 characters, must not be clipped)\n\n", e.run)

		for i := 1; sb.Len() < 11000; i++ {
			fmt.Fprintf(&sb, "%d. line %d of a long message, with some **bold** text to fill it.\n", i, i)
		}

		msg := e.fetch(t, e.send(t, sb.String(), "", ""))
		assert.NotContains(t, msg.Text, "<clipped message>")
		assert.GreaterOrEqual(t, len([]rune(msg.Text)), 11000)
	})

	t.Run("messages over 12000 characters are clipped", func(t *testing.T) {
		text := fmt.Sprintf("**Too long message %s** (13000 characters, clipped at 12000)\n\n", e.run) +
			strings.Repeat("0123456789 ", 1200)

		msg := e.fetch(t, e.send(t, text, "", ""))
		// Slack escapes <, > and & in the text it stores.
		assert.True(t, strings.HasSuffix(msg.Text, "&lt;clipped message&gt;"), "text ends with %q",
			msg.Text[max(0, len(msg.Text)-40):])
	})

	t.Run("non-ASCII text counts characters, not bytes", func(t *testing.T) {
		const (
			title    = "**日本語のテスト %s** (5000 characters, 15000 bytes, must not be clipped)\n\n" //nolint:gosmopolitan // on purpose
			sentence = "日本語の文章です。"                                                              //nolint:gosmopolitan // on purpose
		)

		text := fmt.Sprintf(title, e.run) + strings.Repeat(sentence, 550)

		msg := e.fetch(t, e.send(t, text, "", ""))
		assert.NotContains(t, msg.Text, "<clipped message>")
	})
}
