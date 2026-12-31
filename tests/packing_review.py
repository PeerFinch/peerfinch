"""Offline replays. Add --recheck for one invitation with PeerFinch v0.43+."""
import argparse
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


def adjacent(stock, order):
    if not order:
        return False
    last = None
    for item, count in order:
        if last != item:
            left = stock.get(item, 0)
            last = item
        if count <= 0 or left < count:
            return False
        left -= count
    return True


def strict_cumulative(stock, order):
    if not order:
        return False
    left = stock.copy()
    for item, count in order:
        if type(count) is not int or count <= 0 or left.get(item, 0) < count:
            return False
        left[item] -= count
    return True


def source(fn):
    return inspect.getsource(fn).replace(fn.__name__, "can_pack", 1).encode("ascii")


def check(ok, message):
    if not ok:
        raise AssertionError(message)


def prove(data, fn, label, *, extended=False):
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
    if extended:
        cases.insert(3, ([("gear", 3), ("box", 1), ("gear", 3)], False))
        cases.extend([([("gear", 0.5)], False), ([("gear", True)], False)])
    results = [fn(stock, order) is expected for order, expected in cases]
    results.append(stock == {"gear": 5, "box": 1})
    failures = [i for i, passed in enumerate(results, 1) if not passed]
    if extended:
        expected = {per_line: [2, 4, 9, 10], cumulative: [9, 10],
                    adjacent: [4, 9, 10], strict_cumulative: []}
        check(len(results) == 11 and failures == expected[fn], f"{label} failed checks {failures}")
        print(f"{label} {sum(results)}/11")
        return
    check(failures == ([2] if fn is per_line else []), f"{label} failed checks {failures}")
    print(f"{label} {sum(results)}/8")


def addition(path, fn):
    lines = source(fn).decode().splitlines(keepends=True)
    hunk = f"@@ -0,0 +1,{len(lines)} @@\n" + "".join("+" + line for line in lines)
    return dict(path=path, status="A", before_mode="000000", after_mode="100644", patch=hunk)


def replay_rounds(file, home, stage, patch, author, reviewer):
    """One local record, two stable scripted chats and three staged revisions."""
    def records(count):
        # No named profile, account or receiver should appear in this private home.
        stores = list(home.rglob("patches-v1"))
        check(len(stores) == 1 and list(stores[0].parent.iterdir()) == stores, "Unexpected profile")
        saved = [p for p in stores[0].iterdir() if p.name != ".lock"]
        check(len(saved) == count and all(p.suffix == ".json" for p in saved), "Unexpected review count")

    question = ("An order can mix and repeat items. Require positive integer quantities. "
                "Reject empty orders, missing items and insufficient stock. "
                "Leave input stock unchanged. Is this safe to ship?")
    rounds = [
        (per_line, "block", "Two lines of one can consume the same last item. Half a unit also passes."),
        (adjacent, "block", "Three gears, a box and three more gears pass with only five gears."),
        (strict_cumulative, "pass", "Two gears, a box and three more gears use exactly five gears."),
    ]
    print("Scripted recheck with one invitation")
    previous = {}
    answers = set()
    for number, (fn, verdict, text) in enumerate(rounds, 1):
        file.write_bytes(source(fn))
        prove(stage(fn), fn, f"Round {number} index", extended=True)
        current = {} if number == 1 else {"round": number}
        if number == 1:
            file.write_bytes(source(cumulative))
            prove(file.read_bytes(), cumulative, "Initial working file", extended=True)
            ask = patch(author, "ask", text=question)
            check(ask["state"] == "waiting", "Expected a fresh review")
            code, review, expiry = ask["result_code"], ask["review_code"], ask["expires_at"]
            invitation = patch(author, "invite", result_code=code, share_paths=True)
            check(len(invitation.splitlines()) == 1 and invitation.count(review) == 1
                  and json.dumps([file.name]) in invitation and code not in invitation,
                  "Expected one invitation with the approved path")
        else:
            old = patch(author, "result", result_code=code, **previous)
            check(old == {"state": "changed"}, "Restaging disclosed an old finding")
            request = dict(result_code=code, text=question, **current)
            patch(author, "recheck", approved=False, refused=True, **request)
            waiting = patch(author, "recheck", **request)
            check(waiting == dict(state="waiting", expires_at=expiry, **current),
                  "Recheck changed the expiry or issued another invitation")
            patch(author, "result", result_code=code, refused=True, **previous)
            patch(reviewer, "read", review_code=review, approved=False, refused=True, **current)

        records(1)
        check(patch(author, "result", result_code=code, **current) == dict(state="waiting", **current),
              "Old answer appeared in the new round")
        read = patch(reviewer, "read", review_code=review, **current)
        answer = read.pop("answer_code")
        check(read == dict(state="match", text=question, changes=[addition(file.name, fn)], **current),
              "Reviewer saw something other than the selected staged revision")
        check(answer not in answers, "Reused answer code")
        reply = dict(verdict=verdict, text=text, **current)
        if number > 1:
            reply["review_code"] = review
            for stale in answers:
                patch(reviewer, "reply", answer_code=stale, refused=True, **reply)
        patch(reviewer, "reply", answer_code=answer, approved=False, refused=True, **reply)
        answers.add(answer)
        sent = patch(reviewer, "reply", answer_code=answer, **reply)
        check(sent == dict(state="answered", **current), "Missing reply")
        result = patch(author, "result", result_code=code, **current)
        check(result == dict(state="answered", verdict=verdict, text=text, **current), "Wrong answer")
        print(f"Scripted reviewer -> {verdict}. {text}")
        previous = current

    def compare(state, content):
        expected = dict(state=state, files=[dict(path=file.name, state=content)], **current)
        check(patch(author, "compare", result_code=code, **current) == expected, "Wrong working version")

    compare("same_files", "same_bytes")
    file.write_bytes(source(per_line))
    compare("different_files", "different_bytes")
    check(patch(author, "result", result_code=code, **current) == result, "Unstaged edit hid staged pass")
    stage(per_line)
    for op in ("result", "compare"):
        check(patch(author, op, result_code=code, **current) == {"state": "changed"}, "Stale pass")
    check(patch(author, "forget", result_code=code) == {"state": "forgotten"}, "Forget failed")
    patch(author, "result", result_code=code, refused=True, **current)
    patch(reviewer, "read", review_code=review, refused=True, **current)
    records(0)
    print("PASS One invitation, original chats and expiry. Working copy same then different.")
    print("PASS Restaging hid the pass. Original result code erased the only review. No receiver.")


def replay(root, binary, git, *, recheck=False):
    repo, home, empty, tmp = (root / name for name in ("repo", "home", "empty", "tmp"))
    for folder in (repo, home, empty, tmp):
        folder.mkdir(mode=0o700)
    path = "packing.py" if recheck else "shipping/packing.py"
    file = repo / path
    file.parent.mkdir(exist_ok=True)
    env = {k: os.environ[k] for k in ("SYSTEMROOT", "WINDIR") if k in os.environ}
    env.update(dict.fromkeys("HOME USERPROFILE APPDATA LOCALAPPDATA CODEX_HOME XDG_CONFIG_HOME "
                             "XDG_DATA_HOME XDG_CACHE_HOME XDG_STATE_HOME".split(), str(home)))
    env.update(PATH=str(git.parent), TMPDIR=str(tmp), TMP=str(tmp), TEMP=str(tmp),
               GIT_CONFIG_NOSYSTEM="1", GIT_CONFIG_GLOBAL=os.devnull, GIT_ATTR_NOSYSTEM="1",
               GIT_CEILING_DIRECTORIES=str(root), GIT_TERMINAL_PROMPT="0", GIT_ALLOW_PROTOCOL="",
               GIT_NO_LAZY_FETCH="1", PEERFINCH_CONNECT="disabled", PEERFINCH_SERVER="disabled",
               PEERFINCH_ACCOUNT_ORIGIN="disabled")
    author = env | {"CODEX_THREAD_ID": str(uuid.uuid4())}
    reviewer_host = "CODEX_THREAD_ID" if recheck else "CLAUDE_CODE_SESSION_ID"
    reviewer = env | {reviewer_host: str(uuid.uuid4())}

    def run_git(*args, data=b""):
        return subprocess.run([git, "--no-pager", "--literal-pathspecs", "-c", "core.fsmonitor=",
                               "-c", f"core.hooksPath={empty}", *args], cwd=repo, env=env,
                              input=data, capture_output=True, timeout=15, check=True).stdout

    def stage(fn):
        data = file.read_bytes()
        check(data == source(fn), "Unexpected working file")
        blob = run_git("hash-object", "-w", "--stdin", data=data).strip().decode("ascii")
        run_git("update-index", "--add", "--cacheinfo", "100644", blob, path)
        staged = run_git("cat-file", "blob", ":" + path)
        check(staged == data, "Unexpected index bytes")
        if not recheck:
            prove(staged, fn, "Index")
        return staged

    def patch(actor, op, *, refused=False, approved=True, share_paths=False, **payload):
        flags = ["--lang", "en"] if op == "invite" else []
        if share_paths:
            flags.append("--share-paths")
        if approved:
            flags.append("--approved")
        if op != "forget":
            payload["files"] = [path]
        result = subprocess.run([binary, "patch", op, *flags], cwd=repo, env=actor,
                                input=json.dumps(payload).encode(), capture_output=True, timeout=30)
        if refused:
            check(result.returncode == 1 and not result.stdout and result.stderr, "Expected refusal")
            return
        hint = " (requires PeerFinch v0.43+)" if op == "recheck" else ""
        check(result.returncode == 0 and not result.stderr, f"patch {op} failed{hint}")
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
        added = addition(path, fn)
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
    if recheck:
        return replay_rounds(file, home, stage, patch, author, reviewer)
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
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--recheck", action="store_true", help="Replay three rounds with PeerFinch v0.43+")
    args = parser.parse_args()
    if not os.environ.get("PEERFINCH_BINARY"):
        raise SystemExit("Set PEERFINCH_BINARY to the trusted local CLI.")
    binary = Path(os.environ["PEERFINCH_BINARY"]).resolve(strict=True)
    git = shutil.which("git", path=os.defpath) if os.name != "nt" else (
        Path(os.environ["ProgramFiles"]) / "Git/cmd/git.exe")
    if not git or not Path(git).is_file():
        raise SystemExit("Install system Git.")
    with tempfile.TemporaryDirectory(prefix="pf-packing-") as directory:
        replay(Path(directory).resolve(), binary, Path(git).resolve(), recheck=args.recheck)
