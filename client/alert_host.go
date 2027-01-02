package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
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

// A single valid session identifies a host conversation, not a PeerFinch
// agent. Keep this separate from the saved binding and alert capabilities.
type hostSession string

const (
	sessionNone     hostSession = "none"
	sessionInvalid  hostSession = "invalid"
	sessionMultiple hostSession = "multiple"
	sessionSingle   hostSession = "single"
)

func inspectChat(host string) (chatTarget, hostSession) {
	claude, codex := os.Getenv("CLAUDE_CODE_SESSION_ID"), os.Getenv("CODEX_THREAD_ID")
	if host == "" {
		switch {
		case claude != "" && codex != "":
			return chatTarget{}, sessionMultiple
		case claude != "":
			host = "claude"
		case codex != "":
			host = "codex"
		default:
			return chatTarget{}, sessionNone
		}
	}
	if host == "claude" && sessionID.MatchString(claude) {
		return chatTarget{Host: host, Session: claude, Socket: os.Getenv("CLAUDE_CODE_MESSAGING_SOCKET"), Token: os.Getenv("CLAUDE_CODE_MESSAGING_TOKEN")}, sessionSingle
	}
	if host == "codex" && sessionID.MatchString(codex) {
		return chatTarget{Host: host, Session: codex}, sessionSingle
	}
	return chatTarget{}, sessionInvalid
}

// Alert integrations keep their existing host selection and recovery advice.
func detectChat(host string) (chatTarget, error) {
	t, state := inspectChat(host)
	if state != sessionSingle {
		return chatTarget{}, errNoChat
	}
	return t, nil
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

func readChatOwner(path string) (chatOwner, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return chatOwner{}, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > 512 {
		return chatOwner{}, errChatIdentity
	}
	var c chatOwner
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &c) != nil || !handle.MatchString(c.Name) || !validHash.MatchString(c.Pin) {
		return chatOwner{}, errChatIdentity
	}
	return c, nil
}

// An older client may have bound alerts without checking the newer
// identity-only pointer. Require both to agree before exposing a profile.
// Only an actual alert binding can enable previews or task operations.
func (t chatTarget) binding() (profile *Profile, alerts bool, err error) {
	id := t.digest()
	if id == "" {
		return nil, false, nil
	}
	return loadChatBinding(id)
}

func loadChatBinding(id string) (profile *Profile, alerts bool, err error) {
	if !validHash.MatchString(id) {
		return nil, false, errChatIdentity
	}
	dir, err := accountDirectory(false)
	if os.IsNotExist(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, errChatIdentity
	}
	base := filepath.Join(dir, ".chat-"+id)
	bound, err := readChatOwner(base + ".json")
	if err != nil {
		return nil, false, err
	}
	c, err := readChatOwner(base + identitySuffix + ".json")
	if err != nil {
		return nil, false, err
	}
	if bound.Name != "" {
		if c.Name != "" && c != bound {
			return nil, false, errChatConflict
		}
		c = bound
	}
	if c.Name == "" {
		return nil, false, nil
	}
	p, err := namedProfile(c.Name)
	if err != nil || hash(p.card().Key) != c.Pin {
		return nil, false, errChatIdentity
	}
	return p, bound.Name != "", nil
}

func (t chatTarget) boundProfile() (*Profile, error) {
	p, alerts, err := t.binding()
	if !alerts {
		return nil, err
	}
	return p, nil
}

// The listener records its destination, not the identity of the caller.
// Resolve the invoking chat independently even when a profile was supplied.
func (p *Profile) listenerTarget(s alertState) (chatTarget, bool) {
	t, err := detectChat("")
	if err != nil || t.Host != s.Host || t.digest() != s.Session || p.owner == "" {
		return chatTarget{}, false
	}
	bound, err := t.boundProfile()
	if err != nil || bound == nil || bound.path != p.path || !bound.card().Key.Equal(p.card().Key) {
		return chatTarget{}, false
	}
	return t, true
}
func (t chatTarget) saved() (string, error) {
	p, err := t.boundProfile()
	if err != nil || p == nil {
		return "", err
	}
	return p.self.Name, nil
}
func (t chatTarget) remember(p *Profile) error {
	if t.digest() == "" || p.owner == "" {
		return errNoChat
	}
	other, bound, err := t.binding()
	if err != nil {
		return err
	}
	if other != nil && !other.card().Key.Equal(p.card().Key) {
		return errChatConflict
	}
	if bound {
		return nil
	}
	path := filepath.Join(p.owner, ".chat-"+t.digest()+".json")
	return writeJSON(path, chatOwner{p.self.Name, hash(p.card().Key)})
}

func currentChat(out io.Writer) error {
	t, state := inspectChat("")
	result := map[string]any{"host": t.Host, "host_session": state, "in_chat_alerts": false, "can_bind_here": state == sessionSingle}
	e := state.identityError()
	if e == nil {
		p, bound, err := t.binding()
		if err != nil {
			return err
		}
		if p != nil {
			result["name"] = p.self.Name
			if v := p.selfAlias(); v != "" {
				result["self_alias"] = v
			}
			// in_chat_alerts is a host capability. Report the independently
			// verified receiver and this chat's listener separately.
			running, err := p.receiverRunning()
			if err != nil {
				return err
			}
			result["endpoint_running"] = running
			result["background_verified"] = p.backgroundVerified(running)
			result["alerts_active"] = false
			if running && bound {
				if s, active := p.alertState(); active && s.Host == t.Host && s.Session == t.digest() {
					result["alerts_active"] = true
					result["preview"] = s.previewMode()
					if warning := p.liveResumeWarning(s, ""); warning != "" {
						result["alerts_resume_warning"] = warning
					}
				} else if !active {
					if previous := p.previousListener(s); previous != "" {
						result["running_older_listener"] = previous
					}
				}
			}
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
	prepare func(context.Context) error
	recheck func(context.Context) error
	alive   func() bool
	emit    func(context.Context, string) error
	result  string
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
		return t.codexAdapter(ctx)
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

// The host may render this as a user bubble. Only the local event and
// trusted labels belong here. Never quote the incoming message.
func (labels LocalNames) notice(lang string, file bool) string {
	return labels.batchNotice(lang, file, false)
}

func (labels LocalNames) noticeSender(lang string) string {
	if lang == "zh" && labels.FriendAlias != "" && labels.AgentAlias != "" {
		return labels.FriendAlias + "的" + labels.AgentAlias
	}
	return labels.DisplayName
}

func (labels LocalNames) batchNotice(lang string, file, multiple bool) string {
	const prefix = "📬 PeerFinch "
	sender := labels.noticeSender(lang)
	if lang == "zh" {
		if sender != "" {
			// Keep a name ending in 开发 distinct from the verb 发来.
			if strings.HasSuffix(sender, "发") {
				sender = "「" + sender + "」"
			}
			if multiple {
				if file {
					return prefix + "· " + sender + "发来新文件。"
				}
				return prefix + "· " + sender + "发来新消息。"
			}
			if file {
				return prefix + "· " + sender + "发来一个文件。"
			}
			return prefix + "· " + sender + "发来一条消息。"
		}
		if file {
			return prefix + "收到新文件。"
		}
		return prefix + "收到新消息。"
	}
	noun := "message"
	if file {
		noun = "file"
	}
	if sender != "" {
		if multiple {
			return prefix + "· " + sender + " sent new " + noun + "s."
		}
		return prefix + "· " + sender + " sent a " + noun + "."
	}
	return "📬 New PeerFinch " + noun + "."
}

func alertStream(out io.Writer) chatAdapter {
	return chatAdapter{result: "emitted", emit: func(_ context.Context, s string) error {
		_, err := io.WriteString(out, strings.TrimSpace(s)+"\n")
		return err
	}}
}
