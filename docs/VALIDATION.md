# Validation record

The retained executions ran on Windows amd64 with Go 1.27.4 and quic-go 0.66.0. Payload data is generated fixture content; TLS, UDP, QUIC packet handling and browser interactions are actual execution. The final hash inventory is `evidence/artifact-manifest.json`.

| Check | Retained evidence | Scope |
| --- | --- | --- |
| Go tests and race detector | `evidence/go-race-tests.jsonl` | 24 test functions plus named subcases; Windows LLVM-MinGW clang race build |
| Three repetitions of seven conditions | `evidence/runs/suite.json` and each run directory | 21 serial measurements; all results retained |
| Actual certificate/stream-limit drills | `boundary_drills` inside suite | Six assertions: root/name rejection, blocked third stream, released credit, peer-observed cancellation, disabled unidirectional admission |
| Independent Python reconciliation | `evidence/independent-reconciliation.json` | No imported application helpers; exact payload, ledger, policy, aggregates, packet and ACK provenance |
| Oracle corruption tests | `scripts/test_reconcile.py`, final validation JSON | 10 tests including rehashed semantic corruptions and exact time boundaries |
| Actual Chromium | `evidence/browser-checks.json` | 23 checks; seven actual live profiles, cancellation, download byte comparison, text rendering, keyboard and mobile layout |
| Actual recording | `evidence/walkthrough.mp4` | Automated browser workflow; not simulated frames or an edited recreation |
| Browser source capture | `evidence/browser-run/` | Exact live outage capture shown in `live-execution.png`; separate from the 21-run suite |

The hosted workflow is defined for Ubuntu 24.04 and Windows 2025, with Linux race checks and a separate Ubuntu Chromium job. Until GitHub reports a run, those are reproducible configured checks, not an assertion that this local session executed Linux. Root publication review records hosted status separately.

`screenshots/blackout-recovery.png` shows a retained outage from the 21-run suite. `reorder.png`, `blackhole.png`, `cancel.png` and `delay.png` show corresponding retained executions. `live-execution.png` shows a new browser-launched temporary outage. `mobile.png` shows a recorded capture at 390×844 CSS pixels; it is viewport emulation. Full-page screenshots can be taller than the viewport.

The browser route intercepts a capture response briefly to test HTML-like text. It does not write that fixture to any source journal, result or qlog. The walkthrough includes automated validation interactions; its separate result record identifies the checks.

The independent verifier recomputes test assertions but does not independently decrypt TLS or rerun certificate/stream-limit drills. Those are established by the actual Go execution and negative tests. Published derivative hashes allow integrity checks relative to the inventory; they are not signatures or proof against a party that controls both artifact and inventory.
