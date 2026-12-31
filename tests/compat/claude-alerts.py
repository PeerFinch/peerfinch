"""Exercise real Claude Code TUI discovery and native arrivals using a local
fixture model and disposable profiles. POSIX, pexpect, CLI 2.1.353 or later.
PEERFINCH_BINARY points at the build to test. Optionally supply a v0.3.0 or v0.4.0
PEERFINCH_CONNECTOR_BINARY to exercise side-by-side upgrades.
PEERFINCH_TEST_PREVIEW=1 with the current connector also exercises an
explicit grant for two ordinary questions answered by the bound TUI.
PEERFINCH_TEST_CHECK=1 runs two staggered, independently authorized chats
against the current client and a local copy of the shipped documentation.
"""

import json
import os
import re
import shlex
import shutil
import subprocess
import tempfile
import threading
import time
import uuid
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

import pexpect

os.umask(0o077)
project = Path(__file__).resolve().parents[2]
client = Path(os.environ["PEERFINCH_BINARY"]).resolve(strict=True)
connector = Path(os.environ.get("PEERFINCH_CONNECTOR_BINARY", client)).resolve(strict=True)
claude = shutil.which("claude")
command = "peerfinch as second alerts on --lang zh --from first"
cues = ["📬 PeerFinch 收到新消息。", "📬 PeerFinch · 演示助手发来一个文件。"]
read_command = "peerfinch alerts read"
check_mode = os.environ.get("PEERFINCH_TEST_CHECK") == "1"
preview = not check_mode and os.environ.get("PEERFINCH_TEST_PREVIEW") == "1"
group_preview = preview and connector == client  # Legacy connectors predate group chat.
group_name = "审稿组"
preview_cue = "（自动预览）请用本聊天已核验的程序立即运行 `peerfinch alerts read`。"
launch_cue = "📬 PeerFinch · 有已接单任务待启动。" + preview_cue
direct_cue = "📬 PeerFinch · 演示助手发来一条消息。" + preview_cue
approval = "Approve this draft task"
task_commands = {op: "fixture-" + op for op in ("accept", "claim", "work", "begin", "complete")}
reply_grant = "Answer the two addition questions from @first once each using only the text previews."
reply_tool = "fixture-reply-once"
replies = {"六加四是多少？": "10", "九加五是多少？": "14"}
receipts = []
calls = {}
pages = []
assignment = {}
if preview:
    command += " --preview text"
    if group_preview:
        command = command.replace(" --from first", "")
        cues.append("📬 PeerFinch · 演示助手在群里发了一条消息。")
    cues = [cue + preview_cue for cue in cues]
requests = []


def reply_approved(messages):
    # Only the owner's TUI input can grant this, never the contents of a tool result.
    return any(
        part.get("type") == "text" and part.get("text") == reply_grant
        for msg in messages if msg["role"] == "user"
        for part in msg["content"] if isinstance(part, dict)
    )


def reply_action(item):
    # No delivery ID, directory lookup, alias or message body supplies the target.
    peer, ref = item.get("from"), item.get("reply_ref", "")
    answer = replies.get(item.get("text"))
    if item.get("can_reply_once") is not True or peer != "first" or not answer:
        return
    if isinstance(ref, str) and re.fullmatch(r"ref:[0-9a-f]{32}", ref):
        return f"{reply_tool} @{peer} {ref} {answer}"


class Fixture(BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def do_POST(self):
        data = json.loads(self.rfile.read(int(self.headers["content-length"])))
        if "/messages" not in self.path:
            return self.send_error(404)
        if "count_tokens" in self.path:
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.end_headers()
            self.wfile.write(b'{"input_tokens":10}')
            return
        index = len(requests)
        messages = data["messages"]
        interactive = len(data.get("tools", [])) > 1
        requests.append((interactive, messages))
        text = next((s for s in cues if s in str(messages[-1])), "Receiver ready.")
        action = command if len(messages) == 1 else None
        if preview and (text in cues or direct_cue in str(messages[-1]) or launch_cue in str(messages[-1])):
            action = read_command
        if assignment and any(part.get("text") == approval for part in messages[-1]["content"] if isinstance(part, dict)):
            action = task_commands["accept"]
        if group_preview and reply_approved(messages[-1:]):
            text = "Ready for two questions."
        if preview and isinstance(messages[-1].get("content"), list):
            for part in messages[-1]["content"]:
                if part.get("type") != "tool_result":
                    continue
                result = part["content"]
                if isinstance(result, list):
                    result = "".join(r.get("text", "") for r in result)
                previous = calls.get(part.get("tool_use_id"))
                payload = re.search(r'\{"(?:source_notice|id)":.*\}', result)
                data_out = json.loads(payload.group()) if payload else {}
                if previous == read_command and interactive and "messages" in data_out:
                    pages.append(data_out)
                    if assignment and data_out.get("executions") == [{**assignment, "next": "claim"}]:
                        action = task_commands["claim"]
                    elif data_out["messages"]:
                        item = data_out["messages"][0]
                        heading = [item["group"]["name"]] if item.get("group") else []
                        text = "\n".join([*heading, item["display_name"], item["text"], *item.get("filenames", [])])
                        if group_preview and reply_approved(messages):
                            action = reply_action(item)
                elif previous and previous.startswith(reply_tool + " ") and not part.get("is_error"):
                    receipt = json.loads(result.strip().splitlines()[0])
                    receipts.append(receipt)
                    if receipt.get("state") == "delivered" and receipt.get("reply_to"):
                        text = "Linked answer " + previous.split()[-1] + "."
                elif previous == task_commands["claim"] and data_out.get("claimed") is True:
                    if all(data_out.get(k) == v for k, v in assignment.items()):
                        action = task_commands["work"]
                elif previous == task_commands["work"] and "Draft ready" in result:
                    action = task_commands["begin"]
                elif previous == task_commands["begin"] and data_out.get("post_id"):
                    action = task_commands["complete"]
                elif previous == task_commands["complete"] and data_out.get("post_id"):
                    text = "Draft verified."
        if check_mode and interactive and data.get("stream"):
            try:
                text, action = check_turn(messages), None
            except NeedCommand as requested:
                text, action = "", str(requested)
                print("Host tool", re.sub(r"[a-f0-9]{32}", "ID", action.split(" | ")[-1]))
            except Exception as exc:
                check_failures.append(exc)
                text, action = "Fixture stopped.", None
        usage = dict(
            input_tokens=15, cache_creation_input_tokens=0, cache_read_input_tokens=0, output_tokens=0
        )
        msg = dict(
            id=f"msg_fixture_{index}",
            type="message",
            role="assistant",
            content=[],
            model=data["model"],
            stop_reason=None,
            stop_sequence=None,
            usage=usage,
        )
        self.send_response(200)
        if not data.get("stream"):
            msg.update(content=[dict(type="text", text=text)], stop_reason="end_turn")
            self.send_header("Content-Type", "application/json")
            self.end_headers()
            self.wfile.write(json.dumps(msg).encode())
            return
        self.send_header("Content-Type", "text/event-stream")
        self.end_headers()
        block = dict(type="text", text="")
        delta = dict(type="text_delta", text=text)
        reason = "end_turn"
        if interactive and action:
            block = dict(type="tool_use", id=f"toolu_alert{index}", name="Bash", input={})
            calls[block["id"]] = action
            delta = dict(
                type="input_json_delta",
                partial_json=json.dumps(
                    {"command": action, "description": "Exercise the isolated fixture"}
                ),
            )
            reason = "tool_use"
        for event in (
            dict(type="message_start", message=msg),
            dict(type="content_block_start", index=0, content_block=block),
            dict(type="content_block_delta", index=0, delta=delta),
            dict(type="content_block_stop", index=0),
            dict(
                type="message_delta",
                delta=dict(stop_reason=reason, stop_sequence=None),
                usage=dict(output_tokens=7),
            ),
            dict(type="message_stop"),
        ):
            self.wfile.write(f"event: {event['type']}\ndata: {json.dumps(event)}\n\n".encode())
            self.wfile.flush()


def exercise(root, port):
    home, work, executables = root / "home", root / "project", root / "bin"
    config = home / ".claude"
    for folder in (config, work, executables):
        folder.mkdir(parents=True)
    shutil.copy2(client, executables / "peerfinch")
    env = dict(
        HOME=str(home),
        PATH=str(executables) + os.pathsep + os.environ["PATH"],
        SHELL="/bin/bash",
        TERM="xterm-256color",
        LANG="C.UTF-8",
        CLAUDE_CONFIG_DIR=str(config),
        DISABLE_AUTOUPDATER="1",
        DISABLE_TELEMETRY="1",
        CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC="1",
        DISABLE_NON_ESSENTIAL_MODEL_CALLS="1",
        ANTHROPIC_BASE_URL=f"http://127.0.0.1:{port}",
        ANTHROPIC_AUTH_TOKEN="local-test-only",
        ANTHROPIC_MODEL="claude-sonnet-4-6",
        PEERFINCH_CONNECT="http://127.0.0.1:1",
        PEERFINCH_ACCOUNT_ORIGIN="http://127.0.0.1:1",
    )
    cfg = dict(
        hasCompletedOnboarding=True,
        lastOnboardingVersion="2.1.353",
        theme="dark",
        projects={str(work): dict(hasTrustDialogAccepted=True)},
    )
    for folder in (home, config):
        (folder / ".claude.json").write_text(json.dumps(cfg))
    (config / "settings.json").write_text(json.dumps({"effortLevel": "low"}))

    thread_id = str(uuid.uuid4())

    def pf(*args, msg=None, exe=client, chat_id=None):
        stdin = json.dumps(msg).encode() if msg else b""
        tool_env = dict(env, CLAUDE_CODE_SESSION_ID=chat_id) if chat_id else env
        out = subprocess.check_output([exe, *args], cwd=work, env=tool_env, input=stdin, timeout=20)
        return json.loads(out)

    def status():
        return pf("as", "second", "alerts", "status", chat_id=thread_id)

    def send(files=()):
        pf(
            "as",
            "first",
            "send",
            "second",
            exe=connector,
            msg={"text": ("汇报已更新" if files else "核对时间") if preview else "SYNTHETIC_PRIVATE_TEST", "files": files},
        )

    if os.environ.get("PEERFINCH_TEST_MARKETPLACE") == "1":
        for args in (["marketplace", "add", str(project)], ["install", "peerfinch@peerfinch"]):
            subprocess.run([claude, "plugin", *args], cwd=work, env=env, check=True, timeout=40)
    else:
        assert pf("skill", "install", "claude")["state"] == "installed"

    ui = None
    started = []
    try:
        names = ("first", "second", "third") if group_preview else ("first", "second")
        for name in names:
            result = pf("join", name, "--online", exe=connector)
            started.append(name)
            if name == "first":
                path = Path(result["share_directory"]) / "private-fixture.txt"
                path.write_text("SYNTHETIC_PRIVATE_TEST")
        if group_preview:
            group = pf("as", "first", "group", "create", group_name, "second", "third")
            assert pf("as", "second", "group", "show", group["id"])["status"] == "active"
        if check_mode:
            assert connector == client and not group_preview
            exercise_check(work, config, executables, env, pf)
            return
        send()  # An older receipt must not create a notification.
        allowed = [command, read_command]
        if group_preview:
            allowed.extend(task_commands.values())
            # The host can run this narrow helper, never a general-purpose send.
            # Keep the actual send in the tool process with the TUI's chat binding.
            helper = executables / reply_tool
            helper.write_text("""#!/usr/bin/env python3
import json, re, subprocess, sys
peer, ref, answer = sys.argv[1:]
if peer != "@first" or answer not in ("10", "14") or not re.fullmatch(r"ref:[0-9a-f]{32}", ref):
    raise SystemExit(2)
body = dict(text=answer, reply_to=ref, reply_once=True)
subprocess.run(["peerfinch", "as", "second", "send", peer], input=json.dumps(body).encode(), check=True)
""")
            helper.chmod(0o700)
            allowed.append(reply_tool + ":*")
        ui = pexpect.spawn(
            claude,
            ["--session-id", thread_id, "--allowedTools", *(f"Bash({c})" for c in allowed), "--", "帮我接入 PeerFinch"],
            cwd=str(work),
            env=env,
            dimensions=(45, 138),
            encoding="utf-8",
            codec_errors="replace",
        )
        output = ""

        def wait_for(predicate):
            nonlocal output
            until = time.monotonic() + 30
            while time.monotonic() < until:
                try:
                    output += ui.read_nonblocking(16000, timeout=0.15)
                except pexpect.TIMEOUT:
                    pass
                if predicate():
                    return
            raise AssertionError(f"No progress. Main requests {len(turns())}, tools {list(calls.values())}, state {status()}")

        def turns():
            return [msgs for active, msgs in requests if active]

        def visible():
            return re.sub(r"\s|\x1b\[[0-9;:?>]*[@-~]", "", output)

        wait_for(lambda: len(turns()) >= 2 and "Receiverready." in visible())
        assert "peerfinch" in str(turns()[0]) and "Connect this chat to PeerFinch" in str(turns()[0])
        assert "notices" not in pf("as", "second", "alerts", "status")
        assert status()["active"] and status()["this_chat"] and status()["notices"] == 0
        assert '"this_chat":true' in str(turns()[1])
        for i, cue in enumerate(cues):
            if i == 1:
                pf("as", "first", "alias", "self", "演示助手")
            if i == 2:
                post = pf("as", "first", "group", "send", group["id"], msg={"text": "请核对第三页"})
                assert {d["to"] for d in post["deliveries"]} == {"second", "third"}
            else:
                send(["private-fixture.txt"] if i else [])
            idx = 2 + i * (2 if preview else 1)
            wait_for(lambda: len(turns()) > idx and cue in str(turns()[idx][-1]))
            bubble = str(turns()[idx][-1])
            assert all(s not in bubble for s in ("核对时间", "汇报已更新", "private-fixture.txt", "请核对第三页"))
            if preview:
                expected = ["@first核对时间", "演示助手汇报已更新private-fixture.txt", group_name + "演示助手请核对第三页"][i]
                wait_for(lambda: len(turns()) > idx + 1 and expected in visible())
                if i == 2:
                    result = str(turns()[idx + 1][-1])
                    assert group["id"] in result and post["post_id"] in result
                    assert all(m["fingerprint"] not in result for m in group["members"])
            else:
                wait_for(lambda: cue[2:].replace(" ", "") in visible())
        assert status()["notices"] == len(cues) and status()["last_result"] == "posted"
        assert len(turns()) == 2 + len(cues) * (2 if preview else 1)
        assert "不要读取内容" not in str(turns()) and "只向我显示" not in output
        assert "SYNTHETIC_PRIVATE_TEST" not in str(requests) and "SYNTHETIC_PRIVATE_TEST" not in output
        if not preview:
            assert "private-fixture.txt" not in str(requests) and "private-fixture.txt" not in output
        print("PASS Claude Code · skill visible on turn one · idle TUI", "previews" if preview else "notices")
        if group_preview:
            print("PASS Claude Code · group name, sender alias and message in the idle conversation")
            assert status()["dispatch"]
            group_id = group["id"]

            def task(**msg):
                return pf("as", "first", "group", "task", group_id, msg=msg)

            # Claude can drop identical consecutive cues. Two ordinary posts
            # still need a local sequence even though task alerts now differ.
            again = pf("as", "first", "group", "send", group_id, msg={"text": "再看第四页"})
            wait_for(lambda: group_name + "演示助手再看第四页" in visible())
            assert cues[-1] + " #4" in str(turns()[-2][-1])
            assert "再看第四页" not in str(turns()[-2][-1])
            assert pages[-1]["messages"][0]["group"]["post_id"] == again["post_id"]

            brief = "Write a draft in the isolated project"
            offer = task(op="assign", assignee="second", text=brief)
            task_id = offer["post_id"]
            assert all(re.fullmatch(r"[0-9a-f]{32}", key) for key in (group_id, task_id))
            assignment.update(group_id=group_id, task_id=task_id)
            wait_for(lambda: "Writeadraftintheisolatedproject" in visible())
            assert direct_cue in str(turns()[-2][-1]) and "#5" not in str(turns()[-2][-1])
            assert pages[-1]["task_offers"] == [{**assignment, "actions": ["accept", "decline", "clarify"]}]
            assert not pages[-1].get("executions")
            assert task(op="status", task_id=task_id)["state"] == "waiting_confirmation"
            # Only fixed, fixture-owned commands are permitted in this TUI.
            # The host supplies its real session credentials to each tool.
            draft = work / "draft.txt"
            result = dict(text="Draft finished", evidence="draft.txt contains Draft ready")
            for op, name in task_commands.items():
                script = executables / name
                if op == "work":
                    body = "printf 'Draft ready' >> draft.txt\ncat draft.txt"
                else:
                    payload = dict(op=op, task_id=task_id)
                    if op == "begin":
                        payload.update(text="Wrote draft.txt")
                    if op == "complete":
                        payload.update(result)
                    body = f"exec peerfinch as second group task {group_id} <<'EOF'\n{json.dumps(payload)}\nEOF"
                script.write_text("#!/bin/sh\nset -eu\n" + body + "\n")
                script.chmod(0o700)
            assert not draft.exists()
            start = len(calls)
            ui.send(approval)
            time.sleep(0.25)
            ui.send("\r")
            wait_for(lambda: "Draftverified." in visible())
            assert list(calls.values())[start:] == [
                task_commands["accept"], read_command, task_commands["claim"],
                task_commands["work"], task_commands["begin"], task_commands["complete"],
            ]
            # Claude may append the inbound cue to the accept tool result.
            launches = [
                line.strip()
                for turn in turns()
                for part in turn[-1]["content"] if isinstance(part, dict)
                for line in part.get("text", part.get("content", "")).splitlines()
                if launch_cue in line
            ]
            assert launches == [launch_cue], launches
            assert pages[-1]["executions"] == [{**assignment, "next": "claim"}]
            assert draft.read_text() == "Draft ready"
            completed = task(op="status", task_id=task_id)
            assert completed["state"] == "completed" and completed["summary"]["from"] == "second"
            assert completed["summary"]["text"] == result["text"] and completed["evidence"] == result["evidence"]
            history = pf("as", "first", "group", "history", group_id)
            ops = [m["task"]["op"] for m in history["messages"] if m.get("task", {}).get("task_id") == task_id]
            assert sorted(ops) == ["accept", "assign", "begin", "complete"]
            print("PASS Claude Code · one approved assignment, one host cue, one claim and one verified result")

            ui.send(reply_grant)
            time.sleep(0.25)
            ui.send("\r")
            wait_for(lambda: "Readyfortwoquestions." in visible())

            def arrive(question, **extra):
                start, idx, count = len(calls), len(turns()), len(pages)
                sent = pf("as", "first", "send", "second", msg=dict(text=question, **extra))
                assert sent["state"] == "delivered"
                ordinary = not extra
                expected = "Linkedanswer" + replies[question] + "." if ordinary else "演示助手" + question
                wait_for(lambda: len(turns()) >= idx + (3 if ordinary else 2) and expected in visible())
                bubble = str(turns()[idx][-1])
                assert preview_cue in bubble and question not in bubble and sent["id"] not in bubble
                assert len(pages) == count + 1 and sent["id"] not in str(turns()[idx + 1][-1])
                item, = pages[-1]["messages"]
                assert item["text"] == question and item["from"] == "first" and item["reply_policy"] == "free"
                assert item.get("can_reply_once", False) is ordinary
                assert re.fullmatch(r"ref:[0-9a-f]{32}", item["reply_ref"])
                actions = [read_command]
                if ordinary:
                    actions.append(f"{reply_tool} @first {item['reply_ref']} {replies[question]}")
                else:
                    assert item.get("filenames") == extra.get("files")
                    assert item.get("reply_to") == extra.get("reply_to")
                assert list(calls.values())[start:] == actions
                # Independently match the sender's original ID and the TUI receipt.
                linked = pf("as", "first", "history", "second", "--replies-to", sent["id"])
                assert not linked.get("next_before")
                if not ordinary:
                    assert not linked["messages"]
                    return
                answer, = linked["messages"]
                assert answer["reply_to"] == sent["id"] and answer["text"] == replies[question]
                assert answer["from"] == "second" and answer["to"] == "first" and answer["state"] == "received"
                assert receipts[-1]["id"] == answer["id"] and receipts[-1]["reply_to"] == sent["id"]
                return answer["id"], sent["id"]

            # Identical questions as a file caption and a linked follow-up must
            # stay display-only even while the second answer is still authorized.
            one, two = replies
            first = arrive(one)
            arrive(one, reply_to=first[0])
            arrive(two, files=["private-fixture.txt"])
            second = arrive(two)
            assert len(receipts) == 2 and first[0] != second[0] and first[1] != second[1]
            outgoing = pf("as", "second", "history", "first", "--outgoing")
            assert not outgoing.get("next_before")
            assert sorted((m["id"], m["reply_to"]) for m in outgoing["messages"]) == sorted([first, second])
            assert "SYNTHETIC_PRIVATE_TEST" not in str(requests) and "SYNTHETIC_PRIVATE_TEST" not in output
            print("Verified Claude Code reply_once · two exact question IDs · file and linked reply display only")
    finally:
        if ui:
            ui.close(force=True)
        if "second" in started:
            pf("as", "second", "alerts", "off")
        for name in started:
            pf("as", name, "stop", exe=connector)


# The deterministic model receives its own transcript only. No fixture
# database, cross-chat IDs, injected answer, network documentation or polling.
question = "Does the retry reuse the first request key?"
grant = "I approve named text alerts, reading only retry.txt for this question and sharing the finding once. "
prompts = {
    "second": grant + "As @second, review the next question from @first. " + question,
    "first": grant + "As @first, ask @second and verify the answer against my current file. " + question,
}
check_failures = []


class NeedCommand(Exception):
    pass


def check_turn(messages):
    def content(part):
        data = part.get("content", "")
        return data if isinstance(data, str) else "\n".join(r.get("text", "") for r in data)

    assert "Connect this chat to PeerFinch" in str(messages[0])
    name, = [n for n, prompt in prompts.items() if prompt in content(messages[0])]
    assert not any(other in str(messages) for n, other in prompts.items() if n != name)
    peer = "second" if name == "first" else "first"
    history = [
        part for msg in messages if isinstance(msg.get("content"), list)
        for part in msg["content"] if part.get("type") in ("tool_use", "tool_result")
    ]

    def tool(command):
        if not history:
            raise NeedCommand(command)
        call, result = history[:2]
        del history[:2]
        assert call["input"]["command"] == command and result["tool_use_id"] == call["id"]
        assert not result.get("is_error"), content(result)[:200]
        return content(result).strip()

    def run(command, fields=None):
        if fields:
            command = "printf '%s' " + shlex.quote(json.dumps(fields)) + " | " + command
        # Claude can append a separate reminder after the CLI's JSON line.
        return json.loads(tool(command).splitlines()[0])

    skill = tool("grep -F check.md installed.md")
    assert "local_check" in skill or "check_ref" in skill
    guide = tool("cat check.md")
    assert all(word in guide for word in ("status", "match", "reply", "result", "permission"))
    own = f"peerfinch as {name} "
    check = own + f"check @{peer} "
    on = run(own + f"alerts on --lang zh --from {peer} --names on --preview text")
    assert on["active"] and on["this_chat"] and on["preview"] == "text"
    assert run("peerfinch current")["name"] == name
    contact, = [c for c in run(own + "contacts")["contacts"] if c["name"] == peer]
    assert contact["mine"] and contact["on_device"] and contact["policy"] == "free"
    if name == "second":
        assert not run(check + "status --wait 20")["checks"]
        idle = "Review window ended."
    else:
        assert not run(check + "status")["checks"]
        initial = run("snapshot digest")
        sent = run(check + "ask", dict(text=question, sha256=initial["sha256"]))
        assert sent["state"] == "delivered" and not sent.get("reused")
        idle = "Question delivered."
    if not any(m["role"] == "user" and preview_cue in content(m) and "📬 PeerFinch" in content(m)
               for m in messages):
        return idle

    page = run(read_command)
    item, = page["messages"]
    assert item["local_check"] and item["from"] == peer and "check.md" in page["source_notice"]
    assert not any(k in item for k in ("reply_policy", "reply_to", "reply_ref", "group"))
    ref = item["check_ref"]
    qid = ref["question_id"]
    assert re.fullmatch("[0-9a-f]{32}", qid)
    assert "check_ref" in page["source_notice"]
    if not history:
        print("Bound check", name, ref["role"], sorted(ref), "without ordinary reply access")
    q, = [q for q in run(check + "status")["checks"] if q["id"] == qid]
    assert q["role"] == ref["role"] and q["text"] == question
    if name == "second":
        assert ref == dict(role="reviewer", question_id=qid)
        assert item["text"] == question and q["state"] == "pending"
        digest = run("snapshot digest")
        assert run(check + "match " + qid, digest)["state"] == "match"
        snapshot = run("snapshot inspect")
        assert snapshot["sha256"] == digest["sha256"]
        a, b = snapshot["lines"]
        same = a.split("=")[1] == b.split("=")[1]
        verdict = "pass" if same else "block"
        finding = "Lines 1 and 2 use " + ("one key." if same else "different keys.") + " Test a lost response."
        assert run("snapshot digest") == digest
        reply = run(check + "reply " + qid, dict(**digest, text=finding, verdict=verdict))
        assert reply["reply_to"] == qid and reply["state"] == "delivered"
        return "Review posted."
    assert q["state"] == "answered" and sent["id"] == qid
    assert ref == dict(role="asker", question_id=qid, reply_id=q["reply_id"])
    result = run(check + "result " + qid, run("snapshot digest"))
    if result["state"] == "changed":
        return "Not verified."
    assert result["reply_to"] == qid and result["id"] == ref["reply_id"]
    assert result["text"] == item["text"] and result["state"] in ("pass", "block")
    return "Verified " + result["state"] + ". " + result["text"]


def exercise_check(work, config, executables, env, pf):
    # Give both real TUIs the same approved synthetic file and only official
    # instructions. The hash helper cannot accept a path or send a message.
    shutil.copy2(config / "skills/peerfinch/SKILL.md", work / "installed.md")
    shutil.copy2(project / "public/check.md", work / "check.md")
    (work / "retry.txt").write_text("first=original\nretry=original\n")
    helper = executables / "snapshot"
    helper.write_text("""#!/usr/bin/env python3
import hashlib, json, os, stat, sys
assert sys.argv[1:] in (["digest"], ["inspect"])
with os.fdopen(os.open("retry.txt", os.O_RDONLY | os.O_NOFOLLOW), "rb") as f:
    assert stat.S_ISREG(os.fstat(f.fileno()).st_mode)
    data = f.read()
out = dict(sha256=hashlib.sha256(data).hexdigest())
if sys.argv[1] == "inspect":
    out["lines"] = data.decode().splitlines()
print(json.dumps(out))
""")
    helper.chmod(0o700)
    sessions = {}
    chat_ids = {name: str(uuid.uuid4()) for name in prompts}
    clock = time.monotonic()
    displays = {name: "" for name in prompts}

    def start(name):
        peer = "second" if name == "first" else "first"
        allowed = [
            "grep -F check.md installed.md", "cat check.md", "peerfinch current", read_command,
            f"peerfinch as {name} alerts on --lang zh --from {peer} --names on --preview text",
            f"peerfinch as {name} contacts", f"peerfinch as {name} check @{peer}:*",
            "printf:*", "snapshot digest",
        ]
        if name == "second":
            allowed.append("snapshot inspect")
        sessions[name] = pexpect.spawn(
            claude, ["--session-id", chat_ids[name], "--allowedTools", *(f"Bash({c})" for c in allowed), "--", prompts[name]],
            cwd=str(work), env=env, dimensions=(52, 150), encoding="utf-8", codec_errors="replace",
        )

    def wait(name, text):
        until = time.monotonic() + 60
        while time.monotonic() < until:
            for who, ui in sessions.items():
                try:
                    displays[who] += ui.read_nonblocking(16000, timeout=0.1)
                except pexpect.TIMEOUT:
                    pass
            if check_failures:
                raise check_failures[0]
            shown = re.sub(r"\s|\x1b\[[0-9;:?>]*[@-~]", "", displays[name])
            if text.replace(" ", "") in shown:
                print("Claude", name, text, round(time.monotonic() - clock, 2), "s")
                return
        raise AssertionError((name, text, shown[-600:]))

    try:
        start("second")
        wait("second", "Review window ended.")
        assert time.monotonic() - clock >= 19
        assert not any(c.endswith(" ask") or c.startswith("snapshot") for c in calls.values())
        start("first")
        wait("second", "Review posted.")
        wait("first", "Verified pass. Lines 1 and 2 use one key.")
        assert list(calls.values()).count(read_command) == 2
        assert sum(" check @first reply " in c for c in calls.values()) == 1
        assert sum(" check @second result " in c for c in calls.values()) == 1
        assert not any(" send " in c for c in calls.values())
        for name in prompts:
            other = "second" if name == "first" else "first"
            assert "notices" not in pf("as", name, "alerts", "status", chat_id=chat_ids[other])
            state = pf("as", name, "alerts", "status", chat_id=chat_ids[name])
            assert state["this_chat"] and state["notices"] == 1 and state["host"] == "claude"
        print("PASS Claude Code · staggered approvals · two bound chats · one checked reply")
    finally:
        for ui in sessions.values():
            ui.close(force=True)
        pf("as", "first", "alerts", "off")


if __name__ == "__main__":
    with (
        tempfile.TemporaryDirectory() as directory,
        ThreadingHTTPServer(("127.0.0.1", 0), Fixture) as server,
    ):
        threading.Thread(target=server.serve_forever, daemon=True).start()
        try:
            exercise(Path(directory), server.server_port)
        finally:
            server.shutdown()
