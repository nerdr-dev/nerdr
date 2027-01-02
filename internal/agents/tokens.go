package agents

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/nerdr-dev/nerdr/internal/usage"
)

// The tokens a conversation has used, from its log: Claude Code logs the
// usage of every answer, codex a token_count event after each. The other
// agents keep nothing nerdr can count, and say so.
//
// A log only grows, so each file is read once: what has been read of it,
// and what that came to, is kept, and a later look reads only the lines
// added since.

// Tokens are the tokens of a conversation, or of several. Input is the
// fresh input, CacheWrite what was written to the prompt cache and
// CacheRead what was read from it, each counted once.
type Tokens struct {
	Input      int64 `json:",omitempty"`
	CacheWrite int64 `json:",omitempty"`
	CacheRead  int64 `json:",omitempty"`
	Output     int64 `json:",omitempty"`
}

// Add is t and u together.
func (t Tokens) Add(u Tokens) Tokens {
	return Tokens{t.Input + u.Input, t.CacheWrite + u.CacheWrite, t.CacheRead + u.CacheRead, t.Output + u.Output}
}

// ErrNoTokens is the error of an agent whose logs say nothing of tokens.
var ErrNoTokens = errors.New("the agent keeps no token counts nerdr can read")

// SessionTokens are the tokens agent k's conversation sessionID has used
// so far.
func SessionTokens(k Kind, sessionID string) (Tokens, error) {
	switch k {
	case Claude:
		files := claudeTokenLogs(sessionID)
		if len(files) == 0 {
			return Tokens{}, errors.New("found no log of claude's conversation " + sessionID)
		}
		var t Tokens
		for _, f := range files {
			ft, err := fileTokens(f, claudeTokenLine)
			if err != nil {
				return Tokens{}, err
			}
			t = t.Add(ft)
		}
		return t, nil
	case Codex:
		path := CodexLog(sessionID)
		if path == "" {
			return Tokens{}, errors.New("found no log of codex's conversation " + sessionID)
		}
		return fileTokens(path, codexTokenLine)
	}
	return Tokens{}, ErrNoTokens
}

// CodexLimitsIn is the last of what codex's conversation sessionID said
// of the account's limits, and when, as read by SessionTokens; ok is false
// when it has said nothing of them.
func CodexLimitsIn(sessionID string) (r usage.Report, at time.Time, ok bool) {
	path := CodexLog(sessionID)
	tokenMu.Lock()
	defer tokenMu.Unlock()
	if tf := tokenFiles[path]; tf != nil && tf.limits != nil {
		return *tf.limits, tf.limitsAt, true
	}
	return usage.Report{}, time.Time{}, false
}

// claudeTokenLogs are the logs of claude's conversation sessionID: its
// own, and those of the subagents it ran, which newer versions keep in a
// folder beside it.
func claudeTokenLogs(sessionID string) []string {
	files := claudeLogsIn(Claude, sessionID, "")
	if len(files) == 0 {
		return nil
	}
	sub, _ := filepath.Glob(filepath.Join(strings.TrimSuffix(files[0], ".jsonl"), "subagents", "*.jsonl"))
	return append(files[:1], sub...)
}

// tokenFile is what has been read of one log.
type tokenFile struct {
	off    int64
	tokens Tokens
	// seen are the ids of the answers counted: claude logs each block of
	// an answer as an entry of its own, each with the answer's usage.
	seen map[string]bool
	// total is codex's last running total, to skip a token_count that
	// repeats it; limits the account's limits it last gave, at limitsAt.
	total    int64
	limits   *usage.Report
	limitsAt time.Time
	// model is the model the log last named, and names what copilot calls
	// its models, by id; see SessionModel.
	model string
	names map[string]string
}

var (
	tokenMu    sync.Mutex
	tokenFiles = map[string]*tokenFile{}
)

// fileTokens reads the lines added to the log at path since the last look,
// with line, and says what the whole log comes to.
func fileTokens(path string, line func(*tokenFile, []byte)) (Tokens, error) {
	tokenMu.Lock()
	defer tokenMu.Unlock()
	f, err := os.Open(path)
	if err != nil {
		return Tokens{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return Tokens{}, err
	}
	tf := tokenFiles[path]
	if tf == nil || st.Size() < tf.off {
		// New, or written afresh: read from the start.
		tf = &tokenFile{seen: map[string]bool{}}
		tokenFiles[path] = tf
	}
	if st.Size() == tf.off {
		return tf.tokens, nil
	}
	if _, err := f.Seek(tf.off, io.SeekStart); err != nil {
		return Tokens{}, err
	}
	r := bufio.NewReaderSize(f, 1<<20)
	for {
		b, err := r.ReadSlice('\n')
		n := int64(len(b))
		if err == bufio.ErrBufferFull {
			// A line longer than the buffer: read the rest, and keep it
			// whole only up to maxLine.
			long := append([]byte(nil), b...)
			for err == bufio.ErrBufferFull {
				b, err = r.ReadSlice('\n')
				n += int64(len(b))
				if len(long) <= maxLine {
					long = append(long, b...)
				}
			}
			b = long
			if len(long) > maxLine {
				b = nil
			}
		}
		if err != nil {
			// The last line is not written to its end yet: left for the
			// next look.
			if err == io.EOF {
				return tf.tokens, nil
			}
			return tf.tokens, err
		}
		tf.off += n
		if b != nil {
			line(tf, b)
		}
	}
}

// claudeTokenLine counts one entry of a claude log.
func claudeTokenLine(tf *tokenFile, b []byte) {
	if !strings.Contains(string(b), `"usage"`) {
		return
	}
	var e struct {
		Type      string `json:"type"`
		RequestID string `json:"requestId"`
		Message   struct {
			ID    string `json:"id"`
			Usage *struct {
				Input      int64 `json:"input_tokens"`
				CacheWrite int64 `json:"cache_creation_input_tokens"`
				CacheRead  int64 `json:"cache_read_input_tokens"`
				Output     int64 `json:"output_tokens"`
			} `json:"usage"`
		} `json:"message"`
	}
	if json.Unmarshal(b, &e) != nil || e.Type != "assistant" || e.Message.Usage == nil {
		return
	}
	if key := e.Message.ID + "\x00" + e.RequestID; key != "\x00" {
		if tf.seen[key] {
			return
		}
		tf.seen[key] = true
	}
	u := e.Message.Usage
	tf.tokens = tf.tokens.Add(Tokens{Input: u.Input, CacheWrite: u.CacheWrite, CacheRead: u.CacheRead, Output: u.Output})
}

// codexTokenLine counts one line of a codex rollout: the tokens of each
// answer, from token_count events, the account's limits they carry, and the
// model.
func codexTokenLine(tf *tokenFile, b []byte) {
	codexModelLine(tf, b)
	if !strings.Contains(string(b), `"token_count"`) {
		return
	}
	var e struct {
		Timestamp time.Time `json:"timestamp"`
		Type      string    `json:"type"`
		Payload   struct {
			Type string `json:"type"`
			Info *struct {
				Total codexUsed `json:"total_token_usage"`
				Last  codexUsed `json:"last_token_usage"`
			} `json:"info"`
		} `json:"payload"`
	}
	if json.Unmarshal(b, &e) != nil || e.Type != "event_msg" || e.Payload.Type != "token_count" {
		return
	}
	if r, ok := usage.CodexLimits(b); ok {
		tf.limits, tf.limitsAt = &r, e.Timestamp
	}
	i := e.Payload.Info
	// Codex says the same again when only its rate limits changed.
	if i == nil || i.Total.Total == tf.total {
		return
	}
	tf.total = i.Total.Total
	u := i.Last
	tf.tokens = tf.tokens.Add(Tokens{
		Input:      max(u.Input-u.Cached-u.CacheWrite, 0),
		CacheWrite: u.CacheWrite,
		CacheRead:  u.Cached,
		Output:     u.Output,
	})
}

// codexUsed is the tokens of a codex answer, or of all of them: input
// counts the cached input too.
type codexUsed struct {
	Input      int64 `json:"input_tokens"`
	Cached     int64 `json:"cached_input_tokens"`
	CacheWrite int64 `json:"cache_write_input_tokens"`
	Output     int64 `json:"output_tokens"`
	Total      int64 `json:"total_tokens"`
}
