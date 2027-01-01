"""python3 -I tests/compat/patch-replace.py PATH_TO_V045 PATH_TO_NEW

Offline Git and CLI replay. All approvals, sessions and findings are scripted.
No project or message text is executed. The old client predates --replace-pending.
"""
import json
import os
from pathlib import Path
import re
from shutil import which
import subprocess
import sys
from tempfile import TemporaryDirectory
from uuid import uuid4


if not __debug__ or len(sys.argv) != 3:
    raise SystemExit(__doc__)
OLD, NEW = [Path(arg).resolve(strict=True) for arg in sys.argv[1:]]
SEARCH = os.pathsep.join(p for p in os.get_exec_path() if os.path.isabs(p))
GIT = Path(which("git", path=SEARCH)).resolve(strict=True)
A, B = {"CODEX_THREAD_ID": str(uuid4())}, {"CLAUDE_CODE_SESSION_ID": str(uuid4())}
OTHER = {"CLAUDE_CODE_SESSION_ID": str(uuid4())}
FILE, SIBLING = "库存 [1].py", "库存 1.py"
FILES = dict(files=[FILE])
QUESTION = "Can two lines of three pass with just five in stock?"
CHECK = "Does the corrected order check protect the stock?"
BLOCK = dict(verdict="block", text="Line 10 checks each line separately.")
PASS = dict(verdict="pass", text="Line 10 checks the combined quantity.")
FIRST = "    return all(n <= stock for n in order)"
FIX = "    return sum(order) <= stock"
LAST = "    return 0 < sum(order) <= stock"
REPLACE = "recheck --replace-pending"


def git(*args):
    return subprocess.check_output([GIT, "--literal-pathspecs", "-c", "core.hooksPath=" + str(empty),
                                    "-c", "core.autocrlf=false", *args], env=env, cwd=repo, timeout=15)


def stage(value):
    lines = ["def accepts(stock, order):", "    # CONTEXT_ONLY", *(["    # padding"] * 7), value]
    (repo / FILE).write_bytes(("\n".join(lines) + "\n").encode())
    git("add", "--", FILE)
    (repo / FILE).write_bytes(b"# WORKTREE_ONLY\n")


def call(binary, actor, command, body, *, reject=False, approve=True):
    args = [binary, "patch", *command.split()] + (["--approved"] if approve else [])
    result = subprocess.run(args, env={**env, **actor}, cwd=repo, capture_output=True,
                            input=json.dumps(body).encode(), timeout=30)
    out, err = result.stdout.decode(), result.stderr.decode()
    for marker in ["WORKTREE_ONLY", "SIBLING_ONLY", str(root), *A.values(), *B.values(), *OTHER.values()]:
        assert marker not in out + err
    assert not re.search(r"PF[APR]-|[0-9a-f]{32}|@@ |库存|CONTEXT_ONLY", err)
    if reject:
        assert result.returncode == 1 and not out and err.strip(), "Expected refusal of " + command
        return
    assert result.returncode == 0 and not err, "Unexpected failure of " + command
    return json.loads(out)


def snapshot():
    records = list(home.rglob("*.json"))
    assert len(records) == 1
    data = records[0].read_bytes()
    assert not re.search(r"PF[APR]-|@@ |库存|CONTEXT_ONLY|WORKTREE_ONLY|SIBLING_ONLY", data.decode())
    return data


def run(author, reviewer, nearby, skip):
    scope = " --nearby" if nearby else ""
    wider = {"nearby": True} if nearby else {}
    stage(FIRST)
    first = call(author, A, "ask" + scope + " --invite zh", dict(FILES, text=QUESTION))
    code = re.search("PFP-[0-9a-f]{32}", first["invitation"])[0]
    a = dict(FILES, result_code=first["result_code"])
    b = dict(FILES, review_code=code)
    second = dict(a, round=2, text=CHECK)
    call(NEW, A, REPLACE + scope, second, reject=True)  # nobody has claimed the invitation
    read = call(reviewer, B, "read" + scope, b)
    assert read["text"] == QUESTION and "+" + FIRST in read["changes"][0]["patch"]
    receipt = dict(FILES, answer_code=read["answer_code"], **BLOCK)
    original = snapshot()
    stage(FIX)
    assert call(reviewer, B, "reply", receipt) == {"state": "changed"}
    assert call(author, A, "result", a) == {"state": "changed"}
    for binary in OLD, NEW:
        call(binary, A, "recheck" + scope, second, reject=True)
    call(OLD, A, REPLACE + scope, second, reject=True)
    call(NEW, A, REPLACE + scope, second, approve=False, reject=True)
    call(NEW, A, REPLACE + ("" if nearby else " --nearby"), second, reject=True)
    assert snapshot() == original
    expires = first["expires_at"]
    assert call(NEW, A, REPLACE + scope, second) == dict(state="waiting", round=2, expires_at=expires, **wider)
    call(NEW, A, REPLACE + scope, second, reject=True)
    n, expected = 2, FIX
    if skip:
        stage(LAST)
        n, expected = 3, LAST
        assert call(NEW, A, REPLACE + scope, dict(second, round=n)) == dict(
            state="waiting", round=n, expires_at=expires, **wider)
    waiting = snapshot()
    current_a, current_b = dict(a, round=n), dict(b, round=n)
    stale = dict(current_b, **receipt)
    for binary in OLD, NEW:
        assert call(binary, A, "status", a) == call(binary, B, "status", b) == dict(
            state="known", round=n, has_answer=False, nearby=nearby, expires_at=expires)
        assert call(binary, A, "result", current_a) == dict(state="waiting", round=n)
        call(binary, A, "result", a, reject=True)
        call(binary, B, "read" + scope, b, reject=True)
        call(binary, B, "reply", receipt, reject=True)
        call(binary, B, "reply", stale, reject=True)
        call(binary, B, "read" + scope, current_b, approve=False, reject=True)
        call(binary, B, "read" + ("" if nearby else " --nearby"), current_b, reject=True)
        call(binary, OTHER, "read" + scope, current_b, reject=True)
        if skip:
            call(binary, B, "read" + scope, dict(b, round=2), reject=True)
            call(binary, B, "next --wait 1", b, reject=True)
        assert snapshot() == waiting
    matched = call(reviewer, B, "read" + scope, current_b)
    assert matched["state"] == "match" and matched["text"] == CHECK and matched["round"] == n
    assert matched["answer_code"] != receipt["answer_code"]
    hunk = matched["changes"][0]["patch"]
    assert "+" + expected in hunk and ("CONTEXT_ONLY" in hunk) == nearby
    for binary in OLD, NEW:
        call(binary, B, "reply", stale, reject=True)
    reply = dict(current_b, answer_code=matched["answer_code"], **PASS)
    assert call(reviewer, B, "reply", reply) == dict(state="answered", round=n)
    for binary in OLD, NEW:
        assert call(binary, A, "result", current_a) == dict(state="answered", round=n, **PASS, **wider)
        assert call(binary, A, "compare", current_a)["state"] == "different_files"
    saved = snapshot()
    stage(FIRST)
    assert call(OLD, A, "result", current_a) == {"state": "changed"}
    call(NEW, A, REPLACE + scope, dict(second, round=n+1), reject=True)
    assert snapshot() == saved
    assert call(author, A, "forget", {"result_code": a["result_code"]}) == {"state": "forgotten"}
    assert not list(home.rglob("*.json"))
    print("PASS", "old" if author == OLD else "new", "to", "old" if reviewer == OLD else "new",
          "round", n, "nearby" if nearby else "narrow", flush=True)


with TemporaryDirectory() as folder:
    root = Path(folder).resolve()
    repo, home, empty, temp = (root / part for part in ("project", "home", "empty", "temp"))
    for path in repo, home, empty, temp:
        path.mkdir(mode=0o700)
    env = dict(PATH=str(GIT.parent), GIT_CONFIG_NOSYSTEM="1", GIT_CONFIG_GLOBAL=os.devnull,
               GIT_ALLOW_PROTOCOL="", GIT_NO_LAZY_FETCH="1", GIT_TERMINAL_PROMPT="0", GIT_ATTR_NOSYSTEM="1")
    for key in ("HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME", "XDG_CACHE_HOME",
                "XDG_STATE_HOME", "XDG_DATA_HOME", "XDG_RUNTIME_DIR", "CODEX_HOME", "CLAUDE_CONFIG_DIR"):
        env[key] = str(home)
    for key in ("TMPDIR", "TEMP", "TMP"):
        env[key] = str(temp)
    for key in ("SYSTEMROOT", "WINDIR"):
        if os.environ.get(key):
            env[key] = os.environ[key]
    git("init", "--quiet", "--template=" + str(empty))
    stage("    return False")
    git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid",
        "-c", "commit.gpgSign=false", "commit", "-qm", "Baseline")
    (repo / SIBLING).write_bytes(b"# SIBLING_ONLY\n")
    git("add", "--", SIBLING)
    for original, reader, wide, unread in [(OLD, OLD, False, False), (NEW, OLD, True, True),
                                           (OLD, NEW, True, False), (NEW, NEW, False, True)]:
        run(original, reader, wide, unread)
