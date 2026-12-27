#!/usr/bin/env python3
"""Regression checks for the real-model job's GitHub Actions wiring.

This uses only the Python standard library available on GitHub hosted Ubuntu
runners. It complements, but does not replace, hosted execution.
"""
from pathlib import Path
import sys

WORKFLOW = Path(__file__).resolve().parents[2] / ".github" / "workflows" / "workspace-distribution.yml"
DIAGNOSTICS_BRANCH = "ci/mygo-real-model-diagnostics-20261204"
MODEL_BRANCH = "fix/workspace-model-endpoint-port"
STACKED_BRANCH = "feat/workspace-provider-inference-check-stacked-20261204"
RETRIEVAL_BRANCH = "test/xerj-retrieval-quality-20261205"
ARTIFACT_BRANCH = "feat/preview-artifact-offline-verifier-20261207"
MIGRATION_BRANCH = "feat/xerj-offline-migration-preflight-20261207"
GITHUB_SHA_EXPRESSION = "EXPECTED_SHA: $" + "{{ github.sha }}"


def fail(message: str) -> None:
    print(f"FAIL: {message}", file=sys.stderr)
    raise SystemExit(1)


def job_block(lines: list[str], name: str) -> list[str]:
    marker = f"  {name}:"
    try:
        start = lines.index(marker)
    except ValueError:
        fail(f"missing job {name}")
    end = next(
        (i for i in range(start + 1, len(lines))
         if lines[i].startswith("  ") and not lines[i].startswith("    ") and lines[i].endswith(":")),
        len(lines),
    )
    return lines[start:end]


def check_installed_search_lanes(lines: list[str]) -> None:
    gate = '          if [[ "$MYGO_VERIFY_INSTALLED_SEARCH" == true ]]; then'
    runner = 'xvfb-run -a dbus-run-session -- bash '
    search = 'apps/workspace/smoke-search-xerj-linux.sh bash '
    install = 'apps/workspace/smoke-install-linux.sh '
    lanes = (
        ('Verify installed user application', 'NO_AT_BRIDGE=0 ',
         'apps/workspace/cmd/mygo/dist/linux-amd64'),
        ('Verify apt-installed application', 'MYGO_XERJ_SEARCH_KEYBOARD=1 NO_AT_BRIDGE=0 ',
         '"${deb%/*}" --deb-installed'),
    )
    if lines.count(gate) != len(lanes):
        fail('installed Search gate must cover exactly the two package lanes')
    for name, prefix, args in lanes:
        marker = f'      - name: {name}'
        starts = [i for i, line in enumerate(lines) if line == marker]
        if len(starts) != 1:
            fail(f'missing or duplicate installed acceptance step: {name}')
        start = starts[0]
        end = next((i for i in range(start + 1, len(lines))
                    if lines[i].startswith('      - ')), len(lines))
        step = lines[start + 1:end]
        if any(line.startswith(('        if:', '        continue-on-error:')) for line in step):
            fail(f'installed acceptance step must not be skipped or ignore failure: {name}')
        if step.count(gate) != 1:
            fail(f'missing or duplicate installed Search gate in {name}')
        for required in (
            '          export MYGO_WORKSPACE_RECOVERY_TEST_BINARY="$RUNNER_TEMP/mygo-recovery-test"',
            '          test -x "$MYGO_WORKSPACE_RECOVERY_TEST_BINARY"',
        ):
            if step.count(required) != 1 or step.index(required) >= step.index(gate):
                fail(f'installed recovery fixture omitted before launch in {name}: {required}')
        expected = [gate, '            ' + prefix + runner + search + install + args,
                    '          else', '            ' + runner + install + args, '          fi']
        index = step.index(gate)
        if step[index:index + len(expected)] != expected:
            fail(f'installed Search command or fallback mismatch in {name}')

        if name == 'Verify apt-installed application':
            # Native tests must execute before removal, then assert both the
            # package database and every package-owned installation surface.
            removal = [
                '          sudo apt-get remove -y mygo-workspace',
                '          trap - EXIT',
                """          case "$(dpkg-query -W -f='${db:Status-Status}' mygo-workspace 2>/dev/null || true)" in""",
                "            ''|not-installed) ;;",
                "            *) echo 'FAIL: package remains in the installed database' >&2; exit 1 ;;",
                '          esac',
                '          for path in /usr/bin/mygo-workspace /opt/mygo-workspace /usr/share/doc/mygo-workspace /usr/share/applications/mygo-workspace.desktop; do',
                '            if [[ -e "$path" || -L "$path" ]]; then',
                '              echo "FAIL: apt removal left $path" >&2',
                '              exit 1',
                '            fi',
                '          done',
                "          echo 'PASS: apt removal cleaned up the package, launcher, bundle, documentation and desktop entry'",
            ]
            if step[index + len(expected):] != removal:
                fail('apt removal and complete cleanup assertions must follow native acceptance')


def check_windows_cross_target(workspace):
    windows_step = "      - name: Cross-check Windows AMD64 Workspace and XERJ tests"
    expected_windows_step = [
        windows_step,
        "        env:",
        "          GOOS: windows",
        "          GOARCH: amd64",
        "          CGO_ENABLED: '0'",
        "        run: |",
        "          set -euo pipefail",
        "          go vet ./apps/workspace/... ./plugins/xerj ./plugins/terminal/...",
        '          go test -c -o "$RUNNER_TEMP/mygo-xerj-windows-amd64.test.exe" ./plugins/xerj',
        '          test -s "$RUNNER_TEMP/mygo-xerj-windows-amd64.test.exe"',
    ]
    if workspace.count(windows_step) != 1:
        fail("Workspace Gate Windows cross-target regression missing or duplicated")
    windows_index = workspace.index(windows_step)
    if (workspace[windows_index:windows_index+len(expected_windows_step)] != expected_windows_step or
            workspace[windows_index+len(expected_windows_step):windows_index+len(expected_windows_step)+1] != [
                "      - name: XERJ adapter and native search example gate"] or
            workspace[windows_index-1:windows_index] != ["          bun run build"]):
        fail("Windows cross-target vet and test compilation must run after JS build without skipping failures")


def check_windows_installer_lane(lines, evidence_branch):
    if lines.count("  windows-installer-native:") != 1:
        fail("native Windows diagnostic job missing or duplicated")
    lane = job_block(lines, "windows-installer-native")
    condition = ("    if: github.event_name == 'workflow_dispatch' && "
                 f"github.ref == 'refs/heads/{evidence_branch}'")
    if [line for line in lane if line.lstrip().startswith("if:")] != [condition, "        if: always()"]:
        fail("native Windows diagnostics must be restricted to exact manual evidence ref")
    if any(line.lstrip().startswith(("continue-on-error:", "strategy:")) for line in lane):
        fail("native Windows diagnostics must not suppress failures or vary the runner")
    required = [
        "    runs-on: windows-latest",
        "      GOTOOLCHAIN: local",
        "      CGO_ENABLED: '0'",
        "        shell: bash",
        "          ref: ${{ github.sha }}",
        "          persist-credentials: false",
        "          EXPECTED_SHA: ${{ github.sha }}",
        '          test "$(git rev-parse HEAD)" = "$EXPECTED_SHA"',
        "          go-version: '1.27.4'",
        "          bun-version-file: .bun-version",
        '          test "$RUNNER_OS" = Windows',
        '          test "$RUNNER_ARCH" = X64',
        '          test "$(go env GOOS)" = windows',
        '          test "$(go env GOARCH)" = amd64',
        '          test "$(go env GOVERSION)" = go1.27.4',
        "          go mod download",
        "          go mod verify",
        "          bun install --frozen-lockfile",
        "          bun run build",
        "      - name: Require native installer lifecycle fixtures",
        "        run: |",
        "          set -euo pipefail",
        "          go test -json -count=1 -timeout=10m -run '^(TestWindowsInstaller|TestWindowsInstallerDisplayName|TestWindowsInstallerSharedFolder)$' ./cmd/mygo | tee \"$RUNNER_TEMP/windows-installer-tests.jsonl\"",
        '          python apps/workspace/check-required-go-tests.py "$RUNNER_TEMP/windows-installer-tests.jsonl" \\',
        "            github.com/egoist/mygo/cmd/mygo::TestWindowsInstaller \\",
        "            github.com/egoist/mygo/cmd/mygo::TestWindowsInstallerDisplayName \\",
        "            github.com/egoist/mygo/cmd/mygo::TestWindowsInstallerSharedFolder",
        "      - name: Build unsigned Workspace NSIS candidate",
        "        run: |",
        "          set -euo pipefail",
        "          go run ./cmd/mygo build -platform windows/amd64 apps/workspace/cmd/mygo",
        "          setup=apps/workspace/cmd/mygo/dist/windows-amd64/mygo-workspace-setup-0.1.0-amd64.exe",
        '          test -s "$setup"',
        '          sha256sum "$setup"',
    ]
    cursor = 0
    for line in required[:19]:
        if lane.count(line) != 1 or line not in lane[cursor:]:
            fail(f"native Windows diagnostics missing or out of order: {line}")
        cursor = lane.index(line) + 1
    artifact_tail = [
        "      - name: Stage unsigned Windows diagnostic artifact",
        "        run: |",
        "          set -euo pipefail",
        "          setup=apps/workspace/cmd/mygo/dist/windows-amd64/mygo-workspace-setup-0.1.0-amd64.exe",
        "          candidate=\"$RUNNER_TEMP/mygo-windows-installer-candidate\"",
        "          test -s \"$setup\"",
        "          test -s \"$RUNNER_TEMP/windows-installer-tests.jsonl\"",
        "          mkdir \"$candidate\"",
        "          cp \"$setup\" \"$candidate/\"",
        "          cp \"$RUNNER_TEMP/windows-installer-tests.jsonl\" \"$candidate/\"",
        "          {",
        "            printf 'commit=%s\\n' \"$(git rev-parse HEAD)\"",
        "            printf 'tree=%s\\n' \"$(git rev-parse 'HEAD^{tree}')\"",
        "            printf 'run_id=%s\\nrun_attempt=%s\\n' \"$GITHUB_RUN_ID\" \"$GITHUB_RUN_ATTEMPT\"",
        "            printf 'toolchain=%s\\n' \"$(go version)\"",
        "            printf 'scope=unsigned diagnostic; generic installer fixtures only; Workspace native launch unverified\\n'",
        "          } > \"$candidate/SOURCE-PROVENANCE.txt\"",
        "          (",
        "            cd \"$candidate\"",
        "            sha256sum mygo-workspace-setup-0.1.0-amd64.exe windows-installer-tests.jsonl SOURCE-PROVENANCE.txt > SHA256SUMS",
        "            sha256sum -c SHA256SUMS",
        "          )",
        "      - name: Upload unsigned Windows diagnostic candidate (not a release)",
        "        uses: actions/upload-artifact@v4",
        "        with:",
        "          name: mygo-windows-installer-diagnostic-${{ github.sha }}-${{ github.run_attempt }}",
        "          path: ${{ runner.temp }}/mygo-windows-installer-candidate/",
        "          if-no-files-found: error",
        "          retention-days: 7",
        "      - name: Retain native installer fixture log",
        "        if: always()",
        "        uses: actions/upload-artifact@v4",
        "        with:",
        "          name: mygo-windows-installer-log-${{ github.sha }}-${{ github.run_attempt }}",
        "          path: ${{ runner.temp }}/windows-installer-tests.jsonl",
        "          if-no-files-found: warn",
        "          retention-days: 7",
    ]
    start = lane.index(required[19]) if required[19] in lane else -1
    if start < cursor or lane[start:] != required[19:] + artifact_tail:
        fail("native installer fixtures, Workspace NSIS build and diagnostic artifact retention must execute exactly as required")

def main() -> None:
    if not WORKFLOW.is_file():
        fail(f"workflow file not found: {WORKFLOW}")
    lines = WORKFLOW.read_text(encoding="utf-8").splitlines()

    if "  workflow_dispatch:" not in lines:
        fail("manual workflow dispatch trigger is missing")
    try:
        push_start = lines.index("  push:")
    except ValueError:
        fail("push trigger is missing")
    push_branches = next(
        (line for line in lines[push_start + 1:] if line.strip().startswith("branches:")),
        "",
    )
    if DIAGNOSTICS_BRANCH not in push_branches:
        fail("diagnostics branch is not included in push triggers")
    try:
        pull_request_start = lines.index("  pull_request:")
    except ValueError:
        fail("pull_request trigger is missing")
    pull_request_branches = next(
        (line for line in lines[pull_request_start + 1:] if line.strip().startswith("branches:")),
        "",
    )
    if DIAGNOSTICS_BRANCH not in pull_request_branches:
        fail("diagnostics branch is not included as a stacked PR base")
    if STACKED_BRANCH not in pull_request_branches:
        fail("provider branch is not included as retrieval PR base")
    if ARTIFACT_BRANCH not in pull_request_branches:
        fail("artifact verifier branch is not included as migration PR base")
    gate_path = WORKFLOW.with_name("workspace-gate.yml")
    gate_lines = gate_path.read_text(encoding="utf-8").splitlines()
    gate_pr = gate_lines.index("  pull_request:")
    if any(branch not in gate_lines[gate_pr + 1] for branch in (
            DIAGNOSTICS_BRANCH, STACKED_BRANCH, ARTIFACT_BRANCH, MIGRATION_BRANCH)):
        fail("Workspace Gate omits a stacked PR base")
    evidence_branch = "fix/go-evidence-lifecycle-20261207"
    expected_evidence_gate = (
        "    if: github.event_name != 'pull_request' || "
        f"github.base_ref != '{MIGRATION_BRANCH}' || "
        f"(github.head_ref == '{evidence_branch}' && "
        "github.event.pull_request.head.repo.full_name == github.repository)"
    )
    workspace = job_block(gate_lines, "workspace-linux")
    check_windows_cross_target(workspace)
    check_windows_installer_lane(gate_lines, evidence_branch)
    if workspace.count(expected_evidence_gate) != 1:
        fail("Workspace Gate must restrict migration-base PRs to the exact evidence candidate")
    evidence_step = "      - name: Test required Go evidence checker"
    if workspace.count(evidence_step) != 1:
        fail("Workspace Gate evidence regression missing or duplicated")
    evidence_index = workspace.index(evidence_step)
    if workspace[evidence_index+1:evidence_index+2] != [
            "        run: python3 -B apps/workspace/test-check-required-go-tests.py"]:
        fail("Workspace Gate evidence regression must run unconditionally")

    wiring_step = "      - name: Test real-model workflow wiring"
    if workspace.count(wiring_step) != 1:
        fail("Workspace Gate must execute its own wiring regression")
    wiring_index = workspace.index(wiring_step)
    if (wiring_index <= evidence_index or
            workspace[wiring_index+1:wiring_index+3] != [
                "        run: python3 apps/workspace/test-real-model-workflow-wiring.py",
                "      - uses: actions/setup-go@v6"]):
        fail("Workspace Gate wiring regression must run before toolchain setup")

    installed_step = "      - name: Test Search on a pinned installed XERJ"
    expected_installed_gate = (
        "        if: github.event_name == 'pull_request'"
        " || github.ref == 'refs/heads/test/workspace-search-entry'"
        " || github.ref == 'refs/heads/main'"
        " || github.ref == 'refs/heads/fix/workspace-model-endpoint-port'"
        " || (github.event_name == 'workflow_dispatch' && "
        f"github.ref == 'refs/heads/{evidence_branch}')"
    )
    if workspace.count(installed_step) != 1:
        fail("Workspace Gate installed Search regression missing or duplicated")
    installed_index = workspace.index(installed_step)
    if workspace[installed_index+1:installed_index+4] != [
            expected_installed_gate,
            "        run: xvfb-run -a dbus-run-session -- bash apps/workspace/smoke-search-xerj-linux.sh",
            "      - name: Race detection"]:
        fail("Workspace Gate installed Search must cover exact evidence manual dispatch")

    linux = job_block(lines, "linux-amd64")
    if MIGRATION_BRANCH not in pull_request_branches:
        fail("Workspace Distribution omits the final evidence PR base")
    if [line for line in linux if line.startswith("    if:")] != [expected_evidence_gate]:
        fail("Workspace Distribution must restrict migration-base PRs to the exact same-repository evidence candidate")
    for path in ("apps/workspace/verify-cloud.sh", "apps/workspace/verify-cloud-test.sh"):
        if f"      - '{path}'" not in lines:
            fail(f"Workspace Distribution PR path filter omits {path}")
    real = job_block(lines, "real-model-linux-amd64")
    real_text = "\n".join(real)
    linux_text = "\n".join(linux)

    # Exact manual migration diagnostics must exercise installed Search in
    # both package formats without broadening Preview upload authorization.
    installed_search_condition = (
        "MYGO_VERIFY_INSTALLED_SEARCH: ${{ github.event_name == 'pull_request'"
        " || github.ref == 'refs/heads/main'"
        " || github.ref == 'refs/heads/test/workspace-installed-search'"
        " || github.ref == 'refs/heads/fix/workspace-model-endpoint-port'"
        " || (github.event_name == 'workflow_dispatch' && "
        f"(github.ref == 'refs/heads/{MIGRATION_BRANCH}' || "
        f"github.ref == 'refs/heads/{evidence_branch}')) }}}}"
    )
    if [line.strip() for line in linux if line.strip().startswith(
            "MYGO_VERIFY_INSTALLED_SEARCH:")] != [installed_search_condition]:
        fail("installed Search gate must cover exact migration and evidence manual dispatch")
    check_installed_search_lanes(linux)
    recovery_build = '        run: CGO_ENABLED=1 go test -race -c -o "$RUNNER_TEMP/mygo-recovery-test" ./plugins/xerj'
    if linux.count(recovery_build) != 1 or linux.index(recovery_build) > linux.index('      - name: Verify installed user application'):
        fail("installed recovery fixture must be built before package acceptance")
    install_text = (WORKFLOW.parents[2] / "apps/workspace/smoke-install-linux.sh").read_text(encoding="utf-8")
    for required in (
        'MYGO_XERJ_WORKSPACE_BINARY="$launcher"',
        "-test.run '^TestWorkspaceRecoveryCommandColdFixture$'",
        'headless Workspace recovery cold fixture: 6 refusals, exact reconciliation, historical bytes and cold roots unchanged',
        'PASS: installed launcher cold recovery command verified',
    ):
        if required not in install_text:
            fail(f"installed recovery evidence missing: {required}")

    # Both Preview artifact steps must authorize the same exact candidate set.
    expected_preview_condition = (
        "if: ${{ success() && ((github.event_name == 'pull_request' && ("
        "github.head_ref == 'test/workspace-installed-search' || "
        "github.head_ref == 'fix/workspace-model-endpoint-port'"
        " || (github.head_ref == 'ci/mygo-real-model-diagnostics-20261204' && "
        "github.base_ref == 'main')"
        " || (github.head_ref == 'feat/workspace-provider-inference-check-stacked-20261204' && "
        "github.base_ref == 'ci/mygo-real-model-diagnostics-20261204')"
        " || (github.head_ref == 'test/xerj-retrieval-quality-20261205' && "
        "github.base_ref == 'feat/workspace-provider-inference-check-stacked-20261204')"
        ") && github.event.pull_request.head.repo.full_name == github.repository) || "
        "((github.event_name == 'push' || github.event_name == 'workflow_dispatch') && "
        "(github.ref == 'refs/heads/test/workspace-installed-search' || "
        "github.ref == 'refs/heads/fix/workspace-model-endpoint-port'))) }}"
    )
    for step in (
        "Record verified Preview candidate provenance",
        "Upload Preview candidate for manual acceptance (not a release)",
    ):
        index = next((i for i, line in enumerate(linux) if line.strip() == f"- name: {step}"), -1)
        if index < 0 or index + 1 >= len(linux) or linux[index + 1].strip() != expected_preview_condition:
            fail(f"Preview artifact step has unexpected candidate condition: {step}")
    for required in (
        'git rev-parse HEAD^1',
        'git rev-parse HEAD^2',
        'sha256sum PREVIEW-PROVENANCE.txt >> SHA256SUMS',
    ):
        if required not in linux_text:
            fail(f"Preview artifact provenance missing {required}")

    condition = next((line.strip()[4:].strip() for line in real if line.strip().startswith("if:")), "")
    if not condition:
        fail("real-model job has no explicit execution condition")
    if "github.event_name == 'workflow_dispatch'" not in condition:
        fail("real-model job is not manually dispatchable")
    if f"refs/heads/{MODEL_BRANCH}" not in condition or f"refs/heads/{DIAGNOSTICS_BRANCH}" not in condition:
        fail("manual dispatch condition does not allow both exact candidate refs")
    if "github.event_name == 'push'" not in condition or f"refs/heads/{DIAGNOSTICS_BRANCH}" not in condition:
        fail("diagnostics branch push does not trigger the candidate workflow")
    pr_clause = next((part for part in condition.split(" || (") if part.startswith("github.event_name == 'pull_request'")), "")
    if any(term not in pr_clause for term in (
        "github.event_name == 'pull_request'",
        "github.event.pull_request.head.repo.full_name == github.repository",
        f"github.head_ref == '{STACKED_BRANCH}'",
        f"github.base_ref == '{DIAGNOSTICS_BRANCH}'",
    )):
        fail("real-model job must run for the exact same-repository stacked PR")
    retrieval_clause = next((part for part in condition.split(" || (")
                             if part.startswith("github.event_name == 'pull_request'")
                             and f"github.head_ref == '{RETRIEVAL_BRANCH}'" in part), "")
    if any(term not in retrieval_clause for term in (
        "github.event.pull_request.head.repo.full_name == github.repository",
        f"github.base_ref == '{STACKED_BRANCH}'",
    )):
        fail("retrieval real-model job must run for the exact same-repository stacked PR")

    preview_clause = next((part for part in condition.split(" || (")
                           if part.startswith("github.event_name == 'pull_request'")
                           and f"github.head_ref == '{DIAGNOSTICS_BRANCH}'" in part), "")
    if any(term not in preview_clause for term in (
        "github.event.pull_request.head.repo.full_name == github.repository",
        "github.base_ref == 'main'",
    )):
        fail("Preview real-model job must run for the exact same-repository PR")
    migration_clause = next((part for part in condition.split(" || (")
                             if part.startswith("github.event_name == 'pull_request'")
                             and f"github.head_ref == '{MIGRATION_BRANCH}'" in part), "")
    if any(term not in migration_clause for term in (
        "github.event.pull_request.head.repo.full_name == github.repository",
        f"github.base_ref == '{ARTIFACT_BRANCH}'",
    )):
        fail("migration real-model job must run for the exact same-repository stacked PR")
    manual_clause = condition.split(" || (")[0]
    if f"github.ref == 'refs/heads/{MIGRATION_BRANCH}'" not in manual_clause:
        fail("migration candidate is not manually dispatchable")
    if f"github.ref == 'refs/heads/{evidence_branch}'" not in manual_clause:
        fail("evidence candidate is not manually dispatchable")
    if any(evidence_branch in part for part in condition.split(" || (")[1:]):
        fail("evidence candidate must not authorize real-model push or PR execution")
    if f"github.ref == 'refs/heads/{ARTIFACT_BRANCH}'" in manual_clause:
        fail("artifact verifier must not gain manual real-model authorization")
    if any(f"refs/heads/{MIGRATION_BRANCH}" in part for part in condition.split(" || (")
           if part.startswith("github.event_name == 'push'")):
        fail("migration push must not authorize real-model execution")
    for binding in (
        "EXPECTED_BASE: $" + "{{ github.event.pull_request.base.sha }}",
        "EXPECTED_HEAD: $" + "{{ github.event.pull_request.head.sha }}",
        "EXPECTED_HEAD_REPOSITORY: $" + "{{ github.event.pull_request.head.repo.full_name }}",
    ):
        if binding not in real_text:
            fail(f"Preview real-model guard is missing event binding {binding}")

    if "    needs: linux-amd64" not in real:
        fail("real-model job can run without the Linux distribution gate")
    guard = next((i for i, line in enumerate(real) if line.strip() == "- name: Verify exact candidate"), -1)
    fixtures = next((i for i, line in enumerate(real) if line.strip() == "- name: Download and verify pinned real-model fixtures"), -1)
    if guard < 0 or fixtures < 0 or guard >= fixtures:
        fail("exact candidate verification must precede model fixture downloads")
    ranking = next((i for i, line in enumerate(real)
                    if line.strip() == "- name: Compare pinned XERJ ranking and Chinese search"), -1)
    model = next((i for i, line in enumerate(real)
                  if line.strip() == "- name: Run real Search to Chat to archive inference"), -1)
    upgrade = next((i for i, line in enumerate(real)
                    if line.strip() == "- name: Exercise cold-copy XERJ upgrade and snapshot restore"), -1)
    candidate_model = next((i for i, line in enumerate(real)
                           if line.strip() == "- name: Run rc.105 real Search to Chat to archive inference"), -1)
    provenance = next((i for i, line in enumerate(real)
                       if line.strip() == "- name: Record exact run provenance"), -1)
    quality = next((i for i, line in enumerate(real)
                    if line.strip() == "- name: Verify pinned XERJ retrieval quality and offline migration"), -1)
    if not fixtures < ranking < upgrade < quality < model < candidate_model < provenance:
        fail("ranking, upgrade, baseline inference and candidate inference must run sequentially")
    for required in (
        "bash plugins/xerj/smoke-retrieval-quality-linux.sh",
        "xerj-quality-smoke.log",
        '"$evidence/xerj-migration-review.json"',
        '"$evidence/xerj-migration-selection.json"',
        "xerj_quality_step_outcome=",
        "xerj-1.0.0-rc.103-x86_64-unknown-linux-musl.tar.gz",
        "xerj-1.0.0-rc.105-x86_64-unknown-linux-musl.tar.gz",
        "bash apps/workspace/smoke-search-xerj-upgrade-linux.sh",
        "xerj-upgrade-smoke.log",
        "xerj_upgrade_step_outcome=",
        "rc105_real_model_step_outcome=",
        '"$work/xerj-rc105" "$llama" "$work/qwen2.5-0.5b-instruct-q4_0.gguf" rc.105',
        "real-model-rc105-smoke.log",
        "service-logs-rc105",
    ):
        if required not in real_text:
            fail(f"upgrade or candidate model evidence missing {required}")
    for required in (
        "bash apps/workspace/smoke-search-xerj-ranking-linux.sh",
        '"$work/xerj" "$work/xerj-rc105"',
        "xerj-ranking-smoke.log",
        "xerj_ranking_step_outcome=",
        "52917124e506d9d25eaa0d8386c094f18a599fdd29a17b8c7c0bb2dd9ba21144",
        "78175bbee92c44be38634b3ec86da6fcb4efb532cdf00d96a5f8fcdd3c9f0921",
    ):
        if required not in real_text:
            fail(f"paired XERJ candidate evidence missing {required}")
    if "bash apps/workspace/verify-real-model-candidate.sh" not in real_text:
        fail("real-model job does not execute the shared candidate guard")
    if GITHUB_SHA_EXPRESSION not in real_text:
        fail("real-model candidate guard is not bound to the event SHA")
    for binding in (
        "EXPECTED_BASE: $" + "{{ github.event.pull_request.base.sha }}",
        "EXPECTED_HEAD: $" + "{{ github.event.pull_request.head.sha }}",
        "EXPECTED_HEAD_REPOSITORY: $" + "{{ github.event.pull_request.head.repo.full_name }}",
    ):
        if binding not in real_text:
            fail(f"real-model guard is missing event binding {binding}")
    if 'candidate-source.txt' not in real_text:
        fail("verified candidate identity is not retained with evidence")

    if "bash apps/workspace/test-verify-real-model-candidate.sh" not in linux_text:
        fail("candidate-ref regression is missing from the Linux PR gate")
    if "bash apps/workspace/test-preserve-smoke-service-logs.sh" not in linux_text:
        fail("safe-log regression is missing from the Linux PR gate")
    for required in (
        "github.com/egoist/mygo/apps/workspace/cmd/mygo::TestWorkspaceManagedMigrationConfig",
        "github.com/egoist/mygo/apps/workspace/cmd/mygo::TestWorkspaceManagedMigrationUI",
        "github.com/egoist/mygo/apps/workspace/cmd/mygo::TestWorkspaceManagedMigrationRecoveryRequiredUI",
        "github.com/egoist/mygo/apps/workspace/cmd/mygo::TestWorkspaceManagedMigrationSwitchDuringStart",
        "github.com/egoist/mygo/apps/workspace/cmd/mygo::TestWorkspaceManagedMigrationExitAndQuitDrain",
        "github.com/egoist/mygo/apps/workspace/cmd/mygo::TestWorkspaceManagedMigrationExitAndQuitDrain/quit",
        "github.com/egoist/mygo/apps/workspace/cmd/mygo::TestWorkspaceManagedMigrationExitAndQuitDrain/unexpected-exit",
    ):
        if required not in linux_text:
            fail(f"managed migration Workspace regression missing {required}")
    quality_script = WORKFLOW.parents[2] / "plugins/xerj/smoke-retrieval-quality-linux.sh"
    quality_text = quality_script.read_text(encoding="utf-8")
    for required in (
        'MYGO_XERJ_REVIEW_OUTPUT="$bundle"',
        'MYGO_XERJ_EXPECTED_REVIEW_SHA256="$anchor"',
        "github.com/egoist/mygo/plugins/xerj::TestMigrationReviewBundleArtifactLive",
        'MYGO_XERJ_SELECTION_OUTPUT="$selection"',
        'MYGO_XERJ_EXPECTED_SELECTION_SHA256="$selection_anchor"',
        "github.com/egoist/mygo/plugins/xerj::TestMigrationSelectionArtifactLive",
        'go test -race -c -o "$tmp/workspace-test" ./apps/workspace/cmd/mygo',
        'MYGO_XERJ_WORKSPACE_TEST_BINARY="$tmp/workspace-test"',
        'CGO_ENABLED=0 go build -o "$tmp/workspace" ./apps/workspace/cmd/mygo',
        'MYGO_XERJ_WORKSPACE_BINARY="$tmp/workspace"',
        "migration Workspace recovery CLI: 6 refusals, exact cold reconciliation, no launch verified",
        "migration Workspace: owned candidate UI, exact ordered hits, host drain and cold fixture restore verified",
        "github.com/egoist/mygo/plugins/xerj::TestOpenSelectedMigrationJournalReadOnly",
        "github.com/egoist/mygo/plugins/xerj::TestMigrationSupervisorRejectsBeforeLaunch",
        "github.com/egoist/mygo/plugins/xerj::TestMigrationLoopbackPortRejectsCompanionCollision",
        "github.com/egoist/mygo/plugins/xerj::TestMigrationLoopbackPortRejectsCompanionCollision/occupied-plus-1",
        "github.com/egoist/mygo/plugins/xerj::TestMigrationLoopbackPortRejectsCompanionCollision/occupied-plus-2",
        "github.com/egoist/mygo/plugins/xerj::TestMigrationLoopbackPortExhausted",
        "github.com/egoist/mygo/plugins/xerj::TestMigrationLoopbackPortCanceled",
        "github.com/egoist/mygo/plugins/xerj::TestMigrationProcessStartIdentity",
        "github.com/egoist/mygo/plugins/xerj::TestMigrationCrashFenceRecovery",
        "migration crash fence: SIGKILL owner and child, opposite blocked, exact cold recovery verified",
        "github.com/egoist/mygo/plugins/xerj::TestMigrationSearchActivationAndGuardedQueries",
        "github.com/egoist/mygo/plugins/xerj::TestMigrationSearchActivationRejectsUnsafeInputs",
        "github.com/egoist/mygo/plugins/xerj::TestMigrationSearchRuntimeLossDiscardsAndFences",
        "github.com/egoist/mygo/plugins/xerj::TestVerifierMigrationWholeSectionLineRange",
    ):
        if required not in quality_text:
            fail(f"offline migration review evidence gate missing {required}")
    if "bash apps/workspace/test-xerj-snapshot-manifest-linux.sh" not in linux_text:
        fail("cold snapshot manifest regression is missing from the Linux PR gate")
    upgrade_script = WORKFLOW.parents[2] / "apps/workspace/smoke-search-xerj-upgrade-linux.sh"
    upgrade_text = upgrade_script.read_text(encoding="utf-8")
    if 'bash apps/workspace/xerj-snapshot-manifest-linux.sh "$1"' not in upgrade_text:
        fail("cold snapshot smoke does not use the tested manifest helper")
    if 'bash apps/workspace/copy-xerj-snapshot-linux.sh "$1" "$2" "$3"' not in upgrade_text:
        fail("cold snapshot smoke does not use verified copy helper")
    ordered = (
        'run_ui baseline\nstop_node',
        'manifest "$tmp/old/data" > "$tmp/snapshot.sha256"',
        'copy_snapshot "$tmp/old/data" "$tmp/snapshot" "$tmp/snapshot.sha256"',
        'copy_snapshot "$tmp/snapshot" "$tmp/upgraded/data" "$tmp/snapshot.sha256"',
        'start_node "$new" "$tmp/upgraded"',
        'copy_snapshot "$tmp/snapshot" "$tmp/restored/data" "$tmp/snapshot.sha256"',
        'start_node "$old" "$tmp/restored"',
    )
    positions = [upgrade_text.find(marker) for marker in ordered]
    if -1 in positions or any(left >= right for left, right in zip(positions, positions[1:])):
        fail("cold snapshot source, candidate and rollback must be verified before launch")
    if "cp -a" in upgrade_text:
        fail("cold snapshot smoke must not bypass verified copy helper")
    if "python3 apps/workspace/test-real-model-workflow-wiring.py" not in linux_text:
        fail("workflow-wiring regression is not executed by the Linux PR gate")
    if "python3 -B apps/workspace/test-installed-model-fixture.py" not in linux_text:
        fail("installed HTTP protocol fixture is not verified before native acceptance")

    for path in (
        ".github/workflows/workspace-distribution.yml",
        ".github/workflows/workspace-gate.yml",
        "apps/workspace/verify-real-model-candidate.sh",
        "apps/workspace/test-verify-real-model-candidate.sh",
        "apps/workspace/test-real-model-workflow-wiring.py",
        "apps/workspace/smoke-search-xerj-ranking-linux.sh",
        "apps/workspace/smoke-search-xerj-upgrade-linux.sh",
        "apps/workspace/xerj-snapshot-manifest-linux.sh",
        "apps/workspace/copy-xerj-snapshot-linux.sh",
        "apps/workspace/test-xerj-snapshot-manifest-linux.sh",
        "apps/workspace/probe-installed-search-linux.py",
        "apps/workspace/test-installed-model-fixture.py",
    ):
        if f"      - '{path}'" not in lines:
            fail(f"PR path filter omits {path}")

    if "      - 'plugins/xerj/**'" not in lines:
        fail("PR path filter omits retrieval tests")
    if linux_text.count(f"github.head_ref == '{RETRIEVAL_BRANCH}' && github.base_ref == '{STACKED_BRANCH}'") != 2:
        fail("retrieval candidate provenance and upload must use the exact PR pair")
    if not any(line.strip() == "if: always()" for line in real):
        fail("real-model evidence upload is not retained on failures")
    if not any("mygo-real-model-evidence/" in line for line in real):
        fail("real-model evidence artifact path is missing")
    print("PASS: real-model dispatch/push/stacked PR gates, identity guard, installed fixture, paired XERJ ranking/upgrade, dual model and evidence wiring")


if __name__ == "__main__":
    main()
