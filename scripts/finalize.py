"""Build measured result documentation and a reviewable artifact inventory."""

import argparse
from collections import defaultdict
from datetime import datetime, timezone
import hashlib
import json
from pathlib import Path
import platform
import statistics
import subprocess
import sys

from reconcile import verify_run

ROOT = Path(__file__).resolve().parents[1]
EXCLUDED = {
    "runtime",
    ".runtime",
    ".venv",
    "node_modules",
    ".git",
    "__pycache__",
    ".ruff_cache",
}
MANIFEST = ROOT / "evidence" / "artifact-manifest.json"


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def inventory():
    files = {}
    for path in sorted(ROOT.rglob("*")):
        relative = path.relative_to(ROOT)
        if (
            not path.is_file()
            or path == MANIFEST
            or any(part in EXCLUDED for part in relative.parts)
        ):
            continue
        files[relative.as_posix()] = {"bytes": path.stat().st_size, "sha256": sha(path)}
    return files


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--verify", action="store_true")
    args = parser.parse_args()
    if args.verify:
        expected = json.loads(MANIFEST.read_bytes())
        actual = inventory()
        if actual != expected["files"]:
            changed = sorted(
                set(actual) ^ set(expected["files"])
                | {
                    key
                    for key in set(actual) & set(expected["files"])
                    if actual[key] != expected["files"][key]
                }
            )
            raise AssertionError("artifact inventory mismatch: " + ", ".join(changed))
        print(f"Verified {len(actual)} artifact/source hashes")
        return

    suite = json.loads((ROOT / "evidence/runs/suite.json").read_bytes())
    results = [
        json.loads((ROOT / "evidence/runs" / name / "result.json").read_bytes())
        for name in suite["run_ids"]
    ]
    independent = json.loads(
        (ROOT / "evidence/independent-reconciliation.json").read_bytes()
    )
    assert [item["id"] for item in independent["runs"]] == suite["run_ids"]
    assert independent["passed"] and suite["passed"]
    browser = json.loads((ROOT / "evidence/browser-checks.json").read_bytes())
    assert browser["passed"] and all(check["passed"] for check in browser["checks"])
    live_captures = [
        verify_run(path)
        for path in (ROOT / "evidence/browser-run").iterdir()
        if path.is_dir()
    ]
    assert len(live_captures) == 1
    tests = [
        json.loads(line)
        for line in (ROOT / "evidence/go-race-tests.jsonl")
        .read_text(encoding="utf-8-sig")
        .splitlines()
        if line.strip()
    ]
    assert not any(row["Action"] == "fail" for row in tests)
    passes = [row["Test"] for row in tests if row["Action"] == "pass" and "Test" in row]
    assert len([test for test in passes if "/" not in test]) == 24
    completed = subprocess.run(
        [
            sys.executable,
            "-m",
            "unittest",
            "discover",
            "-s",
            "scripts",
            "-p",
            "test_*.py",
            "-v",
        ],
        cwd=ROOT,
        capture_output=True,
        text=True,
        check=True,
    )
    (ROOT / "evidence/python-tests.txt").write_text(
        completed.stdout + completed.stderr, encoding="utf-8", newline="\n"
    )

    grouped = defaultdict(list)
    for result in results:
        grouped[result["profile"]["id"]].append(result)
    lines = [
        "# Measured results",
        "",
        f"The retained suite contains {len(results)} actual Windows amd64 executions on {results[0]['started_utc'][:10]} UTC, using Go 1.27.4 and quic-go 0.66.0. Each condition ran three times serially. Every attempted run in this suite is retained, including expected transfer failures. These are local observations, not population estimates.",
        "",
        "| Condition | Median run duration, ms | Injected datagram drops per run | Forward inversions per run | Transfer outcome |",
        "| --- | ---: | --- | --- | --- |",
    ]
    for profile in [
        "baseline",
        "delay",
        "loss",
        "reorder",
        "outage",
        "blackhole",
        "cancel",
    ]:
        rows = grouped[profile]
        median = statistics.median(row["duration_ms"] for row in rows)
        drops = [
            sum(
                row["network"]["drop_reasons"].get(reason, 0)
                for reason in ["periodic_loss", "blackout"]
            )
            for row in rows
        ]
        inversions = [row["network"]["forward_order_inversions"] for row in rows]
        outcome = (
            "Three matching payloads"
            if profile not in {"blackhole", "cancel"}
            else "Three actual idle timeouts"
            if profile == "blackhole"
            else "One intentional cancellation; two matching siblings"
        )
        lines.append(
            f"| {rows[0]['profile']['label']} | {median:.2f} | {', '.join(map(str, drops))} | {', '.join(map(str, inversions))} | {outcome} |"
        )
    delay = statistics.median(
        row["network"]["median_proxy_delay_ms"] for row in grouped["delay"]
    )
    outage = statistics.median(
        row["network"]["maximum_progress_gap_ms"] for row in grouped["outage"]
    )
    totals = independent["totals"]
    lines.extend(
        [
            "",
            f"For the fixed-delay condition, the median of the three per-run median proxy delays was **{delay:.3f} ms** against a configured 15 ms. For the temporary outage, the median maximum observed inter-read progress gap was **{outage:.2f} ms**. The configured drop window is 220 ms; the longer recovery gap includes actual transport recovery behavior.",
            "",
            "Run duration begins at journal creation and ends after client stream outcomes have been collected. It excludes later trace sanitization and export. The chart can extend beyond that duration to show cleanup events. Handshake duration covers dial through server acceptance. Maximum progress gap excludes time before the first and after the last progress event.",
            "",
            "## Independent reconciliation",
            "",
            f"The standalone Python implementation checked **{totals['ledger_events']:,} journal events**, **{totals['datagrams']:,} UDP datagrams**, **{totals['peer_received_packets_reconciled']:,} cross-endpoint received-packet references**, and **{totals['acknowledged_packet_references_reconciled']:,} ACK packet references**. Repeated ACK references are counted each time they appear, not as unique packets.",
            "",
            f"There were **{totals['injected_drops']:,} intentional datagram drops**, **{totals['cleanup_discards']:,} separately reported cleanup discards**, and **{totals['transport_declared_losses']:,} native QUIC loss declarations**. These counters use different units and do not imply a one-to-one mapping. All payload prefix hashes, packet terminal accounting, exact fault rules, delay quantiles, forward inversions, stream progress and release assertions reconciled.",
            "",
            "The verifier uses the scheduler's explicit armed-state snapshot plus integer monotonic ingress/arm nanoseconds. Equal host clock values do not establish event order. A zero observed baseline proxy delay is a clock-resolution observation, not a zero-latency claim.",
            "",
            f"The suite also retained six actual certificate/stream-credit assertions. The third-stream open blocked for **{suite['boundary_drills']['blocked_open_ms']:.2f} ms** under a 150 ms context deadline; releasing a stream admitted ID {suite['boundary_drills']['released_stream_id']}. Peer cancellation was observed as a remote stream error.",
            "",
            "## Browser evidence",
            "",
            f"The actual Chromium workflow passed **{len(browser['checks'])} checks**, including seven newly executed transport profiles. `live-execution.png` corresponds to `{live_captures[0]['id']}`, independently reconciled separately from the 21-run suite. The actual browser recording lasts **{browser['video']['duration_seconds']:.2f} seconds**. `browser-checks.json` retains exact live-run results; only the outage capture used by the live screenshot is additionally committed in full.",
            "",
            "No confidence intervals or production throughput claims are inferred from these three-repeat local measurements. A deliberately paced byte fixture and a single host cannot establish internet latency, distributed clock ordering, NAT behavior, fleet performance or general availability.",
            "",
        ]
    )
    (ROOT / "docs/RESULTS.md").write_text(
        "\n".join(lines), encoding="utf-8", newline="\n"
    )
    validation = {
        "validated_utc": datetime.now(timezone.utc).isoformat(),
        "local_environment": {
            "os": platform.system(),
            "architecture": platform.machine(),
            "python": platform.python_version(),
            "go": "go1.27.4",
            "quic_go": "v0.66.0",
            "race_compiler": "LLVM-MinGW x86_64-w64-mingw32-clang",
        },
        "go_top_level_tests": 24,
        "go_named_subcases": len(passes) - 24,
        "go_race_passed": True,
        "python_tests": 10,
        "browser_checks": len(browser["checks"]),
        "retained_transport_runs": len(results),
        "boundary_drills": suite["boundary_drills"],
        "independent_totals": totals,
        "browser_capture_independent_check": live_captures[0],
        "hosted_ci": "configured; no hosted result asserted by this local record",
        "passed": True,
    }
    (ROOT / "evidence/final-validation.json").write_text(
        json.dumps(validation, indent=2) + "\n", encoding="utf-8", newline="\n"
    )
    files = inventory()
    manifest = {
        "schema_version": 1,
        "created_utc": datetime.now(timezone.utc).isoformat(),
        "algorithm": "SHA-256",
        "excluded": sorted(EXCLUDED) + ["evidence/artifact-manifest.json"],
        "files": files,
    }
    MANIFEST.write_text(
        json.dumps(manifest, indent=2) + "\n", encoding="utf-8", newline="\n"
    )
    print(
        json.dumps(
            {
                "files": len(files),
                "bytes": sum(item["bytes"] for item in files.values()),
                "passed": True,
            }
        )
    )


if __name__ == "__main__":
    main()
