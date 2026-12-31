"""Offline replay. Two scripted chats use real Git and PeerFinch commands."""
import inspect
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import uuid


def per_line(stock, order):
    if not order:
        return False
    for item, count in order:
        if count <= 0 or stock.get(item, 0) < count:
            return False
    return True


def cumulative(stock, order):
    if not order:
        return False
    left = stock.copy()
    for item, count in order:
        if count <= 0 or left.get(item, 0) < count:
            return False
        left[item] -= count
    return True


def source(fn):
    return inspect.getsource(fn).replace(fn.__name__, "can_pack", 1).encode("ascii")


def check(ok, message):
    if not ok:
        raise AssertionError(message)


def prove(data, fn, label):
    # Only run our own functions. Neither Git output nor a working file is code here.
    check(data == source(fn), f"{label} source mismatch")
    stock = {"gear": 5, "box": 1}
    cases = [
        ([("gear", 4)], True),
        ([("gear", 3), ("gear", 3)], False),
        ([("gear", 2), ("box", 1), ("gear", 3)], True),
        ([("gear", 5), ("box", 2)], False),
        ([("gear", 0)], False),
        ([("bad", 1)], False),
        ([], False),
    ]
    results = [fn(stock, order) is expected for order, expected in cases]
    results.append(stock == {"gear": 5, "box": 1})
    failures = [i for i, passed in enumerate(results, 1) if not passed]
    check(failures == ([2] if fn is per_line else []), f"{label} failed checks {failures}")
    print(f"{label} {sum(results)}/8")


def replay(root, binary, git):
    repo, home, empty, tmp = (root / name for name in ("repo", "home", "empty", "tmp"))
    for folder in (repo, home, empty, tmp):
        folder.mkdir(mode=0o700)
    path = "shipping/packing.py"
    file = repo / path
    file.parent.mkdir()
    env = {k: os.environ[k] for k in ("SYSTEMROOT", "WINDIR") if k in os.environ}
    env.update(dict.fromkeys("HOME USERPROFILE APPDATA LOCALAPPDATA CODEX_HOME XDG_CONFIG_HOME "
                             "XDG_DATA_HOME XDG_CACHE_HOME XDG_STATE_HOME".split(), str(home)))
    env.update(PATH=str(git.parent), TMPDIR=str(tmp), TMP=str(tmp), TEMP=str(tmp),
               GIT_CONFIG_NOSYSTEM="1", GIT_CONFIG_GLOBAL=os.devnull, GIT_ATTR_NOSYSTEM="1",
               GIT_CEILING_DIRECTORIES=str(root), GIT_TERMINAL_PROMPT="0", GIT_ALLOW_PROTOCOL="",
               GIT_NO_LAZY_FETCH="1", PEERFINCH_CONNECT="disabled", PEERFINCH_SERVER="disabled",
               PEERFINCH_ACCOUNT_ORIGIN="disabled")
    author = env | {"CODEX_THREAD_ID": str(uuid.uuid4())}
    reviewer = env | {"CLAUDE_CODE_SESSION_ID": str(uuid.uuid4())}

    def run_git(*args, data=b""):
        return subprocess.run([git, "--no-pager", "--literal-pathspecs", "-c", "core.fsmonitor=",
                               "-c", f"core.hooksPath={empty}", *args], cwd=repo, env=env,
                              input=data, capture_output=True, timeout=15, check=True).stdout

    def stage(fn):
        data = file.read_bytes()
        check(data == source(fn), "Unexpected working file")
        blob = run_git("hash-object", "-w", "--stdin", data=data).strip().decode("ascii")
        run_git("update-index", "--add", "--cacheinfo", "100644", blob, path)
        prove(run_git("cat-file", "blob", ":" + path), fn, "Index")

    def patch(actor, op, *, refused=False, **payload):
        flags = ["--lang", "en"] if op == "invite" else []
        if op != "forget":
            payload["files"] = [path]
        result = subprocess.run([binary, "patch", op, *flags, "--approved"], cwd=repo, env=actor,
                                input=json.dumps(payload).encode(), capture_output=True, timeout=30)
        if refused:
            check(result.returncode == 1 and not result.stdout and result.stderr, "Expected refusal")
            return
        check(result.returncode == 0 and not result.stderr, f"patch {op} failed")
        return result.stdout.decode() if op == "invite" else json.loads(result.stdout)

    def review(fn, verdict, text):
        question = ("An order can repeat items. Stock and quantities are integers. Reject empty "
                    "orders, missing items, nonpositive quantities and insufficient stock. "
                    "Leave stock unchanged. Is this safe to ship?")
        ask = patch(author, "ask", text=question)
        check(ask["state"] == "waiting", "Expected an open review")
        code = ask["result_code"]
        invite = patch(author, "invite", result_code=code)
        check(ask["review_code"] in invite and code not in invite and path not in invite, "Bad invite")
        read = patch(reviewer, "read", review_code=ask["review_code"])
        answer = read.pop("answer_code")
        lines = source(fn).decode().splitlines(keepends=True)
        hunk = f"@@ -0,0 +1,{len(lines)} @@\n" + "".join("+" + line for line in lines)
        added = dict(path=path, status="A", before_mode="000000", after_mode="100644", patch=hunk)
        check(read == dict(state="match", text=question, changes=[added]), "Unexpected review input")
        reply = patch(reviewer, "reply", answer_code=answer, verdict=verdict, text=text)
        check(reply == {"state": "answered"}, "Reply failed")
        result = patch(author, "result", result_code=code)
        check(result == dict(state="answered", verdict=verdict, text=text), "Unexpected verdict")
        print(f"Scripted reviewer -> {verdict}. {text}")
        return code

    def stale():
        check(patch(author, "result", result_code=first) == {"state": "changed"}, "Stale verdict")

    run_git("init", "--quiet", f"--template={empty}")
    file.write_bytes(source(per_line))
    stage(per_line)
    file.write_bytes(source(cumulative))
    prove(file.read_bytes(), cumulative, "Working file")
    first = review(per_line, "block", "With five gears in stock, two lines of three are both accepted.")
    stage(cumulative)
    stale()
    second = review(cumulative, "pass", "The second line sees only two gears left. Original stock stays intact.")
    stale()
    for code in (first, second):
        check(patch(author, "forget", result_code=code) == {"state": "forgotten"}, "Forget failed")
        patch(author, "result", result_code=code, refused=True)
    print("PASS The old result stayed changed. Both forgotten results were refused.")


if __name__ == "__main__":
    if not os.environ.get("PEERFINCH_BINARY"):
        raise SystemExit("Set PEERFINCH_BINARY to the trusted local CLI.")
    binary = Path(os.environ["PEERFINCH_BINARY"]).resolve(strict=True)
    git = shutil.which("git", path=os.defpath) if os.name != "nt" else (
        Path(os.environ["ProgramFiles"]) / "Git/cmd/git.exe")
    if not git or not Path(git).is_file():
        raise SystemExit("Install system Git.")
    with tempfile.TemporaryDirectory(prefix="pf-packing-") as directory:
        replay(Path(directory).resolve(), binary, Path(git).resolve())
