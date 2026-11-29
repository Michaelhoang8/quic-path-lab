# Measured results

The retained suite contains 21 actual Windows amd64 executions on 2026-11-29 UTC, using Go 1.27.4 and quic-go 0.66.0. Each condition ran three times serially. Every attempted run in this suite is retained, including expected transfer failures. These are local observations, not population estimates.

| Condition | Median run duration, ms | Injected datagram drops per run | Forward inversions per run | Transfer outcome |
| --- | ---: | --- | --- | --- |
| Baseline | 479.69 | 0, 0, 0 | 0, 0, 0 | Three matching payloads |
| Added delay | 470.71 | 0, 0, 0 | 0, 0, 0 | Three matching payloads |
| Periodic loss | 524.36 | 62, 62, 62 | 0, 0, 0 | Three matching payloads |
| Reordered delivery | 546.56 | 0, 0, 0 | 118, 113, 113 | Three matching payloads |
| Temporary blackout | 901.20 | 42, 41, 40 | 0, 0, 0 | Three matching payloads |
| Persistent blackout | 1234.04 | 45, 45, 46 | 0, 0, 0 | Three actual idle timeouts |
| Cancel one stream | 342.67 | 0, 0, 0 | 0, 0, 0 | One intentional cancellation; two matching siblings |

For the fixed-delay condition, the median of the three per-run median proxy delays was **15.392 ms** against a configured 15 ms. For the temporary outage, the median maximum observed inter-read progress gap was **449.91 ms**. The configured drop window is 220 ms; the longer recovery gap includes actual transport recovery behavior.

Run duration begins at journal creation and ends after client stream outcomes have been collected. It excludes later trace sanitization and export. The chart can extend beyond that duration to show cleanup events. Handshake duration covers dial through server acceptance. Maximum progress gap excludes time before the first and after the last progress event.

## Independent reconciliation

The standalone Python implementation checked **67,878 journal events**, **18,237 UDP datagrams**, **17,432 cross-endpoint received-packet references**, and **115,988 ACK packet references**. Repeated ACK references are counted each time they appear, not as unique packets.

There were **445 intentional datagram drops**, **62 separately reported cleanup discards**, and **480 native QUIC loss declarations**. These counters use different units and do not imply a one-to-one mapping. All payload prefix hashes, packet terminal accounting, exact fault rules, delay quantiles, forward inversions, stream progress and release assertions reconciled.

The verifier uses the scheduler's explicit armed-state snapshot plus integer monotonic ingress/arm nanoseconds. Equal host clock values do not establish event order. A zero observed baseline proxy delay is a clock-resolution observation, not a zero-latency claim.

The suite also retained six actual certificate/stream-credit assertions. The third-stream open blocked for **150.40 ms** under a 150 ms context deadline; releasing a stream admitted ID 8. Peer cancellation was observed as a remote stream error.

## Browser evidence

The actual Chromium workflow passed **23 checks**, including seven newly executed transport profiles. `live-execution.png` corresponds to `outage-20261129T055254-899b45a23011`, independently reconciled separately from the 21-run suite. The actual browser recording lasts **24.44 seconds**. `browser-checks.json` retains exact live-run results; only the outage capture used by the live screenshot is additionally committed in full.

No confidence intervals or production throughput claims are inferred from these three-repeat local measurements. A deliberately paced byte fixture and a single host cannot establish internet latency, distributed clock ordering, NAT behavior, fleet performance or general availability.
