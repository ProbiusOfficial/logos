#!/usr/bin/env python3
"""Self-tests for the release tooling (stdlib unittest + bsdiff4)."""

import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
MAKE = ROOT / "scripts" / "make-release.py"
PUBLISH = ROOT / "scripts" / "publish-release.py"


class ReleaseToolTests(unittest.TestCase):
    def run_script(self, script, *args):
        proc = subprocess.run([sys.executable, str(script), *args], text=True, capture_output=True)
        if proc.returncode != 0:
            self.fail(f"{script.name} failed:\n{proc.stdout}\n{proc.stderr}")
        return proc.stdout

    def test_manifest_and_incremental_patch_flow(self):
        try:
            import bsdiff4  # noqa: F401
        except ImportError:
            self.skipTest("bsdiff4 not installed")
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            old_exe = root / "old" / "logos.exe"
            new_exe = root / "new" / "logos.exe"
            old_exe.parent.mkdir()
            new_exe.parent.mkdir()
            old_exe.write_bytes(b"Logos-old-binary-" * 200)
            new_exe.write_bytes(b"Logos-new-binary-" * 200 + b"tail")

            out0 = root / "out-0.1.0"
            self.run_script(MAKE, "--version", "0.1.0", "--exe", str(old_exe), "--out", str(out0))
            manifest0 = json.loads((out0 / "manifest.json").read_text(encoding="utf-8"))
            app0 = manifest0["channels"]["windows-amd64"]["app"]
            self.assertEqual(app0["version"], "0.1.0")
            self.assertEqual(app0["patches"], [])
            self.assertTrue((out0 / "SHA256SUMS.txt").is_file())
            self.assertTrue((out0 / "logos.exe").is_file())

            out1 = root / "out-0.1.1"
            self.run_script(
                MAKE, "--version", "0.1.1", "--exe", str(new_exe), "--out", str(out1),
                "--from-version", "0.1.0", "--from-exe", str(old_exe),
                "--prev-manifest", str(out0 / "manifest.json"), "--prev-assets-dir", str(out0),
            )
            manifest1 = json.loads((out1 / "manifest.json").read_text(encoding="utf-8"))
            app1 = manifest1["channels"]["windows-amd64"]["app"]
            self.assertEqual(app1["version"], "0.1.1")
            self.assertEqual(len(app1["patches"]), 1)
            patch = app1["patches"][0]
            self.assertEqual(patch["from"], "0.1.0")
            self.assertEqual(patch["asset"], "logos-0.1.0-to-0.1.1-win64.bsdiff")
            self.assertTrue((out1 / patch["asset"]).is_file())
            self.assertTrue((out1 / "manifest.json").is_file())
            # Patch must be much smaller than the full payload for this fixture.
            self.assertLess(patch["size"], app1["size"])

            # Re-running carries the historical patch forward deterministically.
            out2 = root / "out-0.1.2"
            newer = root / "newer" / "logos.exe"
            newer.parent.mkdir()
            newer.write_bytes(b"Logos-newer-binary-" * 200 + b"tail2")
            # Copy the 0.1.1 patch into the previous asset dir for history reuse.
            prev_dir = root / "prev-assets"
            prev_dir.mkdir()
            (prev_dir / patch["asset"]).write_bytes((out1 / patch["asset"]).read_bytes())
            self.run_script(
                MAKE, "--version", "0.1.2", "--exe", str(newer), "--out", str(out2),
                "--from-version", "0.1.1", "--from-exe", str(new_exe),
                "--prev-manifest", str(out1 / "manifest.json"), "--prev-assets-dir", str(prev_dir),
            )
            app2 = json.loads((out2 / "manifest.json").read_text(encoding="utf-8"))["channels"]["windows-amd64"]["app"]
            self.assertEqual([p["from"] for p in app2["patches"]], ["0.1.0", "0.1.1"])
            self.assertTrue((out2 / patch["asset"]).is_file())
            self.assertTrue((out2 / "logos-0.1.1-to-0.1.2-win64.bsdiff").is_file())

    def test_scripts_compile(self):
        for script in (MAKE, PUBLISH):
            subprocess.run([sys.executable, "-m", "py_compile", str(script)], check=True)


if __name__ == "__main__":
    unittest.main()
