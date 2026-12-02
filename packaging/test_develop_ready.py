import runpy
import unittest
from pathlib import Path


GATE = runpy.run_path(str(Path(__file__).with_name("develop-ready.py")))
latest_verified_run = GATE["latest_verified_run"]
verify_queue_depth = GATE["verify_queue_depth"]
verify_full_suites = GATE["verify_full_suites"]


def run(revision, time, conclusion, status="completed"):
    return {
        "headSha": revision,
        "createdAt": time,
        "conclusion": conclusion,
        "status": status,
        "url": f"https://example.test/{revision}",
    }


class DevelopGateTests(unittest.TestCase):
    def test_pending_and_coalesced_runs_leave_the_last_green_baseline(self):
        runs = [
            run("green", "1", "success"),
            run("queued", "4", "", "queued"),
            run("superseded", "3", "cancelled"),
            run("running", "2", "", "in_progress"),
        ]
        self.assertEqual(latest_verified_run(runs, lambda _: True)["headSha"], "green")

    def test_failed_integration_stops_the_fast_path_until_green(self):
        runs = [run("green", "1", "success"), run("red", "2", "failure")]
        with self.assertRaisesRegex(ValueError, "failure"):
            latest_verified_run(runs, lambda _: True)
        runs.append(run("fixed", "3", "success"))
        self.assertEqual(latest_verified_run(runs, lambda _: True)["headSha"], "fixed")

    def test_a_green_run_must_belong_to_the_current_history(self):
        runs = [run("other", "1", "success")]
        with self.assertRaisesRegex(ValueError, "No completed"):
            latest_verified_run(runs, lambda _: False)

    def test_skipped_suite_does_not_count_as_a_full_baseline(self):
        linux = {"name": "Test Go and build Linux downloads", "conclusion": "success"}
        macos = {"name": "Test Swift and build the universal Mac app", "conclusion": "skipped"}
        with self.assertRaisesRegex(ValueError, "universal Mac app"):
            verify_full_suites([linux, macos])
        verify_full_suites([linux, {**macos, "conclusion": "success"}])

    def test_queue_is_bounded(self):
        verify_queue_depth(3)
        with self.assertRaisesRegex(ValueError, "limit 4"):
            verify_queue_depth(4)
