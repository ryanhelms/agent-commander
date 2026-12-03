"""Exercise native QA refusal and existing control dispatch without live QA state."""

import contextlib
import importlib.util
from pathlib import Path
import unittest
from unittest.mock import MagicMock, call, patch


SCRIPT = Path(__file__).with_name("native-qa.py")
SPEC = importlib.util.spec_from_file_location("native_qa_guard_test", SCRIPT)
qa = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(qa)


class NativeQAGuardTests(unittest.TestCase):
    def test_build_and_launch_refuse_before_setup(self):
        for action in ("qa-native", "qa-native-build"):
            with self.subTest(action=action), contextlib.ExitStack() as stack:
                stack.enter_context(patch.object(qa.sys, "argv", [str(SCRIPT), action]))
                stack.enter_context(patch.object(qa.os, "umask", side_effect=AssertionError("umask")))
                stack.enter_context(patch.object(Path, "mkdir", side_effect=AssertionError("mkdir")))
                stack.enter_context(patch.object(Path, "open", side_effect=AssertionError("open")))
                for name in ("private_directory", "build", "run", "stop", "status"):
                    stack.enter_context(patch.object(qa, name, side_effect=AssertionError(name)))
                with self.assertRaisesRegex(ValueError, "build and launch are unavailable"):
                    qa.main()

    def test_direct_build_and_launch_refuse_before_effects(self):
        for action in ("build", "run"):
            with self.subTest(action=action), contextlib.ExitStack() as stack:
                for name in ("output", "owned_process", "socket_ready", "launch", "stop", "private_directory"):
                    stack.enter_context(patch.object(qa, name, side_effect=AssertionError(name)))
                stack.enter_context(patch.object(Path, "mkdir", side_effect=AssertionError("mkdir")))
                stack.enter_context(patch.object(Path, "open", side_effect=AssertionError("open")))
                stack.enter_context(patch.object(qa.tempfile, "TemporaryDirectory", side_effect=AssertionError("stage")))
                with self.assertRaisesRegex(ValueError, "build and launch are unavailable"):
                    getattr(qa, action)()

    def test_existing_status_and_stop_dispatch_remain_available(self):
        for action in ("qa-native-status", "qa-native-stop"):
            with self.subTest(action=action), contextlib.ExitStack() as stack:
                stack.enter_context(patch.object(qa.sys, "argv", [str(SCRIPT), action]))
                stack.enter_context(patch.object(qa, "QA", Path("/synthetic/qa")))
                stack.enter_context(patch.object(qa, "SOCKET", Path("/synthetic/api.sock")))
                stack.enter_context(patch.object(qa.os, "umask"))
                stack.enter_context(patch.object(Path, "is_symlink", return_value=False))
                stack.enter_context(patch.object(Path, "mkdir"))
                stack.enter_context(patch.object(qa, "private_directory"))
                stack.enter_context(patch.object(qa, "build", side_effect=AssertionError("build")))
                stack.enter_context(patch.object(qa, "run", side_effect=AssertionError("run")))
                status = stack.enter_context(patch.object(qa, "status"))
                stop = stack.enter_context(patch.object(qa, "stop"))
                lock = MagicMock()
                lock.__enter__.return_value.fileno.return_value = 42
                opened = stack.enter_context(patch.object(Path, "open", return_value=lock))
                flock = stack.enter_context(patch.object(qa.fcntl, "flock"))

                qa.main()

                status.assert_called_once_with()
                if action == "qa-native-status":
                    stop.assert_not_called()
                    opened.assert_not_called()
                    flock.assert_not_called()
                else:
                    self.assertEqual(stop.call_args_list, [
                        call("app", qa.APP_EXECUTABLE), call("service", qa.SERVICE),
                    ])
                    opened.assert_called_once_with("a")
                    flock.assert_called_once_with(lock.__enter__.return_value, qa.fcntl.LOCK_EX)


if __name__ == "__main__":
    unittest.main()
