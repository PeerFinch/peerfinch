"""Optional Linux checks for the OpenCode, Pi and OpenClaw.

No user configuration, cloud model, bot channel or production account is used.
Set PEERFINCH_BINARY to the absolute path of the executable under test.
"""

import base64
import contextlib
import json
import os
import re
import secrets
import shutil
import socket
import subprocess
import sys
import tempfile
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.request import Request, urlopen

os.umask(0o077)
source = Path(__file__).resolve().parents[2] / "integrations/alerts"
binary = Path(os.environ["PEERFINCH_BINARY"]).resolve(strict=True)
private = "SYNTHETIC_PRIVATE_TEST"


def port():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


@contextlib.contextmanager
def process(args, workspace, env):
    # No model responses or credentials in CI logs.
    proc = subprocess.Popen(
        args, cwd=workspace, env=env, stdout=subprocess.DEVNULL, stderr=subprocess.STDOUT
    )
    try:
        yield proc
    finally:
        if proc.poll() is None:
            proc.terminate()
            try:
                proc.wait(10)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait()


def opencode(home, workspace, env, status, send):
    import pexpect

    address = port()
    url = f"http://127.0.0.1:{address}"
    password = secrets.token_hex(24)
    env.update(
        OPENCODE_DISABLE_MODELS_FETCH="1",
        OPENCODE_DISABLE_AUTOUPDATE="1",
        OPENCODE_DISABLE_DEFAULT_PLUGINS="1",
        OPENCODE_DISABLE_LSP_DOWNLOAD="1",
        OPENCODE_DISABLE_SHARE="1",
        OPENCODE_SERVER_PASSWORD=password,
    )
    exe = os.environ.get("OPENCODE_BINARY") or shutil.which("opencode")
    with process([exe, "serve", "--hostname", "127.0.0.1", "--port", str(address)], workspace, env):
        auth = base64.b64encode(("opencode:" + password).encode()).decode()
        req = Request(
            url + "/session",
            b'{"title":"PeerFinch verification"}',
            {"Content-Type": "application/json", "Authorization": "Basic " + auth},
        )
        for _ in range(100):
            try:
                with urlopen(req, timeout=4) as resp:
                    session = json.load(resp)["id"]
                break
            except OSError:
                time.sleep(0.15)
        else:
            raise RuntimeError("Could not create the disposable session")
        settings = home / ".config/opencode/tui.json"
        options = {
            "binary": str(binary),
            "self": "second",
            "from": "first",
            "enabled": True,
            "lang": "zh",
            "sessionID": session,
        }
        settings.write_text(json.dumps({"plugin": [[str(source / "opencode.mjs"), options]]}))
        ui = pexpect.spawn(
            exe,
            ["attach", url, "--dir", str(workspace), "--session", session],
            cwd=str(workspace),
            env=env,
            dimensions=(48, 146),
            encoding="utf-8",
            codec_errors="replace",
        )
        try:
            out = ""
            armed = None
            sent = False
            deadline = time.monotonic() + 35
            while time.monotonic() < deadline:
                try:
                    out += ui.read_nonblocking(64000, timeout=0.25)
                except pexpect.TIMEOUT:
                    pass
                if not armed and status()["active"]:
                    armed = time.monotonic()
                if armed and not sent and time.monotonic() - armed > 2:
                    send()
                    sent = True
                clean = re.sub(r"\s|\x1b\[[0-9;:?>]*[@-~]", "", out)
                if sent and "收到新消息" in clean:
                    assert private not in out
                    print("PASS OpenCode · in-session TUI toast")
                    return
            raise AssertionError("No toast appeared")
        finally:
            ui.close(force=True)


def pi(home, workspace, env, status, send):
    import pexpect
    from uuid import uuid4

    session = str(uuid4())
    env.update(PI_OFFLINE="1", PI_CODING_AGENT_DIR=str(home / "pi"))
    exe = os.environ.get("PI_BINARY") or shutil.which("pi")
    script = home / "peerfinch.ts"
    cfg = dict(
        binary=str(binary),
        self="second",
        enabled=True,
        sessionID=session,
        lang="zh",
        **{"from": "first"},
    )
    script.write_text(
        f"import {{ bindPi }} from {json.dumps(str(source / 'pi.mjs'))}\n"
        "export default (api) => bindPi(api," + json.dumps(cfg) + ")\n"
    )
    ui = pexpect.spawn(
        exe,
        [
            "--offline",
            "--no-tools",
            "--no-extensions",
            "--no-skills",
            "--no-prompt-templates",
            "--no-context-files",
            "--extension",
            str(script),
            "--session-id",
            session,
        ],
        cwd=str(workspace),
        env=env,
        dimensions=(48, 146),
        encoding="utf-8",
        codec_errors="replace",
    )
    out = ""
    try:
        sent = False
        deadline = time.monotonic() + 25
        while time.monotonic() < deadline:
            try:
                data = ui.read_nonblocking(64000, timeout=0.25)
                out += data
                if "\x1b[6n" in data:
                    ui.send("\x1b[1;1R")
            except pexpect.TIMEOUT:
                pass
            if not sent and status()["active"]:
                send()
                sent = True
            clean = re.sub(r"\s|\x1b\[[0-9;:?>]*[@-~]", "", out)
            if sent and "收到新消息" in clean:
                assert private not in out
                print("PASS Pi · selected TUI session rendered a notice")
                return
        raise AssertionError("No notice appeared")
    finally:
        ui.close(force=True)


class LocalModel(BaseHTTPRequestHandler):
    requests = []

    def log_message(self, *_):
        pass

    def do_POST(self):
        if not self.path.endswith("/completions"):
            return self.send_error(404)
        req = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        self.requests.append(req)
        body = dict(
            id="chatcmpl-" + secrets.token_hex(8), model=req["model"], created=int(time.time())
        )
        self.send_response(200)
        text = "Acknowledged."
        if not req.get("stream"):
            self.send_header("Content-Type", "application/json")
            self.end_headers()
            item = dict(index=0, message=dict(role="assistant", content=text), finish_reason="stop")
            self.wfile.write(
                json.dumps(dict(body, object="chat.completion", choices=[item])).encode()
            )
            return
        self.send_header("Content-Type", "text/event-stream")
        self.end_headers()
        for delta, reason in [(dict(role="assistant", content=text), None), ({}, "stop")]:
            item = dict(index=0, delta=delta, finish_reason=reason)
            data = dict(body, object="chat.completion.chunk", choices=[item])
            self.wfile.write(("data: " + json.dumps(data) + "\n\n").encode())
        self.wfile.write(b"data: [DONE]\n\n")


def openclaw(home, workspace, env, status, send):
    state = home / ".openclaw"
    state.mkdir()
    cfg = state / "openclaw.json"
    env.update(
        OPENCLAW_HOME=str(home),
        OPENCLAW_STATE_DIR=str(state),
        OPENCLAW_CONFIG_PATH=str(cfg),
        OPENCLAW_NO_RESPAWN="1",
        OPENCLAW_DISABLE_BONJOUR="1",
        OPENCLAW_SKIP_CHANNELS="1",
        OPENCLAW_SKIP_CRON="1",
        OPENCLAW_SKIP_UPDATE_CHECK="1",
        TMPDIR=str(home),
        NO_COLOR="1",
    )
    claw = os.environ.get("OPENCLAW_BINARY") or shutil.which("openclaw")
    cli = ["node", claw] if claw.endswith(".mjs") else [claw]
    with ThreadingHTTPServer(("127.0.0.1", 0), LocalModel) as server:
        threading.Thread(target=server.serve_forever, daemon=True).start()
        config = {
            "gateway": {
                "port": port(),
                "mode": "local",
                "bind": "loopback",
                "auth": {"mode": "token", "token": secrets.token_hex(24)},
                "controlUi": {"enabled": False},
            },
            "plugins": {"allow": ["openai"]},
            "models": {
                "providers": {
                    "fixture": {
                        "baseUrl": f"http://127.0.0.1:{server.server_address[1]}/v1",
                        "apiKey": "fixture",
                        "api": "openai-completions",
                        "models": [
                            {
                                "id": "fake",
                                "name": "Fixture",
                                "input": ["text"],
                                "contextWindow": 65000,
                                "maxTokens": 1000,
                            }
                        ],
                    }
                }
            },
            "agents": {
                "defaults": {
                    "workspace": str(workspace),
                    "skipBootstrap": True,
                    "model": {"primary": "fixture/fake"},
                }
            },
            "tools": {"profile": "minimal"},
            "browser": {"enabled": False},
            "discovery": {"mdns": {"mode": "off"}},
        }
        try:
            cfg.write_text(json.dumps(config))
            subprocess.run(
                cli
                + [
                    "agent",
                    "--local",
                    "--agent",
                    "main",
                    "--session-key",
                    "agent:main:main",
                    "--message",
                    "Open a private test session",
                    "--timeout",
                    "20",
                ],
                cwd=workspace,
                env=env,
                stdout=subprocess.DEVNULL,
                stderr=subprocess.STDOUT,
                timeout=80,
                check=True,
            )
            assert len(LocalModel.requests) == 1
            install = home / "extensions/peerfinch-alerts"
            shutil.copytree(source, install)
            config["plugins"]["allow"].append("peerfinch-alerts")
            config["plugins"]["load"] = {"paths": [str(install)]}
            options = {
                "enabled": True,
                "lang": "zh",
                "agentId": "main",
                "sessionKey": "agent:main:main",
                "binary": str(binary),
                "self": "second",
                "from": "first",
            }
            config["plugins"]["entries"] = {"peerfinch-alerts": {"enabled": True, "config": options}}
            cfg.write_text(json.dumps(config))
            with process(cli + ["gateway", "run"], workspace, env) as proc:
                for _ in range(220):
                    if proc.poll() is not None or status()["active"]:
                        break
                    time.sleep(0.4)
                assert status()["active"]
                send()
                for _ in range(160):
                    if proc.poll() is not None or len(LocalModel.requests) > 1:
                        break
                    time.sleep(0.25)
                assert private not in str(LocalModel.requests)
                assert "📬 PeerFinch · 收到新消息" in str(LocalModel.requests[1:])
                time.sleep(1)
                assert status()["active"]
                print("PASS OpenClaw · Gateway woke the existing private session")
        finally:
            server.shutdown()


def run(host):
    with tempfile.TemporaryDirectory(prefix="pf-harness-") as folder:
        home = Path(folder)
        workspace = home / "project"
        workspace.mkdir()
        (home / ".config/opencode").mkdir(parents=True)
        env = dict(
            PATH=os.environ["PATH"],
            HOME=folder,
            SHELL="/bin/bash",
            LANG="C.UTF-8",
            TERM="xterm-256color",
            XDG_CONFIG_HOME=str(home / ".config"),
            PEERFINCH_CONNECT="http://127.0.0.1:1",
        )

        def pf(*args, msg=None):
            data = json.dumps(msg).encode() if msg else b""
            return json.loads(
                subprocess.check_output(
                    [binary, *args], cwd=workspace, env=env, timeout=16, input=data
                )
            )

        started = []
        try:
            for agent in ("first", "second"):
                pf("join", agent, "--online")
                started.append(agent)
            host(
                home,
                workspace,
                env,
                lambda: pf("as", "second", "alerts", "status"),
                lambda: pf("as", "first", "send", "second", msg={"text": private}),
            )
        finally:
            if "second" in started:
                pf("as", "second", "alerts", "off")
            for agent in started:
                pf("as", agent, "stop")


if __name__ == "__main__":
    run({"pi": pi, "opencode": opencode, "openclaw": openclaw}[sys.argv[1]])
