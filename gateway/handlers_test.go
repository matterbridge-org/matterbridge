package gateway

import (
	"github.com/matterbridge-org/matterbridge/bridge"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/stretchr/testify/assert"

	"testing"
)

func TestIgnoreEvent(t *testing.T) {
	eventTests := map[string]struct {
		input  string
		dest   *bridge.Bridge
		output bool
	}{
		"avatar mattermost": {
			input:  config.EventAvatarDownload,
			dest:   &bridge.Bridge{Protocol: "mattermost"},
			output: false,
		},
		"avatar slack": {
			input:  config.EventAvatarDownload,
			dest:   &bridge.Bridge{Protocol: "slack"},
			output: true,
		},
		"avatar telegram": {
			input:  config.EventAvatarDownload,
			dest:   &bridge.Bridge{Protocol: "telegram"},
			output: false,
		},
	}
	gw := &Gateway{}
	for testname, testcase := range eventTests {
		output := gw.ignoreEvent(testcase.input, testcase.dest)
		assert.Equalf(t, testcase.output, output, "case '%s' failed", testname)
	}

}

func TestExtractNick(t *testing.T) {
	eventTests := map[string]struct {
		search         string
		extract        string
		username       string
		text           string
		resultUsername string
		resultText     string
	}{
		"test1": {
			search:         "fromsomething",
			extract:        "<(.*?)>\\s+",
			username:       "fromsomething",
			text:           "<userx> blahblah",
			resultUsername: "userx",
			resultText:     "blahblah",
		},
		"test2": {
			search: "<.*?bot>",
			//extract:        `\((.*?)\)\s+`,
			extract:        "\\((.*?)\\)\\s+",
			username:       "<matterbot>",
			text:           "(userx) blahblah (abc) test",
			resultUsername: "userx",
			resultText:     "blahblah (abc) test",
		},
	}
	//	gw := &Gateway{}
	for testname, testcase := range eventTests {
		resultUsername, resultText, _ := extractNick(testcase.search, testcase.extract, testcase.username, testcase.text)
		assert.Equalf(t, testcase.resultUsername, resultUsername, "case '%s' failed", testname)
		assert.Equalf(t, testcase.resultText, resultText, "case '%s' failed", testname)
	}

}

func TestHandleFilesComment(t *testing.T) {
	const text = "hello"

	file := func(comment string) any {
		var fi config.FileInfo

		fi.Name = "a.png"
		fi.Comment = comment

		return fi
	}

	tests := map[string]struct {
		text     string
		files    []any
		comments []string
	}{
		"text without comments goes to the first file": {
			text:     text,
			files:    []any{file(""), file("")},
			comments: []string{text, ""},
		},
		"existing comment is kept": {
			text:     text,
			files:    []any{file(""), file("caption")},
			comments: []string{"", "caption"},
		},
		"no text leaves files alone": {
			text:     "",
			files:    []any{file("")},
			comments: []string{""},
		},
	}

	for name, tc := range tests {
		var msg config.Message

		msg.Text = tc.text
		msg.Extra = map[string][]any{"file": tc.files}
		handleFilesComment(&msg)

		assert.Equalf(t, tc.text, msg.Text, "case '%s': text must not change", name)

		for i, f := range msg.Extra["file"] {
			fi, ok := f.(config.FileInfo)
			assert.Truef(t, ok, "case '%s' file %d is not a FileInfo", name, i)
			assert.Equalf(t, tc.comments[i], fi.Comment, "case '%s' file %d", name, i)
		}
	}
}
