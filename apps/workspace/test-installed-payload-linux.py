"""Exercise installed smoke's pre-launch provenance check using isolated files.
No native GUI outcome is asserted. The synthetic executable writes a marker
only if the smoke wrongly launches an altered payload.
"""
import hashlib
import os
import pathlib
import subprocess
import tarfile
import tempfile
import unittest

SMOKE = pathlib.Path(__file__).with_name("smoke-install-linux.sh").resolve()


class InstalledPayloadTest(unittest.TestCase):
    def test_altered_payload_is_never_launched(self):
        for kind in ("binary", "lib", "launcher", "binary-link", "lib-link"):
            with self.subTest(kind=kind):
                self.check_payload(kind)

    def check_payload(self, kind):
        with tempfile.TemporaryDirectory(prefix="mygo-provenance-") as name:
            root = pathlib.Path(name)
            dist = root / "dist"
            dist.mkdir()
            files = root / "files"
            files.mkdir()
            marker = root / "launched"
            executable = files / "mygo-workspace"
            executable.write_text('#!/bin/sh\nprintf launched > "$MYGO_FIXTURE_MARKER"\nexit 7\n')
            executable.chmod(0o755)
            (files / "libghostty-vt.so").write_bytes(b"synthetic original library\n")
            (files / "copyright").write_text("synthetic notice\n")
            archive = dist / "mygo-workspace-0.1.0-linux-amd64.tar.gz"
            with tarfile.open(archive, "w:gz") as f:
                for item in files.iterdir():
                    f.add(item, arcname=item.name)
            installer = dist / "install.sh"
            # Simulate a successful install whose installed payload is later
            # corrupted/mixed; no real desktop or global installation is touched.
            installer.write_text("""#!/bin/sh
set -eu
app="$HOME/.local/mygo-workspace.app"
mkdir -p "$app" "$HOME/.local/bin" "$XDG_DATA_HOME/applications"
tar -xzf "$1" -C "$app"
ln -s "$app/mygo-workspace" "$HOME/.local/bin/mygo-workspace"
printf '[Desktop Entry]\\n' > "$XDG_DATA_HOME/applications/mygo-workspace.desktop"
case "$MYGO_FIXTURE_CHANGE" in
 binary) printf '\\n# altered payload\\n' >> "$app/mygo-workspace";;
 lib) printf 'different library\\n' >> "$app/libghostty-vt.so";;
 launcher) cp "$app/mygo-workspace" "$app/other"; rm "$HOME/.local/bin/mygo-workspace"; ln -s "$app/other" "$HOME/.local/bin/mygo-workspace";;
 binary-link) mv "$app/mygo-workspace" "$app/other"; ln -s "$app/other" "$app/mygo-workspace";;
 lib-link) mv "$app/libghostty-vt.so" "$app/other-lib"; ln -s "$app/other-lib" "$app/libghostty-vt.so";;
esac
""")
            (dist / "SHA256SUMS").write_text("".join(
                f"{hashlib.sha256(p.read_bytes()).hexdigest()}  {p.name}\n"
                for p in (archive, installer)
            ))
            env = os.environ.copy()
            env.update(
                MYGO_FIXTURE_MARKER=str(marker), MYGO_FIXTURE_CHANGE=kind,
                MYGO_VERIFY_INSTALLED_MODEL="0", MYGO_VERIFY_INSTALLED_TERMINAL="0",
            )
            for key in ("MYGO_XERJ_APP_LIVE_INDEX", "MYGO_XERJ_APP_LIVE_ENDPOINT"):
                env.pop(key, None)
            # Native launcher should never run on these negative fixtures.
            p = subprocess.run(
                ["bash", str(SMOKE), str(dist)], env=env, stdout=subprocess.PIPE,
                stderr=subprocess.STDOUT, text=True, timeout=10,
            )
            self.assertNotEqual(p.returncode, 0, p.stdout)
            self.assertFalse(marker.exists(), f"altered {kind} was executed")
            expected = {
                "launcher": "FAIL: installed launcher does not resolve",
                "binary": "FAIL: installed mygo-workspace does not match",
                "binary-link": "FAIL: installed mygo-workspace does not match",
                "lib": "FAIL: installed libghostty-vt.so does not match",
                "lib-link": "FAIL: installed libghostty-vt.so does not match",
            }
            self.assertIn(expected[kind], p.stdout)
            print(f"PASS: {kind} rejected before launch", flush=True)


if __name__ == "__main__":
    unittest.main()
