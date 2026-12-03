"""Exercise reload logging with shell functions, never the live app or Makefile."""

import os
from pathlib import Path
import subprocess
import tempfile
import unittest


class DevReloadLoggingTests(unittest.TestCase):
    def test_build_output_stays_out_of_existing_log(self):
        script = Path(__file__).with_name("dev-reload.sh").read_text()
        functions = script[script.index("prebuild() {"):script.index("# Source files that change")]
        harness = r'''set -euo pipefail
say() { printf '%s\n' "$*"; }
notify() { :; }
quit_app() { printf 'quit\n' >> "$TRACE"; }
open() { printf 'open\n' >> "$TRACE"; }
pgrep() { return 0; }
go() { printf 'go\n' >> "$TRACE"; }
swift() { printf 'swift\n' >> "$TRACE"; }
fake_network() { printf 'network-%s\n' "$1" >> "$TRACE"; echo network-event; }
fake_make() {
    if [ "$1" = app ]; then phase=bundle; else phase=prebuild; fi
    printf 'make-%s\n' "$phase" >> "$TRACE"
    printf '%s-stdout-marker\n' "$phase"
    printf '%s-stderr-marker\n' "$phase" >&2
    [ "$FAIL_PHASE" != "$phase" ]
}
''' + functions + '\nreload 0 0\n'
        for phase in ("none", "prebuild", "bundle"):
            with self.subTest(phase=phase):
                log_fd, log_name = tempfile.mkstemp(prefix="ac-reload-log-")
                trace_fd, trace_name = tempfile.mkstemp(prefix="ac-reload-trace-")
                os.close(log_fd)
                os.close(trace_fd)
                self.addCleanup(Path(log_name).unlink, missing_ok=True)
                self.addCleanup(Path(trace_name).unlink, missing_ok=True)
                Path(log_name).write_text("existing-log-marker\n")
                env = os.environ.copy()
                env.pop("BASH_ENV", None)
                env.pop("ENV", None)
                env.update(MAKE="fake_make", TRACE=trace_name, LOG=log_name,
                           FAIL_PHASE=phase, CONFIG="debug", NETWORK_RELOAD="fake_network",
                           APP="/synthetic/app", EXECUTABLE="/synthetic/executable")
                result = subprocess.run(["bash", "-c", harness], env=env, text=True,
                                        capture_output=True, timeout=10)
                self.assertEqual(result.returncode, 0 if phase == "none" else 1,
                                 result.stdout + result.stderr)
                log = Path(log_name).read_text()
                trace = Path(trace_name).read_text().splitlines()
                self.assertTrue(log.startswith("existing-log-marker\n"))
                for marker in ("prebuild-stdout-marker", "prebuild-stderr-marker",
                               "bundle-stdout-marker", "bundle-stderr-marker"):
                    self.assertNotIn(marker, log)
                self.assertIn("prebuild-stdout-marker", result.stdout)
                self.assertIn("prebuild-stderr-marker", result.stderr)
                if phase == "prebuild":
                    self.assertEqual(trace, ["make-prebuild"])
                    self.assertIn("See the terminal output", result.stdout)
                elif phase == "bundle":
                    self.assertEqual(trace, ["make-prebuild", "go", "swift", "quit",
                                             "network-stop", "make-bundle"])
                    self.assertIn("bundle-stdout-marker", result.stdout)
                    self.assertIn("bundle-stderr-marker", result.stderr)
                    self.assertIn("See the terminal output", result.stdout)
                    self.assertIn("network-event", log)
                else:
                    self.assertEqual(trace, ["make-prebuild", "go", "swift", "quit",
                                             "network-stop", "make-bundle", "open", "network-ready"])
                    self.assertIn("bundle-stdout-marker", result.stdout)
                    self.assertIn("bundle-stderr-marker", result.stderr)
                    self.assertIn("network-event", log)
                    self.assertIn("=== reloaded in", log)


if __name__ == "__main__":
    unittest.main()
