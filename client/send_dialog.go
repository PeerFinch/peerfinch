package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

var errSendDialog = errors.New("a protected local desktop is required to review this send")

// Only Body contains user data. Nothing from the message goes in a title,
// button, executable name, command line or environment variable.
type sendWindow struct {
	Title, Check, Leave, Approve, Body string
}

// These are guards against opening a window in the wrong session, not
// authentication of an OS user. Never fall back to a terminal or stdin.
func showSendDialog(ctx context.Context, snapshot sendDialog) (bool, error) {
	for _, key := range []string{"SSH_CONNECTION", "SSH_CLIENT", "SSH_TTY", "WSL_INTEROP", "WSL_DISTRO_NAME"} {
		if os.Getenv(key) != "" {
			return false, errSendDialog
		}
	}
	until := time.UnixMilli(snapshot.Expires)
	deadline := time.Now().Add(2 * time.Minute)
	if until.Before(deadline) {
		deadline = until
	}
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return false, err
	}
	window, err := makeSendWindow(snapshot)
	if err != nil {
		return false, err
	}
	approved, err := nativeSendDialog(ctx, window)
	if stopped := ctx.Err(); stopped != nil {
		return false, stopped
	}
	if !time.Now().Before(deadline) {
		return false, context.DeadlineExceeded
	}
	return approved && err == nil, err
}

func makeSendWindow(s sendDialog) (sendWindow, error) {
	if s.Lang != "en" && s.Lang != "zh" || !handle.MatchString(s.Self) || !handle.MatchString(s.Peer) || s.Self == s.Peer ||
		!validID.MatchString(s.ID) || s.ReplyTo != "" && (!validID.MatchString(s.ReplyTo) || s.ReplyTo == s.ID) ||
		len(s.Fingerprint) != 24 || strings.Trim(s.Fingerprint, "0123456789abcdef") != "" ||
		s.Expires <= 0 || len(s.Text) > MaxText || !utf8.ValidString(s.Text) ||
		s.Filename == "" && (s.Size != 0 || s.SHA256 != "" || strings.TrimSpace(s.Text) == "") ||
		s.Filename != "" && (!safeName(s.Filename) || s.Size < 0 || !validHash.MatchString(s.SHA256)) {
		return sendWindow{}, errSendDialog
	}

	t := func(en, zh string) string {
		if s.Lang == "zh" {
			return zh
		}
		return en
	}
	none := t("none", "无")
	reply := s.ReplyTo
	if reply == "" {
		reply = none
	}
	var b strings.Builder
	row := func(label, value string) {
		b.WriteString(label + "    " + value + "\n")
	}
	join := "    "
	if len(s.Self)+len(s.Peer) > 40 {
		join = "\n"
	}
	row(t("From", "发件人"), "@"+s.Self+join+t("To", "收件人")+"    @"+s.Peer)
	row(t("Recipient fingerprint", "收件人指纹"), s.Fingerprint)
	row(t("Outgoing ID", "发送消息 ID"), s.ID)
	row(t("Reply to ID", "回复的消息 ID"), reply)
	row(t("Hold expires", "待确认截止时间"), time.UnixMilli(s.Expires).UTC().Format("2006-01-02 15:04:05.000 UTC"))

	b.WriteString(t("\nRead quoted rows together. \\n marks a line break.\nScroll to the end. Leave pending if anything is unclear.\n\n",
		"\n请按顺序连读引号内的内容。\\n 表示换行。\n请滚动到末尾。如有疑问，请暂不处理。\n\n"))
	if s.Text == "" {
		row(t("Message", "正文"), none)
	} else {
		row(t("Message", "正文"), fmt.Sprintf(t("%d bytes", "%d 字节"), len(s.Text)))
		writeSendQuoted(&b, s.Text)
	}
	if s.Filename == "" {
		row(t("Attachment", "附件"), none)
	} else {
		row(t("Attachment", "附件"), fmt.Sprintf(t("%d bytes", "%d 字节"), s.Size))
		writeSendQuoted(&b, s.Filename)
		b.WriteString("SHA-256\n" + s.SHA256 + "\n")
	}
	b.WriteString(t("\nEnd of review    To @", "\n核对结束    收件人 @") + s.Peer)
	return sendWindow{
		Title:   t("PeerFinch · Review one send", "PeerFinch · 核对一条待发消息"),
		Check:   t("I checked the recipient and read to “End of review”.", "我已核对收件人并读到「核对结束」。"),
		Leave:   t("Leave pending", "暂不处理"),
		Approve: t("Approve once", "仅批准本次"),
		Body:    b.String(),
	}, nil
}

// Plain, independently quoted rows keep even long unbroken strings within
// reach on word-wrapping desktops. Only printable ASCII, common Chinese
// ideographs and punctuation pass through. Show controls, bidi overrides,
// invisible characters, combining marks, etc. as reversible escapes.
// Unquoting each row and concatenating reproduces the original UTF-8 bytes.
func writeSendQuoted(b *strings.Builder, text string) {
	const width = 52
	column := 0
	for _, r := range text {
		var part string
		n := 1
		switch {
		case r == '"' || r == '\\':
			part, n = "\\"+string(r), 2
		case ' ' <= r && r <= '~':
			part = string(r)
		case 0x4e00 <= r && r <= 0x9fff || strings.ContainsRune("，。！？、：；“”‘’（）《》【】…—", r):
			part, n = string(r), 2
		default:
			q := strconv.QuoteRuneToASCII(r)
			part = q[1 : len(q)-1]
			n = len(part)
		}
		if column+n > width {
			b.WriteString("\"\n")
			column = 0
		}
		if column == 0 {
			b.WriteString("  \"")
		}
		b.WriteString(part)
		column += n
	}
	if column > 0 {
		b.WriteString("\"\n")
	}
}
