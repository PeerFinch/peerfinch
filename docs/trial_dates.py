"""One synthetic report, two input orders. Run with Python 3.9 or later.

A compact reproduction of the test suggested in a PeerFinch exchange.
No model, account, network access or local project is needed. Only the
reporting logic is exercised here. Both instants include their UTC offset.
"""
from datetime import date, datetime, timedelta, timezone
import unittest

SHANGHAI_2026 = timezone(timedelta(hours=8))
DAYS = (date(2026, 5, 10), date(2026, 5, 11))
BEFORE = ("trial", "A", "2026-05-10T15:59:59+00:00")
AFTER = ("trial", "A", "2026-05-10T16:00:01+00:00")


def report(events, *, original=False):
    first = {}
    for kind, user, timestamp in events:
        if kind != "trial":
            continue
        instant = datetime.fromisoformat(timestamp)
        day = instant.astimezone(SHANGHAI_2026).date()
        if original:
            first.setdefault(user, day)
        elif user not in first or day < first[user]:
            first[user] = day
    return tuple(sum(value == day for value in first.values()) for day in DAYS)


class TrialDays(unittest.TestCase):
    def test_one_repeated_event_cannot_reveal_the_bug(self):
        for original in (True, False):
            self.assertEqual(report([BEFORE, BEFORE], original=original), (1, 0))

    def test_first_seen_crosses_midnight_in_one_order(self):
        self.assertEqual(report([BEFORE, AFTER], original=True), (1, 0))
        self.assertEqual(report([AFTER, BEFORE], original=True), (0, 1))

    def test_earliest_trial_wins_in_both_orders(self):
        for pair in ([BEFORE, AFTER], [AFTER, BEFORE]):
            self.assertEqual(report(pair), (1, 0))

    def test_distinct_users_and_other_events(self):
        other = ("trial", "B", AFTER[2])
        noise = ("view", "B", BEFORE[2])
        self.assertEqual(report([noise, AFTER, other, BEFORE, BEFORE]), (1, 1))


if __name__ == "__main__":
    unittest.main()
