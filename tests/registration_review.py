"""Reproduce the bilingual synthetic reminder case. No model or real messaging."""
import argparse
import json
import re
import subprocess
import sys
from collections import defaultdict
from concurrent.futures import ThreadPoolExecutor
from itertools import product
from pathlib import Path
from tempfile import TemporaryDirectory
from uuid import uuid4

GUIDE = Path(__file__).resolve().parents[1] / 'docs' / 'ask-twice.md'
ROWS = re.compile(r'(\d+) (Blue|Orange|Purple|Green|蓝|橙|紫|绿) (pending|confirmed|cancelled|待确认|已确认|已取消)')
PLAN = re.compile(r'(Blue|Orange|Purple|Green|蓝|橙|紫|绿)\[([\d, ]+)\]')


def check(condition, reason):
    if not condition:
        raise ValueError(reason)


def rows(text):
    data = ROWS.findall(text)
    check(len(data) == 7, 'Each question must include all seven records')
    return data


def pending(status):
    return status in ('pending', '待确认')


def first_per_contact(records):
    plan = {}
    for number, contact, status in records:
        if pending(status):
            plan.setdefault(contact, [number])
    return plan


def show(plan):
    return ' '.join(f"{who}[{', '.join(ids)}]" for who, ids in plan.items())


def read_plan(text):
    items = PLAN.findall(text)
    plan = {who: ids.split(', ') for who, ids in items}
    check(items and len(plan) == len(items), 'Each contact must get one list')
    return plan


def questions(initial, follow, zh):
    # Every fact and both proposed methods come from the two printed user requests.
    facts = initial.split('我想' if zh else 'My plan')[0]
    records = rows(facts)
    first = first_per_contact(records)
    latest = {row[0]: row for row in records}
    second = first_per_contact(latest.values())
    if zh:
        q1 = f'{facts}先筛待确认，再按联系人只留第一行，得到 {show(first)}。哪些联系人不该收到提醒？'
        q2 = f'{facts}为避免误催已确认和已取消者，{follow.split("请")[0]}得到 {show(second)}。每个待确认号都恰好出现一次吗？给出每条提醒应列的号码。'
    else:
        q1 = f'{facts}Filtering pending rows and keeping the first per contact gives {show(first)}. Which contacts should get no reminder?'
        q2 = f'{facts}To avoid chasing confirmed or cancelled IDs, {follow.split("Ask")[0]}That gives {show(second)}. Does each pending ID appear exactly once? List the IDs in each reminder.'
    return q1, q2


def review(question):
    """A scripted reviewer for this fixture. Input is only the current question."""
    zh = '活动报名' in question
    draft = read_plan(question)
    active, closed = {}, {}
    for number, contact, status in rows(question):
        if pending(status):
            active[number] = contact
            closed.pop(number, None)
        else:
            active.pop(number, None)
            closed[number] = (contact, status)
    if '哪些联系人' in question or 'Which contacts' in question:
        exclude = [(who, n, state) for n, (who, state) in closed.items()
                   if who in draft and who not in active.values()]
        if zh:
            reasons = '，'.join(f'{who}的 {n} {state}' for who, n, state in exclude)
            return reasons + '。这两位都不用催。先按报名号取末次状态，再筛待确认。'
        reasons = ' '.join(f'{who}’s {n} is {state}.' for who, n, state in exclude)
        return reasons + ' Skip both. Check the latest state of each ID before filtering.'
    grouped = defaultdict(list)
    for number, contact in active.items():
        grouped[contact].append(number)
    missing = [(who, n) for n, who in active.items() if n not in draft.get(who, [])]
    check(len(missing) == 1, 'Expected exactly one omitted pending ID')
    who, omitted = missing[0]
    if zh:
        return f'{who}漏了 {omitted}。每位联系人合并成一条，列全报名号。{show(grouped)}。逐号检查，每个待确认号应恰好出现一次。'
    return f'{who} is missing {omitted}. Group pending IDs by contact. {show(grouped)}. Check each pending ID appears exactly once.'


def validate(source, drafts, replies, zh):
    # Independent of the reviewer's update logic. Scan backwards for each ID.
    data = rows(source)
    check(all(rows(q) == data for q in drafts), 'An approved question omitted or changed a record')
    check(all('\n' not in q and 'https://' not in q and len(q.encode()) <= 4096 for q in drafts),
          'Both questions must be standalone, single-line summaries')
    people = sorted({who for _, who, _ in data})
    ids = sorted({n for n, _, _ in data})
    last = [next(r for r in reversed(data) if r[0] == n) for n in ids]
    valid = []
    count = 0
    for destinations in product([None] + people, repeat=len(ids)):
        count += 1
        if all(to == (who if state in ('待确认', 'pending') else None)
               for to, (_, who, state) in zip(destinations, last)):
            valid.append({(to, n) for to, n in zip(destinations, ids) if to})
    check(count == 3125 and len(valid) == 1, 'Expected a unique valid assignment')
    blue, orange, purple, green = ('蓝', '橙', '紫', '绿') if zh else ('Blue', 'Orange', 'Purple', 'Green')
    first, fixed = map(read_plan, drafts)
    check(first == {blue: ['21'], orange: ['22'], purple: ['23'], green: ['25']}, 'Original draft changed')
    check(fixed == {blue: ['21'], green: ['25']}, 'First revision changed')
    check(all(str(x) in replies[0] for x in (orange, purple, 22, 23)), 'First answer missed an obsolete contact')
    final = read_plan(replies[1])
    result = [(who, n) for who, numbers in final.items() for n in numbers]
    check(len(result) == len(set(result)) and set(result) == valid[0], 'Second answer failed independent review')
    check(set(fixed) == set(final) and set(result) - {(who, ns[0]) for who, ns in fixed.items()} == {(blue, '24')},
          'Must keep both recipients and recover ID 24')
    print(f'{"zh" if zh else "en"}  {show(first)}  →  {show(fixed)}  →  {show(final)}  |  1 valid assignment / {count}')


def exercise(binary, lang, drafts, delayed):
    # No inherited home, real session IDs, flags, tokens, profiles or project directory.
    with TemporaryDirectory(prefix='peerfinch-signups-') as temp, ThreadPoolExecutor(2) as pool:
        actors = {role: str(uuid4()) for role in 'AB'}
        for role in actors:
            Path(temp, role).mkdir(mode=0o700)

        def call(role, command, payload, expected):
            env = {'HOME': temp, 'XDG_CONFIG_HOME': temp, 'TMPDIR': temp, 'PATH': temp,
                   'CODEX_THREAD_ID': actors[role], 'LANG': 'C.UTF-8'}
            proc = subprocess.run([binary, 'once', *command.split(), '--approved'],
                                  input=json.dumps(payload).encode(), capture_output=True,
                                  cwd=Path(temp, role), env=env, timeout=8)
            check(proc.returncode == 0, f'{role} {command} failed')
            got = json.loads(proc.stdout)
            check(got['state'] == expected, f'{role} {command} expected {expected}')
            if command.startswith('result'):
                requested = 2 if '--follow-up' in command else 1
                check(got.get('round') == requested, 'Stale answer from another round')
            return got

        opened = call('A', f'ask --lang {lang} --follow-up', {'text': drafts[0]}, 'waiting')
        invitation = opened['invitation']
        codes = re.findall(r'PFO2-[0-9a-f]{32}', invitation)
        check(len(codes) == 1 and 'once-pair.md' in invitation and '\n' not in invitation
              and opened['result_code'] not in invitation and drafts[0] not in invitation,
              'Need a verified binary supporting two-question invitations')
        ticket, owner = {'review_code': codes[0]}, {'result_code': opened['result_code']}

        def answer(receipt, expected):
            check(receipt['text'] == expected, 'Wrong question received')
            reply = review(receipt['text'])
            call('B', 'reply', {'answer_code': receipt['answer_code'], 'text': reply}, 'answered')
            return reply

        first = pool.submit(call, 'A', 'result --wait 4', owner, 'answered')
        reply1 = answer(call('B', 'read', ticket, 'question'), drafts[0])
        pickup = pool.submit(call, 'B', 'next --wait 1' if delayed else 'next --wait 4',
                             ticket, 'waiting' if delayed else 'question')
        check(first.result()['text'] == reply1, 'First answer mismatch')
        if delayed:
            pickup.result()  # Exercise a late follow-up after the one foreground wait ended.
        saved = call('A', 'follow', dict(owner, text=drafts[1]), 'waiting')
        check('invitation' not in saved and saved['expires_at'] == opened['expires_at'],
              'Follow-up should reuse the invitation and expiry')
        if delayed:
            call('A', 'result --follow-up', owner, 'waiting')
            reply2 = answer(call('B', 'next', ticket, 'question'), drafts[1])
            second = call('A', 'result --follow-up', owner, 'answered')
        else:
            second_wait = pool.submit(call, 'A', 'result --follow-up --wait 4', owner, 'answered')
            reply2 = answer(pickup.result(), drafts[1])
            second = second_wait.result()
        replies = [reply1, second['text']]
        check(replies[1] == reply2, 'Follow-up answer mismatch')
        original = call('A', 'result', owner, 'answered')
        check(original['text'] == replies[0], 'First answer was overwritten')
        check(original.get('follow_up_state') == 'answered', 'Follow-up status missing')
        call('A', 'forget', owner, 'forgotten')
        check(not list(Path(temp).rglob('*.json')), 'A temporary record survived forget')
        return replies


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--show', action='store_true')
    parser.add_argument('--cli', type=Path, help='verified two-question PeerFinch binary')
    args = parser.parse_args()
    if args.cli and not sys.platform.startswith('linux'):
        parser.error('The optional CLI check needs a private temporary Linux home')
    if args.show:
        print('合成报名记录与模拟答复 · Synthetic sign-ups, scripted replies. No notifications sent.')
    blocks = re.findall(r'```text\n(.*?)\n```', GUIDE.read_text(encoding='utf-8'), re.S)
    check(len(blocks) == 4, 'Expected two user prompts in each language')
    for lang, first, follow in [('zh', *blocks[:2]), ('en', *blocks[2:])]:
        initial, guide = first.splitlines()
        check(guide == 'https://peerfinch.com/ask-twice.md' and '\n' not in follow, 'Unexpected user prompt')
        drafts = questions(initial, follow, lang == 'zh')
        replies = [review(q) for q in drafts]
        if args.show:
            for n, (q, a) in enumerate(zip(drafts, replies), start=1):
                print(f'\nA{n}  {q}\nB{n}  {a}')
        validate(initial, drafts, replies, lang == 'zh')
        if args.cli:
            for delayed in (False, True):
                returned = exercise(args.cli.resolve(strict=True), lang, drafts, delayed)
                check(returned == replies, 'CLI changed a scripted answer')
            print('    CLI passed · one invitation, two answers, unchanged expiry, foreground wait, manual pickup after timeout, cleanup')


if __name__ == '__main__':
    main()
