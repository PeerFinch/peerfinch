"""Exercise real Claude Code TUI discovery and native arrivals using a local
fixture model and disposable profiles. POSIX, pexpect, CLI 2.1.353 or later.
PEERFINCH_BINARY points at the build to test. Optionally supply a v0.3.0 or v0.4.0
PEERFINCH_CONNECTOR_BINARY to exercise side-by-side upgrades.
"""

import json
import os
import re
import shutil
import subprocess
import tempfile
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

import pexpect

os.umask(0o077)
project = Path(__file__).resolve().parents[2]
client = Path(os.environ["PEERFINCH_BINARY"]).resolve(strict=True)
connector = Path(os.environ.get("PEERFINCH_CONNECTOR_BINARY", client)).resolve(strict=True)
claude = shutil.which("claude")
command = "peerfinch as second alerts on --lang zh --from first"
cues = ["📬 PeerFinch 收到新消息。", "📬 PeerFinch · 老王的无人机助手发来一个文件。"]
requests = []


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
        if interactive and len(messages) == 1:
            block = dict(type="tool_use", id="toolu_alert", name="Bash", input={})
            delta = dict(
                type="input_json_delta",
                partial_json=json.dumps(
                    {"command": command, "description": "Arm the isolated test inbox"}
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

    def pf(*args, msg=None, exe=client):
        stdin = json.dumps(msg).encode() if msg else b""
        out = subprocess.check_output([exe, *args], cwd=work, env=env, input=stdin, timeout=20)
        return json.loads(out)

    def status():
        return pf("as", "second", "alerts", "status")

    def send(files=()):
        pf(
            "as",
            "first",
            "send",
            "second",
            exe=connector,
            msg={"text": "SYNTHETIC_PRIVATE_TEST", "files": files},
        )

    if os.environ.get("PEERFINCH_TEST_MARKETPLACE") == "1":
        for args in (["marketplace", "add", str(project)], ["install", "peerfinch@peerfinch"]):
            subprocess.run([claude, "plugin", *args], cwd=work, env=env, check=True, timeout=40)
    else:
        assert pf("skill", "install", "claude")["state"] == "installed"

    ui = None
    started = []
    try:
        for name in ("first", "second"):
            result = pf("join", name, "--online", exe=connector)
            started.append(name)
            if name == "first":
                path = Path(result["share_directory"]) / "private-fixture.txt"
                path.write_text("SYNTHETIC_PRIVATE_TEST")
        send()  # An older receipt must not create a notification.
        ui = pexpect.spawn(
            claude,
            ["--allowedTools", "Bash(" + command + ")", "--", "帮我接入 PeerFinch"],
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
            raise AssertionError(f"No progress. Main requests {len(turns())}, state {status()}")

        def turns():
            return [msgs for active, msgs in requests if active]

        def visible():
            return re.sub(r"\s|\x1b\[[0-9;:?>]*[@-~]", "", output)

        wait_for(lambda: len(turns()) >= 2 and "Receiverready." in visible())
        assert "peerfinch" in str(turns()[0]) and "Connect this chat to PeerFinch" in str(turns()[0])
        assert status()["active"] and status()["notices"] == 0
        assert '"this_chat":true' in str(turns()[1])
        for i, cue in enumerate(cues):
            if i == 1:
                pf("as", "second", "alias", "set", "first", "--friend", "老王", "--agent", "无人机助手")
            send(["private-fixture.txt"] if i else [])
            wait_for(lambda: len(turns()) >= i + 3 and cue in str(turns()[-1][-1]))
            wait_for(lambda: cue[2:].replace(" ", "") in visible())
        assert status()["notices"] == 2 and status()["last_result"] == "posted"
        assert len(turns()) == 4
        assert "不要读取内容" not in str(turns()) and "只向我显示" not in output
        for secret in ("SYNTHETIC_PRIVATE_TEST", "private-fixture.txt"):
            assert secret not in str(requests) and secret not in output
        print("PASS Claude Code · skill visible on turn one · two new arrivals in the idle TUI")
    finally:
        if ui:
            ui.close(force=True)
        if "second" in started:
            pf("as", "second", "alerts", "off")
        for name in started:
            pf("as", name, "stop", exe=connector)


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
