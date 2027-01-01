"""python3 tests/compat/patch-context.py PATH_TO_PREVIOUS PATH_TO_CURRENT

Two scripted chats share a disposable login. Every operation runs a new CLI.
Only Git and Python's standard library are required. A temporary Git history is created offline.
"""
from contextlib import contextmanager, nullcontext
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
OLD, NEW = [Path(p).resolve(strict=True) for p in sys.argv[1:]]
search = os.pathsep.join(p for p in os.get_exec_path() if os.path.isabs(p))
GIT = Path(which("git", path=search)).resolve(strict=True)
FILE, OTHER = "重试 [1].js", "重试 1.js"
FILES = {"files": [FILE]}
QUESTION = "Can a retry create a second order?"
FIX = "Is a second order impossible after this fix?"
GAP = dict(verdict="unverified", text="The receipt check is missing.")
BLOCK = dict(verdict="block", text="The first order is saved before checking the receipt.")
PASS = dict(verdict="pass", text="The receipt is now checked first.")
WIDE = "--same-question --nearby"
REQUEST = "patch recheck " + WIDE
READ = "patch read " + WIDE
META = dict(round=2, previous_round=1, fix_round=3, max_lines_each_side=40)
PENDING = dict(state="waiting", round=2, nearby=True, same_question=True, pending_context=META)
A = {"CODEX_THREAD_ID": str(uuid4())}
B = {"CLAUDE_CODE_SESSION_ID": str(uuid4())}


def git(*args):
    return subprocess.check_output([GIT, "--literal-pathspecs", "-c", "core.autocrlf=false",
                                    "-c", "core.hooksPath=" + str(empty), *args],
                                   env=env, cwd=repo, timeout=15)


def stage(value):
    lines = [f"    line {i}" for i in range(101)]
    lines[9], lines[10], lines[50], lines[90], lines[91] = (
        "OUTSIDE_START", "    receipt_guard", "    " + value, "    guard_end", "    OUTSIDE_END")
    (repo / FILE).write_bytes(("\n".join(lines) + "\n").encode())
    git("add", "--", FILE)
    (repo / FILE).write_bytes(b"WORKTREE_ONLY\n")


def call(binary, who, command, body, *, reject=False, approve=True, lose=False):
    args = [binary, *command.split()] + (["--approved"] if approve else [])
    # A read-only stdout makes the OS reject the receipt after a successful save.
    with open(os.devnull, "rb") if lose else nullcontext(subprocess.PIPE) as output:
        proc = subprocess.run(args, input=json.dumps(body).encode(), env={**env, **who}, cwd=repo,
                              stdout=output, stderr=subprocess.PIPE, timeout=35)
    out = (proc.stdout or b"").decode()
    err = proc.stderr.decode()
    assert not any(s in out + err for s in ("OUTSIDE_", "WORKTREE_ONLY", "SIBLING_ONLY", str(root)))
    assert not re.search(r"PF[APR]-|[0-9a-f]{32}|@@ |receipt_guard|重试", err)
    for x in (QUESTION, FIX, GAP["text"], BLOCK["text"], PASS["text"], *A.values(), *B.values()):
        assert x not in err
    if reject or lose:
        assert proc.returncode == 1 and not out and err.strip(), "Expected private refusal of " + command
        if lose:
            assert "write may have succeeded" in err
        return
    assert proc.returncode == 0 and not err, "Unexpected failure of " + command + " " + err
    return json.loads(out)


def start(author, reviewer):
    stage("submit_bug")
    q = call(author, A, "patch ask", dict(FILES, text=QUESTION))
    assert q["state"] == "waiting" and "nearby" not in q
    a = dict(FILES, result_code=q["result_code"])
    b = dict(FILES, review_code=q["review_code"])
    first = call(reviewer, B, "patch read", b)
    check_read(first, "submit_bug", QUESTION, 3)
    receipt = dict(FILES, answer_code=first["answer_code"], **GAP)
    assert call(reviewer, B, "patch reply", receipt) == {"state": "answered"}
    assert call(author, A, "patch result", a) == dict(state="answered", **GAP)
    return a, b, receipt, q["expires_at"]


def check_read(match, value, question, lines):
    assert match["state"] == "match" and match["text"] == question
    assert len(match["changes"]) == 1
    change = match["changes"][0]
    hunk = change["patch"]
    assert change["path"] == FILE and "\n+    " + value + "\n" in hunk
    assert hunk.count("\n ") == lines * 2
    for marker in ("receipt_guard", "guard_end"):
        assert (marker in hunk) == (lines == 40)


def records():
    return {p: p.read_bytes() for p in home.rglob("*.json")}


def erase(a, b):
    code = {"result_code": a["result_code"]}
    assert call(NEW, A, "patch forget", code) == {"state": "forgotten"}
    call(NEW, B, "patch status", b, reject=True)
    call(NEW, B, READ, dict(b, round=2), reject=True)
    assert not records()


def refuse_old(a, b, receipt):
    before = records()
    assert len(before) == 1
    saved = next(iter(before.values())).decode()
    assert not re.search(r"PF[APR]-|@@ |重试|OUTSIDE_|receipt_guard|SIBLING_ONLY|WORKTREE_ONLY", saved)
    for who, cmd, body in [
        (A, "patch status", a), (B, "patch status", b), (A, "patch result", a),
        (A, "patch result", dict(a, round=2)), (A, "patch compare", a),
        (B, "patch next --wait 1", b), (B, "patch read", dict(b, round=2)),
        (B, "patch read --nearby", dict(b, round=2)), (B, "patch reply", receipt),
        (A, "patch recheck", dict(a, round=2, text=FIX)),
        (A, "patch forget", {"result_code": a["result_code"]})]:
        call(OLD, who, cmd, body, reject=True)
    assert before == records(), "Legacy client modified a reserved review"


def scenario(author, reviewer, mode):
    a, b, receipt, expires = start(author, reviewer)
    a2, b2 = dict(a, round=2), dict(b, round=2)
    a3, b3 = dict(a, round=3), dict(b, round=3)
    reserve = dict(PENDING, expires_at=expires)
    call(OLD, A, REQUEST, a2, reject=True)
    call(NEW, A, REQUEST, a2, reject=True, approve=False)
    call(NEW, {"CODEX_THREAD_ID": str(uuid4())}, REQUEST, a2, reject=True)
    call(NEW, A, REQUEST, dict(a2, text=FIX), reject=True)
    if mode == "lose":
        call(NEW, A, REQUEST, a2, lose=True)
        call(NEW, A, REQUEST, a2, reject=True)
    else:
        assert call(NEW, A, REQUEST, a2) == reserve
    status = dict(state="known", round=1, has_answer=True, nearby=False, expires_at=expires,
                  pending_context=META)
    for who, key in ((A, a), (B, b)):
        assert call(NEW, who, "patch status", key) == status
        stranger = {next(iter(who)): str(uuid4())}
        call(NEW, stranger, "patch status", key, reject=True)
        call(NEW, stranger, READ, b2, reject=True)
    assert call(NEW, A, "patch result", a) == dict(state="answered", **GAP)
    assert call(NEW, A, "patch result", a2) == PENDING
    assert call(NEW, B, "patch next --wait 1", b) == dict(
        state="confirm_context", pending_context=META, expires_at=expires)
    assert call(NEW, B, "patch reply", receipt) == {"state": "answered"}
    call(OLD, B, READ, b2, reject=True)
    call(NEW, B, READ, b2, reject=True, approve=False)
    call(NEW, {}, READ, b2, reject=True)
    call(NEW, B, "patch read --nearby", b2, reject=True)
    call(NEW, B, "patch read", b2, reject=True)
    if mode == "forget":
        refuse_old(a, b, receipt)
        assert call(NEW, A, "patch result --wait 1", a2) == PENDING
        erase(a, b)
        return
    if mode == "skip":
        stage("submit_fix")
        assert call(NEW, B, READ, b2) == {"state": "changed"}
        call(NEW, A, "patch recheck", dict(a2, text=FIX), reject=True)
    else:
        if mode == "lose":
            call(NEW, B, READ, b2, lose=True)
            assert call(NEW, B, "patch status", b) == dict(
                state="known", round=2, has_answer=False, nearby=True, same_question=True, expires_at=expires)
        m = call(NEW, B, READ, b2)
        check_read(m, "submit_bug", QUESTION, 40)
        assert m["same_question"] and m["nearby"] and m["round"] == 2
        assert m["answer_code"] != receipt["answer_code"]
        assert call(NEW, B, READ, b2) == m
        call(NEW, B, "patch reply", dict(b2, **receipt), reject=True)
        call(NEW, A, "patch result", a, reject=True)
        reply = dict(b2, answer_code=m["answer_code"], **BLOCK)
        if mode == "lose":
            call(NEW, B, "patch reply", reply, lose=True)
        assert call(NEW, B, "patch reply", reply) == dict(state="answered", round=2)
        assert call(NEW, A, "patch result", a2) == dict(
            state="answered", nearby=True, same_question=True, round=2, **BLOCK)
        if mode == "lose":
            refuse_old(a, b, receipt)
        stage("submit_fix")
        assert call(NEW, A, "patch result", a2) == {"state": "changed"}
    call(NEW, A, "patch recheck --nearby", dict(a3, text=FIX), reject=True)
    assert call(NEW, A, "patch recheck", dict(a3, text=FIX)) == dict(
        state="waiting", round=3, expires_at=expires)
    if mode == "skip":
        stage("submit_bug")
        call(NEW, B, READ, b2, reject=True)
        call(NEW, A, "patch result", a2, reject=True)
        stage("submit_fix")
        refuse_old(a, b, receipt)
        call(NEW, B, "patch next --wait 1", b2, reject=True)
    previous = b if mode == "skip" else b2
    assert call(NEW, B, "patch next --wait 1", previous) == dict(
        state="ready", nearby=False, round=3, expires_at=expires)
    call(NEW, B, READ, b3, reject=True)
    call(NEW, B, "patch read --nearby", b3, reject=True)
    narrow = call(NEW, B, "patch read", b3)
    check_read(narrow, "submit_fix", FIX, 3)
    assert "nearby" not in narrow and "same_question" not in narrow
    answer = dict(b3, answer_code=narrow["answer_code"], **PASS)
    assert call(NEW, B, "patch reply", answer) == dict(state="answered", round=3)
    assert call(NEW, A, "patch result", a3) == dict(state="answered", round=3, **PASS)
    erase(a, b)


def handoff():
    title = "Retry review"
    note = dict(goal=title, context="Check the prior evidence.", next="Try two orders.")
    old = call(OLD, A, "handoff save --here --files", dict(note, files=[FILE, OTHER]))
    new = call(NEW, A, "handoff save --here --files", dict(note, files=[OTHER]))
    before = records()
    (repo / FILE).unlink()
    call(OLD, B, "handoff here --files", FILES, reject=True)
    all_rows = call(OLD, B, "handoff here", {})["choices"]
    assert [item["code"] for item in all_rows] == [new["code"], old["code"]]
    selected = call(NEW, B, "handoff here --files", FILES)
    assert selected["state"] == "found" and selected["choices"] == all_rows[1:]
    assert call(NEW, B, "handoff here --files", {"files": [OTHER]})["choices"] == all_rows
    assert call(NEW, B, "handoff here --files", {"files": [OTHER, FILE]})["choices"] == all_rows[1:]
    assert before == records()


@contextmanager
def isolated(baseline=None):
    global root, home, empty, repo, env
    with TemporaryDirectory(prefix="pf-context-") as tmp:
        root = Path(tmp).resolve()
        home, empty, repo = (root / x for x in ("login", "empty", "project"))
        for folder in (home, empty, repo):
            folder.mkdir(0o700)
        env = dict.fromkeys(("HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "CODEX_HOME",
                             "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME"), str(home))
        env.update({k: os.environ[k] for k in ("SYSTEMROOT", "WINDIR") if k in os.environ})
        env.update(PATH=str(GIT.parent), TEMP=str(root), TMP=str(root), TMPDIR=str(root),
                   PEERFINCH_CONNECT="disabled", PEERFINCH_SERVER="disabled", PEERFINCH_ACCOUNT_ORIGIN="disabled",
                   GIT_CONFIG_NOSYSTEM="1", GIT_CONFIG_GLOBAL=os.devnull, GIT_ATTR_NOSYSTEM="1",
                   GIT_CEILING_DIRECTORIES=str(root), GIT_TERMINAL_PROMPT="0", GIT_ALLOW_PROTOCOL="",
                   GIT_NO_LAZY_FETCH="1")
        git("init", "--quiet", "--template=" + str(empty))
        if baseline is None:
            stage("baseline")
        else:
            (repo / "search.py").write_bytes(baseline.encode())
            git("add", "--", "search.py")
        # Use a real commit in this disposable repository. No hooks, identity lookup or network.
        tree = git("write-tree").decode().strip()
        commit = git("-c", "user.name=Review Fixture", "-c", "user.email=fixture@example.invalid",
                     "-c", "commit.gpgSign=false", "commit-tree", tree, "-m", "Disposable baseline")
        git("update-ref", "HEAD", commit.decode().strip())
        (repo / OTHER).write_bytes(b"SIBLING_ONLY\n")
        git("add", "--", OTHER)
        yield


# Same staged line, two different user-visible outcomes. Only this fixed
# source is executed. No output from a reviewer, Git or the CLI is run.
SEARCH = '''def finish(state, request, result):
    if request {op} state["latest"]:
        return
    state["durations"].append(result["ms"])
    if result.get("error"):
        state["errors"].append(result["error"])
    else:
        state["last_ok"] = result["received_at"]
    state["loading"] = {loading}
    return state
'''
RESPONSES = '''
state = {"latest": 2, "loading": True, "durations": [], "errors": []}
for number in (1, 2):
    finish(state, number, {"ms": number, "received_at": number})
    print(state["loading"])
'''


def search_case(operator):
    files = {"files": ["search.py"]}
    text = "Can an old search response hide the loading indicator before the current one finishes?"
    old = SEARCH.format(op=operator, loading='request != state["latest"]')
    change = SEARCH.format(op=operator, loading="False")

    def run(source):
        return subprocess.check_output([sys.executable, "-IB", "-"], input=(source + RESPONSES).encode(),
                                       cwd=empty, env=env, timeout=15).decode().splitlines()

    with isolated(old):
        assert run(old) == ["True", "False"]
        (repo / "search.py").write_bytes(change.encode())
        git("add", "--", "search.py")
        invitation = call(NEW, A, "patch ask", dict(files, text=text))
        a = dict(files, result_code=invitation["result_code"])
        b = dict(files, review_code=invitation["review_code"])
        first = call(NEW, B, "patch read", b)
        fragment = first["changes"][0]["patch"]
        assert "if request" not in fragment and '+    state["loading"] = False' in fragment
        reply = dict(files, answer_code=first["answer_code"], verdict="unverified", text="Is there an earlier guard?")
        assert call(NEW, B, "patch reply", reply) == {"state": "answered"}
        assert call(NEW, A, "patch result", a)["verdict"] == "unverified"
        request = call(NEW, A, REQUEST, dict(a, round=2))
        assert request["pending_context"] == META
        second = call(NEW, B, READ, dict(b, round=2))
        assert second["text"] == text and second["nearby"] and second["same_question"]
        expanded = second["changes"][0]["patch"]
        assert f'if request {operator} state["latest"]' in expanded
        blocked = operator == ">"
        verdict = "block" if blocked else "pass"
        finding = "Line 2 allows an older request through." if blocked else "Line 2 rejects older requests."
        body = dict(b, answer_code=second["answer_code"], round=2, verdict=verdict, text=finding)
        assert call(NEW, B, "patch reply", body) == dict(state="answered", round=2)
        assert call(NEW, A, "patch result", dict(a, round=2))["verdict"] == verdict
        assert run(change) == (["False", "False"] if blocked else ["True", "False"])
        erase(a, b)
        return fragment


def matrix():
    for author, reviewer, mode in [(OLD, OLD, "forget"), (OLD, NEW, "skip"),
                                   (NEW, OLD, "lose"), (NEW, NEW, "normal")]:
        scenario(author, reviewer, mode)
        print("PASS", "old" if author == OLD else "new", "to",
              "old" if reviewer == OLD else "new", mode, flush=True)
    handoff()
    print("PASS Older CLI rejects handoff here --files. New CLI filters older notes.")


if __name__ == "__main__":
    with isolated():
        matrix()
    assert search_case(">") == search_case("!=")
    print("PASS Same staged hunk. Only the guarded search kept the indicator visible until the second response.")
