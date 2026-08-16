package nix

import (
	"encoding/json"
	"regexp"
	"strings"
)

// nix's --log-format internal-json emits one JSON object per line behind an
// `@nix ` prefix, interleaved with plain lines from whatever wrapped it —
// nixos-rebuild prints "building the system configuration..." itself, outside
// the protocol.
//
// Parsing it rather than reading the human format buys two things the default
// output cannot give: real progress counts, and errors that carry their file
// and line as fields instead of embedded in prose.
const nixLogPrefix = "@nix "

// Activity types, from nix's src/libutil/logging.hh. Only the ones worth
// counting are named; the rest are ignored rather than enumerated, since the
// list grows between releases and an unknown type must not break parsing.
const (
	actCopyPaths = 103
	actBuilds    = 104
	actBuild     = 105
)

// Result types, same source.
const (
	resProgress    = 105
	resSetExpected = 106
)

// Progress is what the counters add up to.
type Progress struct {
	BuildsDone     int
	BuildsExpected int
	BuildsRunning  int
	BuildsFailed   int

	DownloadsDone     int
	DownloadsExpected int

	// Current is the most recent thing nix said it was doing — usually
	// "building '/nix/store/….drv'". Empty until something starts.
	Current string
}

// Active reports whether there is anything to show. A rebuild that is entirely
// cached never starts a build activity, and rendering "0 of 0" for it is worse
// than rendering nothing.
func (p Progress) Active() bool {
	return p.BuildsExpected > 0 || p.DownloadsExpected > 0 || p.Current != ""
}

// LogEvent is one parsed line.
type LogEvent struct {
	// Text is a human-readable line to append to the log, or empty for events
	// that carry no text (progress ticks, activity starts with no message).
	Text string

	// Position is set when nix reported a file location as structured fields,
	// which it does for eval errors. More reliable than scraping the text.
	Position *Position

	// ProgressChanged is true when the counters moved.
	ProgressChanged bool
}

// LogParser turns a stream of internal-json lines into text and progress.
//
// Stateful because progress is reported against an activity id, and the id's
// TYPE is only stated when the activity starts — a `result` on its own says
// "activity 4402942773821442 is 3 of 47" without saying whether that is builds
// or downloads.
type LogParser struct {
	activityTypes map[int64]int
	progress      Progress
}

func NewLogParser() *LogParser {
	return &LogParser{activityTypes: map[int64]int{}}
}

// Progress returns the counters as they currently stand.
func (p *LogParser) Progress() Progress { return p.progress }

type rawLogLine struct {
	Action string `json:"action"`
	ID     int64  `json:"id"`
	Type   int    `json:"type"`
	Text   string `json:"text"`
	Level  int    `json:"level"`
	Msg    string `json:"msg"`

	// Fields is [done, expected, running, failed] for a progress result, and
	// [type, count] for a set-expected. Numbers arrive as JSON numbers.
	Fields []json.RawMessage `json:"fields"`

	// Populated on eval errors.
	File   *string `json:"file"`
	Line   *int    `json:"line"`
	Column *int    `json:"column"`
}

// Parse handles one line of output.
//
// Anything without the @nix prefix is passed through as text, because the
// wrapper's own output is worth keeping — it is where "building the system
// configuration..." and any sudo complaint come from.
func (p *LogParser) Parse(line string) LogEvent {
	if !strings.HasPrefix(line, nixLogPrefix) {
		return LogEvent{Text: line}
	}

	var raw rawLogLine
	if err := json.Unmarshal([]byte(line[len(nixLogPrefix):]), &raw); err != nil {
		// Malformed or a shape from a newer nix. Showing the raw line beats
		// swallowing it — a parser that silently drops what it cannot read is
		// how output goes missing with nothing to explain it.
		return LogEvent{Text: line}
	}

	switch raw.Action {
	case "msg":
		ev := LogEvent{Text: StripANSI(raw.Msg)}
		if raw.File != nil && raw.Line != nil {
			pos := Position{File: *raw.File, Line: *raw.Line}
			if raw.Column != nil {
				pos.Col = *raw.Column
			}
			ev.Position = &pos
		}
		return ev

	case "start":
		p.activityTypes[raw.ID] = raw.Type
		if raw.Type == actBuild && raw.Text != "" {
			p.progress.Current = StripANSI(raw.Text)
			p.progress.BuildsRunning++
			return LogEvent{ProgressChanged: true}
		}
		// Activity text at a low verbosity level is worth showing; the rest is
		// bookkeeping.
		if raw.Text != "" && raw.Level <= 3 {
			return LogEvent{Text: StripANSI(raw.Text)}
		}
		return LogEvent{}

	case "stop":
		if p.activityTypes[raw.ID] == actBuild && p.progress.BuildsRunning > 0 {
			p.progress.BuildsRunning--
			return LogEvent{ProgressChanged: true}
		}
		delete(p.activityTypes, raw.ID)
		return LogEvent{}

	case "result":
		return p.result(raw)
	}

	return LogEvent{}
}

func (p *LogParser) result(raw rawLogLine) LogEvent {
	activity := p.activityTypes[raw.ID]

	switch raw.Type {
	case resProgress:
		// [done, expected, running, failed]
		done, ok1 := intField(raw.Fields, 0)
		expected, ok2 := intField(raw.Fields, 1)
		running, _ := intField(raw.Fields, 2)
		failed, _ := intField(raw.Fields, 3)
		if !ok1 || !ok2 {
			return LogEvent{}
		}

		switch activity {
		case actBuilds:
			p.progress.BuildsDone = done
			p.progress.BuildsExpected = expected
			p.progress.BuildsRunning = running
			p.progress.BuildsFailed = failed
			return LogEvent{ProgressChanged: true}
		case actCopyPaths:
			p.progress.DownloadsDone = done
			p.progress.DownloadsExpected = expected
			return LogEvent{ProgressChanged: true}
		}
		return LogEvent{}

	case resSetExpected:
		// [type, count] — the type here is an activity type, saying how many of
		// that kind are coming.
		kind, ok1 := intField(raw.Fields, 0)
		count, ok2 := intField(raw.Fields, 1)
		if !ok1 || !ok2 {
			return LogEvent{}
		}
		switch kind {
		case actBuilds:
			p.progress.BuildsExpected = count
			return LogEvent{ProgressChanged: true}
		case actCopyPaths:
			p.progress.DownloadsExpected = count
			return LogEvent{ProgressChanged: true}
		}
		return LogEvent{}
	}

	return LogEvent{}
}

func intField(fields []json.RawMessage, i int) (int, bool) {
	if i >= len(fields) {
		return 0, false
	}
	var n int
	if err := json.Unmarshal(fields[i], &n); err != nil {
		return 0, false
	}
	return n, true
}

// ansiRe matches SGR and other CSI escapes. nix colours its messages even
// under internal-json — the `msg` payload arrives with [31;1m around
// "error:" — so text taken from there has to be cleaned before it is rendered
// by something that applies its own styling.
var ansiRe = regexp.MustCompile(`\x1b\[[0-9;?]*[a-zA-Z]`)

// StripANSI removes escape sequences from a string.
func StripANSI(s string) string { return ansiRe.ReplaceAllString(s, "") }
