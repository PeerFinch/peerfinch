package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Only the tool environment of the invoking chat can supply these values.
// Never discover sessions by enumerating history, processes or socket folders.
// This struct is passed to our own child through stdin only. It isn't a setting.
type chatTarget struct {
	Host    string
	Session string
	Socket  string
	Token   string
}

var errNoChat = errors.New("no unambiguous local chat target here. Use the host's native monitor with alerts stream, or a background job with alerts next")
var errNoHost = errors.New("the current host has no usable local alert interface")
var errQueue = errors.New("this Codex installation does not expose queue --thread --message")

func detectChat(host string) (chatTarget, error) {
	claude, codex := os.Getenv("CLAUDE_CODE_SESSION_ID"), os.Getenv("CODEX_THREAD_ID")
	if host == "" {
		switch {
		case claude != "" && codex == "":
			host = "claude"
		case codex != "" && claude == "":
			host = "codex"
		default:
			return chatTarget{}, errNoChat
		}
	}
	if host == "claude" && sessionID.MatchString(claude) {
		return chatTarget{Host: host, Session: claude, Socket: os.Getenv("CLAUDE_CODE_MESSAGING_SOCKET"), Token: os.Getenv("CLAUDE_CODE_MESSAGING_TOKEN")}, nil
	}
	if host == "codex" && sessionID.MatchString(codex) {
		return chatTarget{Host: host, Session: codex}, nil
	}
	return chatTarget{}, errNoChat
}

func (t chatTarget) digest() string {
	if !sessionID.MatchString(t.Session) {
		return ""
	}
	return hash([]byte(t.Host + "\x00" + t.Session))
}

// A private, non-secret pointer lets a resumed conversation find its own
// handle. A new conversation never inherits the last agent on this computer.
type chatOwner struct {
	Name string `json:"name"`
	Pin  string `json:"pin"`
}

func (t chatTarget) saved() (string, error) {
	if t.digest() == "" {
		return "", nil
	}
	dir, err := accountDirectory(false)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var c chatOwner
	err = readJSON(filepath.Join(dir, ".chat-"+t.digest()+".json"), &c)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil || !handle.MatchString(c.Name) {
		return "", errMembership
	}
	p, err := namedProfile(c.Name)
	if err != nil || hash(p.card().Key) != c.Pin {
		return "", errMembership
	}
	return c.Name, nil
}
func (t chatTarget) remember(p *Profile) error {
	if t.digest() == "" || p.owner == "" {
		return errNoChat
	}
	path := filepath.Join(p.owner, ".chat-"+t.digest()+".json")
	if name, err := t.saved(); err != nil {
		return err
	} else if name != "" {
		if name == p.self.Name {
			return nil
		}
		return errors.New("this chat is already linked to a different agent")
	}
	return writeJSON(path, chatOwner{p.self.Name, hash(p.card().Key)})
}

func currentChat(out io.Writer) error {
	t, e := detectChat("")
	result := map[string]any{"host": t.Host, "in_chat_alerts": false}
	if e == nil {
		name, err := t.saved()
		if err != nil {
			return err
		}
		if name != "" {
			result["name"] = name
		}
		_, e = t.adapter(context.Background())
	}
	if e != nil {
		result["reason"] = e.Error()
	} else {
		result["in_chat_alerts"] = true
	}
	return json.NewEncoder(out).Encode(result)
}

type chatAdapter struct {
	alive  func() bool
	emit   func(context.Context, string) error
	result string
}

func alertEnv(host string) []string {
	keys := []string{"HOME", "USER", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "PATH", "SYSTEMROOT", "WINDIR", "TMP", "TEMP", "TMPDIR", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR", "LANG", "PEERFINCH_ACCOUNT_ORIGIN"}
	if host == "codex" {
		keys = append(keys, "CODEX_HOME", "CODEX_SQLITE_HOME")
	}
	env := []string{}
	for _, k := range keys {
		if value, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+value)
		}
	}
	return env
}

func (t chatTarget) adapter(ctx context.Context) (chatAdapter, error) {
	if t.digest() == "" {
		return chatAdapter{}, errNoChat
	}
	switch t.Host {
	case "claude":
		if len(t.Token) > 4096 || len(t.Socket) > 1024 {
			return chatAdapter{}, errNoHost
		}
		return claudeAdapter(t)
	case "codex":
		binary, err := codexBinary()
		if err != nil {
			return chatAdapter{}, errQueue
		}
		command := func(ctx context.Context, args ...string) *exec.Cmd {
			c := exec.CommandContext(ctx, binary, args...)
			c.Dir = os.TempDir()
			c.Env = alertEnv("codex")
			hideAlertWindow(c)
			return c
		}
		probe, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		help, err := command(probe, "queue", "--help").Output()
		if err != nil || !bytes.Contains(help, []byte("--thread")) || !bytes.Contains(help, []byte("--message")) {
			return chatAdapter{}, errQueue
		}
		return chatAdapter{result: "queued", emit: func(ctx context.Context, s string) error {
			// Never spawn a new agent or resume a closed thread. The target is a
			// UUID, not a title. No message data or arbitrary commands go here.
			return command(ctx, "queue", "--thread", t.Session, "--message", s).Run()
		}}, nil
	}
	return chatAdapter{}, errNoHost
}

// Claude Code's local session inbox is controlled by the host's inbound
// settings. Authentication is specific to this session and is never logged.
func (t chatTarget) postClaude(w io.Writer, notice string) error {
	enc := json.NewEncoder(w)
	if t.Token != "" {
		if err := enc.Encode(map[string]string{"type": "auth", "token": t.Token}); err != nil {
			return err
		}
	}
	return enc.Encode(map[string]any{"type": "user", "message": map[string]string{"role": "user", "content": notice}})
}

// The *only* channel from a delivered envelope to a model turn is one bit:
// whether an attachment exists. Never interpolate a sender, file, text or ID.
// Both queue and local socket input may be presented in the user's role.
func alertText(lang string, file bool) string {
	if lang == "zh" {
		noun := "新消息"
		if file {
			noun = "新文件"
		}
		return "📬 PeerFinch 收到" + noun + "。这是自动提醒。只向我显示前一句，不要读取内容、打开附件或发送回复。"
	}
	noun := "message"
	if file {
		noun = "file"
	}
	return "📬 New PeerFinch " + noun + ". Automatic notice. Show just the first sentence here. Do not read content, open files or reply."
}

func alertStream(out io.Writer) chatAdapter {
	return chatAdapter{result: "emitted", emit: func(_ context.Context, s string) error {
		_, err := io.WriteString(out, strings.TrimSpace(s)+"\n")
		return err
	}}
}
