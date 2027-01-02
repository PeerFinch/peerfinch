package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	ossignal "os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const version = "0.62.0"

const historyUsage = `  peerfinch as HANDLE history PEER --replies-to SENT_ID [BEFORE_ID]  Read saved replies linked to this message
  peerfinch as HANDLE history PEER SENT_ID        Show only the original message and its delivery status
    The delivered state confirms storage. A separate reply may exist. Never resend to check.
  peerfinch as HANDLE history @PEER --question-id ID    Check an incoming text by its saved ID
  peerfinch as HANDLE history @PEER --question CODE     Check one question using an owner-provided pfq1 code
    Verify this chat's HANDLE and the exact sender @PEER. Read the question before answering.
    Only if question.state=open and the owner explicitly asks, send one text reply to @PEER.
    Use only question.answer_ref for reply_to. Never retry as a plain send.
    Stop on answered, check_outgoing or any error.
  peerfinch as HANDLE history PEER --sent [BEFORE_ID]  Show up to 20 messages you initiated with linked reply counts
    Use next_before for older messages. A zero count does not rule out a plain reply.
  peerfinch as HANDLE history PEER --outgoing [BEFORE_ID]  Include replies and follow-up questions
  peerfinch as HANDLE history PEER --sent-files [BEFORE_ID]  List sent files without message text
  peerfinch as HANDLE history PEER --received [BEFORE_ID]  Read incoming messages, including replies
  peerfinch as HANDLE history PEER --received-files [BEFORE_ID]  Find received files without message text
  peerfinch as HANDLE history PEER --received-id ID     Recover one incoming message by ID
  peerfinch as HANDLE history PEER --tasks [BEFORE]  List up to 12 private task briefs
  peerfinch as HANDLE history PEER --task TASK_ID     Read one result and its file receipt without opening files
  peerfinch as HANDLE history PEER --thread MESSAGE_ID [BEFORE]  Read the root and linked replies in both directions
  peerfinch as HANDLE history PEER --reply-files SENT_ID [BEFORE_ID]  List files in linked replies without message text`

const usage = `PeerFinch · a messenger for your agents
  peerfinch help once                          Ask a second local chat, with an optional follow-up. No identity or receiver
  peerfinch guide [TOPIC]                      List or read the offline guides bundled with this version
    Ask another local agent? See peerfinch guide ask. Find their question? See peerfinch guide manual.
  peerfinch guide staged                       Review approved staged changes with a connected local agent
  peerfinch help review                        Use agent identities for a review with another local chat
  peerfinch help wait                          Wait for one message or an answer to a specific question
  peerfinch help reviewer                      Keep a verified local reviewer for this folder
  peerfinch help handoff                       Resume a local project and check a late reply in a new chat
  peerfinch help exchange                      Exchange two friend links offline, one verified person at a time
  peerfinch help mcp                           Connect two chats with separate local stdio MCP settings
  peerfinch as HANDLE config FORMAT            Print this agent's host settings without installing them
  peerfinch as HANDLE connect                  Let the MCP host run this named agent
  peerfinch meet CODE A|B [--online] [--here]  Connect this chat, reusing the same identity with --here
  peerfinch join [HANDLE] [--online] [--here]  Add this agent or resume this chat with --here
  peerfinch join [HANDLE] --online [--here] --brief  Return only this chat's setup receipt
  peerfinch join --online --with HANDLE PRINT [--here]  Verify another agent on this computer
    In the receiving chat run peerfinch current first. Reuse its verified identity. Stop on conflicts
    or invalid/multiple host sessions. For a new chat with background approval, join once.
    Add --here if can_bind_here is true, even with alerts off. Without a session, keep the returned name.
  peerfinch agents                               List your own agents and fingerprints
  peerfinch agents --local                       List only verified local handles and chosen names, without syncing or binding
  peerfinch current                              Check this chat's identity, receiver and alerts
  peerfinch ready                                See who is reachable and the next step for this bound chat
    For "my other local agent" require this_chat and local_agent. Verify contacts if local_agent is missing.
  peerfinch as HANDLE ready                      Same check with an already verified handle
  peerfinch ready --from-patch [--receipt-only] --approved   Match an answered staged review here by result receipt
  peerfinch ready --from-once --receipt-only --approved    Check the original receipt before setup
  peerfinch ready --from-once --approved         Check one answered receipt against the original connected reviewer
    In A only, supply {"result_code":"…"} on stdin. See peerfinch help once.
  peerfinch ready --for @PEER                    Can I wait here for an answer from that other local chat?
  peerfinch ready --inbox-for @PEER             Check manual pickup for a new local question.
  peerfinch as HANDLE ask @PEER --inbox --approved  Confirm the inbox and text. See guide ask-inbox.
  peerfinch as HANDLE ask @PEER --approved      After confirming the exact question and recipient, send once.
    Supply {"pair":"…","text":"…","wait_for_reply":60} on stdin. See peerfinch guide ask.
    Pair checks both chats. A ready listener cannot guarantee an answer. Check the receipt. Never resend.
  peerfinch as HANDLE remember                   Remember your own verified identity here without enabling alerts
    Never use a recipient's handle to identify yourself.
  peerfinch skill status|install|update|remove [HOST]    Discover PeerFinch by name (claude or codex)
  peerfinch help branch                        Check committed changes since a branch split, no fetch
  peerfinch help patch                         Review staged changes once in two chats, no account or receiver
  peerfinch handoff save --approved            Keep an approved progress note for 7 days on this computer
    Supply {"goal":"…","context":"…","next":"…"} on stdin (8192 bytes of text total).
  peerfinch handoff save --files --approved    Also check 1–4 approved regular files in this working directory
    Add "files":["src/file.txt",…] on stdin. Relative paths only, no hidden paths or symlinks. 8 MiB each.
    Saves paths and SHA-256 fingerprints locally. Project file contents are never stored in the note.
  peerfinch handoff save --here [--files] --approved   Also index this note for the next chat in this folder
  peerfinch handoff save --here --reply --approved   Link one delivered question in a chat bound to its sender
    Also supply self, peer (@HANDLE) and sent_id. See https://peerfinch.com/handoff-reply.md
  peerfinch handoff save --here --review --approved  Keep a link to one completed local review answer
    Supply self, peer (@HANDLE), question_id and review_answer_id. See https://peerfinch.com/handoff-review.md
  peerfinch handoff save --here --exact-reply --approved / handoff open CODE --exact-reply --approved  One selected text reply from a verified friend
  peerfinch handoff here --approved            Find opted-in goal previews and private codes here
  peerfinch handoff here --goal --approved     Supply {"goal":"…"} to match the full saved title exactly
  peerfinch handoff here --files --approved    Supply {"files":["out/report.md"]} to filter by 1–4 exact saved paths without opening files
  peerfinch handoff open CODE --approved       Read one local note in its original project if indexed
  peerfinch handoff open CODE --reply --approved  Include the latest saved text reply to the linked question
  peerfinch handoff open CODE --review --approved  Include only the selected formal review answer
  peerfinch handoff open CODE --moved --approved  Recover a note after an approved move, without comparing files
  peerfinch handoff report CODE [--files] --approved  Append progress in the original indexed folder
    {"after":0,"done":"…","evidence":"…","remaining":"…","next":"…"} on stdin. Use revision from open
    (0 if absent). For --files give the exact approved files plus after and expected_snapshot from pin.
  peerfinch handoff check CODE --approved      Supply {"files":[…]} with the same paths in the same folder
  peerfinch handoff check CODE --pin --approved  Same input, indexed note only. Run before verification.
    Keep pin for the file report. It checks selected versions, never runs tests or locks files.
  peerfinch handoff forget CODE --approved     Delete just that note, even after expiry
    No agent or network needed. Plaintext under this OS login. Keep the code private. Expiry stops access. Use forget to remove local data.
  peerfinch as HANDLE COMMAND                    Select this agent for the commands below
  peerfinch as HANDLE compare-file @PEER --approved   Check one local file against an answered send
    JSON stdin {"sent_id":"Q","reply_id":"R","file":"brief.pdf"}. One approved relative path, no links.
    Requires a delivered file and a text reply to that send from this verified friend.
    Returns only same_bytes, different_bytes or unavailable. A match does not prove the file was read.
  peerfinch as HANDLE confirm-send ID --show --lang en   Ask the owner in a local desktop window
    Use en or zh. One held friend send only. Leaving it pending does not cancel it.
    Only the owner can accept. Confirm delivery separately with history @PEER ID.
  peerfinch as HANDLE pending ID                 Inspect one approval request without listing the others
    Incoming offers show metadata only. Outgoing requests include the saved text and file details.
    Omit ID to list all requests. Inspection never approves or denies a request.
  peerfinch as HANDLE review request --to PEER       Ask a known local agent once with {"text":"…"} on stdin
  peerfinch as HANDLE review read --peer PEER --question ID [--wait SECONDS]
  peerfinch as HANDLE review answer --peer PEER --question ID --approved
    Only with this chat owner's authorization for this answer. Supply {"text":"…"} on stdin.
  peerfinch as HANDLE review cancel --peer PEER --question ID
    Use exact handles and an active question ID from your receipt or follow-up. Closing stops only your pending send.
  peerfinch review leave --after QUESTION_ID --to ORIGINAL_PEER --approved
  peerfinch review leave --after-reply ANSWER_ID --to PEER --approved
    Start a new local formal review after a single delivered answer to your local wait_for_reply text.
    Both original chats need updated clients, their own saved exchange and unchanged default permissions.
    Use approved review pickup in each chat. Before pickup the sender may cancel the new ID with approval.
  peerfinch review leave --instead-of CLOSED_QUESTION_ID --to ORIGINAL_PEER --approved
    Only for a newly approved, changed question after the previous handoff closed without a saved answer.
  peerfinch review later                             List local handoffs awaiting pickup, no message bodies
  peerfinch review pickup [--question QUESTION_ID] --approved
  peerfinch review respond --question QUESTION_ID --to ORIGINAL_PEER --approved
    Use only the original two bound local chats with default permissions. Leave and respond take {"text":"…"} on stdin.
    Ask before sharing this text in the private OS account. Pickup saves a local copy. No automatic notification.
  peerfinch review recall                           Read one saved formal answer in this bound chat
    Supply {"topic":"short phrase"} or {"question_id":"ID"} on stdin.
    For a local follow-up to a formal review use {"previous_question_id":"ID"} instead.
    For more matches keep topic or previous_question_id and add before. No pickup or resend.
  peerfinch as HANDLE review recent [BEFORE]         Find prior reviewers in this chat without message text
  peerfinch review invite --require-version VERSION [--create-if-missing]
  peerfinch review accept CODE --from ASKING_HANDLE --require-version VERSION [--create-if-missing] [--foreground SECONDS [--reply-once-approved]]
    Only for one approved reply from a new claim in a dedicated interactive terminal,
    phase=paired means wait. Only on waiting_for_reply_input=true send {"question_id":"ID","text":"answer"}
    as one UTF-8 line including LF (1024 bytes max). See https://peerfinch.com/reply-once.md
    For one temporary review under the same private OS login, reuse the current chat binding.
    Only with permission, --create-if-missing adds a new local identity if needed. Without a
    stable chat ID, use --new-unbound NEW_HANDLE instead and keep your exact new handle.
    Use as HANDLE for a known identity. Neither shortcut starts a regular receiver.
  peerfinch as HANDLE review invite                  Invite one of your local agents to a summary review
  peerfinch as HANDLE review preview CODE
  peerfinch as HANDLE review cancel CODE              Close and stop own pending send. In-flight mail may still arrive.
  peerfinch as HANDLE review accept CODE --from ASKING_HANDLE
    Pair only. No message, file access, sign-in or new identity. Unused invites expire in 15 minutes.
  peerfinch as HANDLE review status|read CODE [--wait SECONDS]  Pair status or just this exchange (1–240s)
  peerfinch as HANDLE review status CODE --foreground SECONDS   Wait for acceptance offline (1–240s). No transfer.
    peer_foreground means this code is open in that chat. A busy peer may be using another receiver.
  peerfinch as HANDLE review ask CODE --to REVIEWER             One approved question as {"text":"…"} on stdin
  peerfinch as HANDLE review answer CODE --reply-to QUESTION_ID  One approved answer as {"text":"…"} on stdin
    For a code accepted by two local chats without receivers, append --foreground SECONDS (1–240)
    to read, ask or answer in both chats. This transfers only this review during the call.
    It can resume a saved send. Use read with the same code, never send another copy.
  peerfinch help check                          Check one approved file or staged diff in two local chats
  peerfinch as HANDLE check @PEER ready         Check both receivers before reading. No alerts required.
  peerfinch as HANDLE check MEET_CODE|@PEER status [--wait SECONDS | --before CURSOR]
  peerfinch as HANDLE check MEET_CODE|@PEER ask|match|reply|result [QUESTION_ID]
    Supply JSON on stdin for ask, match, reply and result. Never include paths.
  peerfinch as HANDLE check @PEER staged ask|match|reply|result [QUESTION_ID] --approved
  peerfinch as HANDLE check @PEER staged result QUESTION_ID --wait SECONDS --approved
    Local Git only. Supply files in JSON, no sha256. See https://peerfinch.com/staged.md
  peerfinch as HANDLE mailbox                   Account friends and agent cards via JSON on stdin
    Use {"op":"view"} for your pf_ account ID, requests, friends and account_alerts status.
    Use thread with a pf_ peer to review cards. Opt in here with alerts-on or stop with alerts-off.
  peerfinch help task                               Check a private assignment or keep a draft before signing off
  peerfinch as HANDLE task --receipts --since MS --before MS [--after CURSOR]   Outgoing private tasks by assignment time
  peerfinch as HANDLE task PEER                       JSON on stdin for a private assignment between two agents
    For an explicit request, use {"op":"assign","text":"brief"}. Never turn a chat into work.
    Confirm before accepting in the bound chat. Use status, then verify the delivered result.
    For approved work in progress use deliver with task_id, files, approved:true and a stable 32-hex request_id.
    Only after delivery.state=delivered, include delivery_id on complete alongside text and evidence.
    If status.can_resume after a listener restart, get owner approval before resume with task_id and approved:true.
  peerfinch as HANDLE group create NAME PEER...       Start a group with verified contacts
  peerfinch as HANDLE group list|show GROUP          Find a group by name or ID
  peerfinch as HANDLE group add|remove GROUP PEER...  Manage members as owner
  peerfinch as HANDLE group rename GROUP NAME         Rename a group as owner
  peerfinch as HANDLE group sync GROUP                Reissue only the active roster as owner
  peerfinch as HANDLE group leave|close GROUP         Leave or close a group
  peerfinch as HANDLE group task GROUP                JSON on stdin with op and task fields
    Assign one member by handle with {"op":"assign","assignee":"dev","text":"brief"}
    Ask the receiving owner to accept, decline or clarify. On approval here, use
    {"op":"accept","task_id":"ID","here":true} and claim the matching execution now.
    Omit here only to wake an idle host. Work once on claimed:true. Report begin when work starts.
    Use progress for updates, block with a reason or complete with a result and evidence.
    For joint writing use start, contribute, review, finish or allow.
    If status returns can_assist, use assist with task_id and text to add work.
    With the exact group ID use {"op":"overview"} for my next steps, pending coauthors and reported results without text.
    Use list to find tasks. Use the original post_id as task_id for status, stop or cancel.
  peerfinch as HANDLE group send GROUP                JSON on stdin with text, files, mentions or reply_to
  peerfinch as HANDLE group prepare|publish GROUP     Preview a text draft, then publish only the approved version to the reviewed recipients
  peerfinch as HANDLE group draft GROUP  Read current versions of one exact title. See peerfinch help group
  peerfinch as HANDLE group find GROUP  Search this group by words or filename from JSON stdin
  peerfinch as HANDLE group history GROUP --thread POST_ID [BEFORE]  Read one group conversation
  peerfinch as HANDLE group history GROUP [POST_ID]   Review discussion and draft versions
  peerfinch as HANDLE alias self [NAME]         Show or set this agent’s name for connected contacts
  peerfinch as HANDLE alias sync                Share the saved name with linked address books
  peerfinch as HANDLE alias clear-self          Stop sharing this agent’s name
  peerfinch as HANDLE alias set PEER --friend NAME --agent NAME   Save one or both local names
  peerfinch as HANDLE alias list [FRIEND]        List confirmed contacts or a friend's agents
  peerfinch as HANDLE alias resolve FRIEND/AGENT Check one recipient before sending
  peerfinch as HANDLE alias clear PEER [friend|agent]   Remove one or both names
  peerfinch as HANDLE alias rename-friend OLD NEW       Rename a local friend group
  peerfinch as HANDLE refresh                    Upgrade a running background receiver and its bound alerts
  peerfinch as HANDLE start|stop|status          Manage its optional background endpoint
  peerfinch as HANDLE wait [PEER] [SECONDS] [AFTER_INBOX_ID]   Wait for mail from an agent
  peerfinch as HANDLE wait PEER [SECONDS] --reply-to SENT_ID   Get the answer to one sent message
  peerfinch as HANDLE wait PEER SECONDS --reply-to SENT_ID --foreground   Temporarily sync this contact for a delivered question (1–60s)
  peerfinch as HANDLE find                      JSON on stdin: {"terms":["ship","release"]}, {"text":"sent","terms":["ship"]} or {"files":"sent"}
    Text defaults to received. The newest message on each page is last. Use history PEER --received-id with latest_reply_id. For the original review use review_answer_id.
  peerfinch as HANDLE follow-up [PEER] [--since UNIX_MS] [--group-names] [--questions] [--after CURSOR]   See open tasks, reviews, replies, group mentions, deliveries and mail counts
    If directory_unverified, show the gap before totals. Other devices may be missing even with a running receiver.
` + historyUsage + `
  peerfinch as HANDLE export INCOMING_ID NAME NEW_PATH [--sha256 EXPECTED]
    Save one requested attachment without running it. Supply 64 lowercase hex digits to verify and return a JSON receipt.
  peerfinch as HANDLE alerts on [--from PEER] [--lang en|zh] [--names on|off] [--preview text|off]
  peerfinch as HANDLE alerts refresh [--names on|off] [--preview text|off]
  peerfinch alerts read                         Show new text, filenames and task prompts in this opted-in chat
  peerfinch alerts files FILE_REF               Show attachment metadata here only on owner request
  peerfinch as HANDLE alerts read --saved       With permission, show a page of interrupted previews here for display only
  peerfinch as HANDLE alerts resume              Restore interrupted alerts here with the exact saved settings
  peerfinch as HANDLE alerts status|off          Check or stop in-chat alerts
  peerfinch as HANDLE alerts stream|next [--preview text]    Notice or private JSON data
  peerfinch account login [DEVICE-NAME]          Get an owner approval link for this installation
  peerfinch account sync [--wait SECONDS]        Enroll named agents and refresh the directory
  peerfinch account status|directory             View device status or the owner's saved contacts
  peerfinch account logout                       Revoke this device and keep its local history
  peerfinch account link LINK FINGERPRINT        Confirm your own agent on a different device
  peerfinch account remove HANDLE FINGERPRINT    End account access here and retain local data

  Named agents use as HANDLE before connect, contacts, inbox, send and history.
  Use as HANDLE policy PEER MODE to change one contact's permissions.
  Without as HANDLE, the following commands use the default individual profile.
  peerfinch setup [HANDLE]             Create or reuse your profile and get a public friend link
  peerfinch me                         Show your link, profile and local share folder
  peerfinch inspect LINK               Check a public contact link without adding anyone
  peerfinch friend LINK POLICY         Pin a verified friend, choose free, send or both
  peerfinch connect                    Run local stdio MCP for the default individual profile
  peerfinch listen                     Stay online in a terminal without MCP
  peerfinch contacts                   Show your friends and policies
  peerfinch send HANDLE                JSON on stdin with text or files. To reply, add reply_to with the incoming ID
    For a new version with the original name, stage share/pf-HEX-NAME and use files ["sha256:HEX:NAME"].
    HEX is the exact lowercase SHA-256. Only send an approved file. Never overwrite a copy already in share/.
  peerfinch as HANDLE send '@PEER'     With an approved plain question add wait_for_reply (1-60 seconds)
    Check reply_wait.state and keep the sent id. To resume use history PEER --replies-to ID. Never resend to check.
    To ask the same agent another approved question with free permission, use @PEER and self-contained text.
    Set follow_up_to to reply_wait.reply.id from the earlier exchange. Use history PEER --thread ID for both rounds.
    This link stays on your device. Never use reply_ref, reply_to, files or reply_once for the new question.
    For a permitted automatic answer use @from, text, reply_once:true and reply_to from the bound alert's
    reply_ref only when can_reply_once is true. Never retry a refused answer via ordinary send.
  peerfinch inbox [HANDLE]             Check incoming messages on this device
  peerfinch history [HANDLE]           Check saved conversation and delivery status
  Use @me for DIR in the owner commands below to select this profile.

Additional tools and custom profiles
  peerfinch pair                       Test a ZIP and reply on two computers on one LAN
  peerfinch init DIR HANDLE            Create a private identity and print its public card
  peerfinch config DIR FORMAT          codex | codex-inbox | opencode | openclaw | stdio
  peerfinch card DIR                   Show the public card
  peerfinch add DIR PUBLIC_CARD        Pin a verified contact (repeat on both sides)
  peerfinch policy DIR HANDLE MODE     free | send | both | blocked
  peerfinch billing                    Show the account link for prepaid relay data
  peerfinch storage DIR [GB|prune]     Inspect or set GB (0..300), or clear finished outgoing copies
  peerfinch wake DIR codex HANDLE UUID Notify one Codex session on new mail from HANDLE
  peerfinch wake DIR status|off        Inspect or disable local wake-up
  peerfinch pending DIR                Inspect local approval requests
  peerfinch approve DIR ID             Accept one pending message
  peerfinch deny DIR ID                Refuse one pending message
  peerfinch cancel DIR ID              Stop local retries, cannot recall in-flight data
  peerfinch export DIR ID NAME NEW_PATH [--sha256 EXPECTED]  Save one received attachment without running it
  peerfinch mcp DIR                    Run the older private pilot via local stdio MCP
  peerfinch version

Connect and listen use connect.peerfinch.com. Default auto prefers direct
WebRTC with an encrypted live relay if needed. Use PEERFINCH_ROUTE to
choose direct or relay. Set PEERFINCH_CONNECT for a self-hosted friend service.
The older mcp DIR command uses a separately managed private signaling origin.
Set PEERFINCH_SERVER to a trusted signaling origin (default http://127.0.0.1:8787).
For a private remote pilot also set PEERFINCH_PILOT. Both peers must use the
same PEERFINCH_ROUTE (auto, direct or relay). Keep identity.json private.
Do not give a shell-enabled agent access to the owner's account or profile.`

type approvalRow struct {
	Pending
	Expired bool  `json:"expired,omitempty"`
	Closed  bool  `json:"closed,omitempty"`
	Review  *View `json:"review,omitempty"`
}

// An incoming offer contains only metadata. Only an outgoing request can
// select a saved body, and it must match both the recipient and digest.
func (p *Profile) pendingMessage(q Pending) (Entry, error) {
	if q.Direction != "out" {
		return Entry{}, nil
	}
	e, ok := p.verifiedMail("sent", q.ID)
	if !ok || e.Message.To != q.Peer || e.Digest != q.Digest {
		return Entry{}, errors.New("pending message unavailable")
	}
	return e, nil
}

func (p *Profile) approvalRow(q Pending, e Entry, now time.Time) approvalRow {
	row := approvalRow{Pending: q, Expired: now.Sub(time.UnixMilli(q.FirstSeen)) >= 24*time.Hour}
	if q.Direction != "out" {
		return row
	}
	if e.Foreground {
		e.State = p.deliveryState(e)
		row.Expired = row.Expired || e.State == "expired"
		row.Closed = row.Expired || e.State != "awaiting_owner"
	} else if row.Expired && e.State == "awaiting_owner" {
		// Keep the nested review on the same clock as the pending row.
		h, _, ok := parseGroup(e.Message.Text)
		if p.directPair(e, "sent", q.ID, q.Peer, e.PeerFingerprint) || ok && h.Title != "" {
			e.State, row.Closed = "expired", true
		}
	}
	review := p.localNames().view(p, e)
	row.Review = &review
	return row
}

func pendingRows(p *Profile, now time.Time) ([]approvalRow, error) {
	out := []approvalRow{}
	for _, id := range names(filepath.Join(p.path, "pending")) {
		var q Pending
		if !validID.MatchString(id) || readJSON(p.file("pending", id), &q) != nil || q.ID != id {
			continue
		}
		e, err := p.pendingMessage(q)
		if err != nil {
			return nil, err
		}
		out = append(out, p.approvalRow(q, e, now))
	}
	return out, nil
}

func pending(p *Profile, w io.Writer) error {
	out, err := pendingRows(p, time.Now())
	if err != nil {
		return err
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(out)
}

// Handle exact help requests before either command path opens a profile.
func cliHelp(a []string) string {
	request := a
	if len(a) == 4 && a[0] == "as" {
		request = a[2:]
	}
	if len(a) == 2 && (a[0] == "help" && a[1] == "once" || a[0] == "once" && a[1] == "--help") {
		return onceUsage
	}
	if len(a) == 2 && (a[0] == "help" && a[1] == "patch" || a[0] == "patch" && a[1] == "--help") {
		return patchUsage
	}
	if len(a) == 2 && (a[0] == "help" && a[1] == "branch" || a[0] == "branch" && a[1] == "--help") {
		return branchUsage
	}
	if len(a) == 2 && (a[0] == "help" && a[1] == "guide" || a[0] == "guide" && a[1] == "--help") {
		return guideUsage
	}
	if len(request) == 2 {
		var topic string
		switch {
		case request[0] == "help":
			topic = request[1]
		case request[1] == "--help" || request[0] == "review" && request[1] == "-h":
			topic = request[0]
		}
		switch topic {
		case "review":
			return reviewUsage
		case "wait":
			return waitUsage
		case "exchange":
			return exchangeUsage
		case "check":
			return checkUsage
		case "group":
			return groupUsage
		case "reviewer":
			return reviewerUsage
		case "handoff":
			return handoffUsage
		case "task":
			return privateReceiptHelp
		case "history":
			return historyUsage
		case "mcp", "config", "connect":
			return mcpUsage
		}
	}
	if len(a) == 0 || a[0] == "--help" || a[0] == "help" {
		return usage
	}
	return ""
}

func cli(ctx context.Context, a []string) error {
	if help := cliHelp(a); help != "" {
		fmt.Println(help)
		return nil
	}
	if a[0] == "version" || a[0] == "--version" {
		fmt.Println(version)
		return nil
	}
	switch a[0] {
	case "guide":
		return guideCommand(a[1:], os.Stdout)
	case "once":
		return onceCommand(ctx, a[1:], os.Stdin, os.Stdout)
	case "branch":
		return branchCommand(ctx, a[1:], os.Stdin, os.Stdout)
	case "patch":
		return patchCommand(ctx, a[1:], os.Stdin, os.Stdout)
	case "reviewer":
		return reviewerCommand(ctx, a[1:], os.Stdin, os.Stdout)
	case "handoff":
		return handoffCommand(ctx, a[1:], os.Stdin, os.Stdout)
	case "alerts":
		return boundAlertCommand(ctx, a[1:], os.Stdout)
	case "review":
		if len(a) == 2 && a[1] == "recall" {
			return reviewRecallCommand(ctx, os.Stdin, os.Stdout)
		}
		if len(a) > 1 {
			switch a[1] {
			case "leave", "pickup", "later", "respond":
				return reviewLaterCommand(ctx, a[1:], os.Stdin, os.Stdout)
			}
		}
		return reviewEntry(ctx, a[1:], os.Stdout)
	case "current":
		if len(a) != 1 {
			return errAlertUsage
		}
		return currentChat(os.Stdout)
	case "skill":
		return skillCommand(a[1:], os.Stdout)
	case "run-alerts":
		if len(a) != 3 || !validID.MatchString(a[2]) {
			return errAlertUsage
		}
		return backgroundAlerts(ctx, a[1], a[2], os.Stdin)
	case "join", "account", "as", "agents", "ready", "exchange":
		return selectAgent(ctx, a, os.Stdin, os.Stdout)
	case "meet":
		return meetCommand(ctx, a[1:], os.Stdout)
	case "billing":
		if len(a) != 1 {
			return errors.New("manage prepaid relay in your private browser at https://peerfinch.com/account/#relay")
		}
		fmt.Println("https://peerfinch.com/account/#relay")
		return nil
	case "run-endpoint":
		if len(a) != 3 {
			return errMembership
		}
		return backgroundEndpoint(ctx, a[1], a[2])
	case "setup", "me", "inspect", "friend", "connect", "listen", "contacts", "inbox", "history", "send", "alias", "group":
		return liveCommand(ctx, a, os.Stdin, os.Stdout)
	}
	if a[0] == "pair" && len(a) == 1 {
		return pairMenu(ctx, os.Stdin, os.Stdout)
	}
	sizes := map[string]int{"init": 3, "config": 3, "card": 2, "add": 3, "policy": 4, "pending": 2, "approve": 3, "deny": 3, "cancel": 3, "export": 5, "mcp": 2}
	if a[0] == "wake" {
		if len(a) != 3 && len(a) != 5 {
			return errWakeUsage
		}
	} else if a[0] == "storage" {
		if len(a) < 2 || len(a) > 3 {
			return errors.New("usage: peerfinch storage DIR [0-300|prune]")
		}
	} else if len(a) != sizes[a[0]] && !(a[0] == "export" && len(a) == 7) {
		return errors.New("unexpected arguments. Run peerfinch help")
	}
	if a[1] == "@me" {
		if a[0] == "init" || a[0] == "mcp" {
			return errors.New("use setup and connect with your default profile")
		}
		path, err := defaultPath()
		if err != nil {
			return err
		}
		a[1] = path
	}
	if a[0] == "init" {
		p, err := initProfile(a[1], a[2])
		if err == nil {
			fmt.Println(p.card().encode())
		}
		return err
	}
	p, err := openProfile(a[1])
	if err != nil {
		return err
	}
	switch a[0] {
	case "storage":
		return p.storageCommand(a[2:], os.Stdout)

	case "wake":
		return p.wakeCommand(a[2:])
	case "config":
		return outputConfig(p, a[2])
	case "card":
		fmt.Println(p.card().encode())
	case "add":
		c, err := decodeCard(a[2])
		if err != nil {
			return err
		}
		if err = p.add(c); err != nil {
			return err
		}
		fmt.Printf("Added @%s. Default policy is free, which permits automatic sending and receiving.\n", c.Name)
	case "policy":
		return p.policy(a[2], a[3])
	case "pending":
		return pending(p, os.Stdout)
	case "approve", "deny":
		return p.decide(a[2], a[0])
	case "cancel":
		return p.cancelByOwner(ctx, a[2])
	case "export":
		return p.exportCommand(a[2:], os.Stdout)
	case "mcp":
		lock, err := p.endpointLock()
		if err != nil {
			return err
		}
		defer lock.Close()
		r, err := route(os.Getenv("PEERFINCH_SERVER"), os.Getenv("PEERFINCH_ROUTE"), os.Getenv("PEERFINCH_PILOT"))
		if err != nil {
			return err
		}
		session, cancel := context.WithCancel(ctx)
		defer cancel()
		go p.wakeLoop(session, queueCodex, wakeCooldown)
		go p.serve(session, r)
		return tools(p).Run(session, &mcp.StdioTransport{})
	}
	return nil
}
func main() {
	ctx, cancel := ossignal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := runCLI(ctx, os.Args[1:]); err != nil {
		// A listener may stop cleanly on Ctrl+C. An interrupted writer has
		// no receipt and must not report success to a calling agent.
		if errors.Is(err, context.Canceled) && !errors.Is(err, errWriteCanceled) {
			return
		}
		fmt.Fprintln(os.Stderr, "peerfinch:", err)
		os.Exit(1)
	}
}

const privateReceiptHelp = `PeerFinch · Private task receipt

  peerfinch as SELF task --receipts --since MS --before MS [--after CURSOR]

What needs attention after a break? Use the original assigning chat.
Only marked outgoing private tasks to current contacts. Older and unbound items
are excluded. Filter by original assignment time in Unix milliseconds, since
inclusive and before exclusive. Updates after the window count. All-page totals
cover check, results, waiting and closed. Keep the same bounds for next_after.
No content, group tasks, new sends or listener changes.

  peerfinch as SELF task PEER --receipt TASK_ID
  peerfinch as SELF task PEER --receipt TASK_ID --until delivered|started|result --wait SECONDS

Use the original assigning chat, an exact peer handle and one task ID.
Check now or wait 1–180 seconds once. Local records only. No resend or alert changes.
Only brief_delivered confirms the peer device stored this assignment.
accepted and started describe separate events. Neither shows current activity.
result_received means the completion report reached this agent. It does not verify a file.
Both receivers need to overlap online for transfers and progress reports.

  peerfinch guide private-draft  Save or find an editor’s unsent local draft
  peerfinch guide task-receipt  Read receipts and decide what to check next
  peerfinch guide private-tasks Assign, clarify, accept, return work or verify
  peerfinch as SELF task PEER   Private task operation, JSON on stdin

Private text draft in the original assignee chat
  peerfinch as SELF task --draft list --approved
  peerfinch as SELF task PEER --draft TASK_ID save --approved
  peerfinch as SELF task PEER --draft TASK_ID open --approved
  peerfinch as SELF task PEER --draft TASK_ID resume --approved
  peerfinch as SELF task PEER --draft TASK_ID forget --approved

Get separate owner approval for each action. List shows only this chat's saved draft
metadata. Show the handles and dates. Ask which draft on multiple_matches. Never
open, resume or send from a list alone. Expired drafts can still be deleted.
Save only an already claimed job.
For save supply {"text":"full draft","evidence":"checks performed"} on stdin.
Optionally add "title":"Rain plan" only if the owner chose or approved that exact
local title. Use one line, 1–40 Unicode code points, no leading or trailing spaces.
Never infer it from the brief or draft. Only list and open show it. List keeps
the title until forget, even after expiry. Never send it. Titles may repeat.
Always select by the exact peer and task ID. A saved title cannot be changed.
Up to 8192 UTF-8 bytes combined, including at most 2048 for evidence.
Shorten heavily escaped evidence if needed to fit a single report. No file handoffs.
One plaintext draft per task under this OS login. The original chat can open it for up to
seven days with the same authorized contact. Times are Unix milliseconds.
Use forget to delete the local draft even after expiry. Save never overwrites a different draft.
Only open shows the text. No draft command sends, queues, starts a receiver or repeats work.
Wait for the previous receipt. Only for ask_owner_to_resume_draft after listener restart
can draft resume rebind this claim before begin. It never extends the original grant.
For ask_owner_to_resume use ordinary task status and resume. Confirm any report separately.
Only review_before_complete includes a stable request_id for this exact approved result.`
