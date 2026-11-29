# Interview guide

## A conversational explanation

“I built a local QUIC transport lab because networking failures are much easier to explain when I can see the evidence on both sides. I used quic-go for the protocol and TLS, then wrote a bounded UDP proxy that introduces a few precise conditions: delay, packet loss, reordering and temporary or permanent outages. Three application streams run through the same connection, so I can see how cancellation and recovery affect each stream.

“The browser view is a flight recorder. I can select a datagram, see its ingress and terminal record, and follow the stream's byte progress. The payloads are deterministic fixtures, but the connections and loss recovery are real. I retained endpoint qlogs and wrote a separate Python verifier that regenerates the payloads and checks the packet ledger, ACK references and release assertions.”

## Walk through one capture

Open **Temporary blackout**. Explain that faults arm after an authenticated TLS handshake. The shaded 220 ms window is the configured drop window, while the delivery gap can last longer because recovery depends on QUIC's actual loss detection and probe timing. Show the three byte-progress curves recovering, then a drop event with its exact ledger reference and SHA-256. End with the native client/server loss counts and explain why QUIC packet counts differ from UDP datagram counts.

Switch to **Persistent blackout**. All three streams show `idle_timeout`. The test gate passes because that failure is the required result. Then show **Cancel one stream**: one fixture ends early and the two sibling fixtures still reach matching 256 KiB hashes.

## Questions worth being ready for

**Did you write QUIC or TLS yourself?** No. Established quic-go and Go crypto implement the protocol and cryptography. My code owns the test workload, bounded impairment proxy, evidence recorder, lifecycle controls, oracle and UI. That keeps the work focused on behavior and diagnostics rather than inventing crypto.

**How do you know a packet really got dropped?** The proxy records every admitted datagram and exactly one terminal decision. Independent reconciliation verifies the policy and byte identity. A proxy forward means the local UDP write succeeded; actual endpoint receive evidence comes from native qlog, matched to a peer send by packet-number space and packet number. I do not equate those two units one-for-one.

**What was a subtle bug?** Shutdown ordering initially let a reader/scheduler wait land in the wrong place and deadlock a race-enabled test. The final scheduler closes sockets, waits for readers, then drains every pending datagram. Another evidence issue was clock ties: Windows can report the same time for a handshake packet and the fault-arm transition. I record the scheduler's actual armed state and integer monotonic clock values, so replay doesn't invent ordering from equal timestamps.

**How did you avoid a self-confirming test?** The Python oracle imports no application code. It generates fixture bytes independently, replays policy with integer nanoseconds, recomputes aggregates and checks native packet/ACK references. Mutation tests demonstrate that changing a policy reason or packet size and updating its outer hash still fails semantic validation. The TLS checks also include actual rejected handshakes, not just a boolean in a report.

**What makes the proxy bounded?** Two socket readers, a 256-entry ingress channel, one heap scheduler, at most 1,024 queued packets and a 1,500-byte datagram cap. I don't create a goroutine and timer for every packet. Capacity drops are a failed release gate rather than being silently counted as intended loss.

**How are stream limits tested?** A separate real connection permits only two incoming bidirectional streams. Opening a third blocks until its deadline. Cancelling and closing a peer-observed stream releases credit, after which the next stream opens. Unidirectional stream admission remains disabled. These protocol-limit checks are separate from post-handshake impairment experiments.

**Is this a throughput benchmark?** No. Each fixture uses 4 KiB writes deliberately paced every 3 ms. That makes interruption and recovery visible but constrains throughput. The runs share one machine and its scheduler. I report measured durations and gaps for this workload, not internet bandwidth, production performance or statistical reliability.

**Why redact qlog?** Native qlog can contain NEW_TOKEN and stateless-reset credential values even though TLS private keys are never written. I publish redacted derivatives and retain their hashes, preserve packet/stream identifiers needed for analysis, and treat an upgrade as requiring a fresh schema/privacy audit.

**How does this relate to Tailscale?** The Canadian role calls for protocol engineering, concurrent systems work and diagnosing networking reliability. This project demonstrates those skills in a local QUIC setting. It does not implement WireGuard, NAT traversal, VPN routing or Tailscale itself, and the posting expects more experience than a junior role.

## Accurate résumé wording

- Built a Go QUIC diagnostic lab with validated TLS, concurrent stream fixtures, a bounded UDP impairment proxy and an interactive packet/stream evidence viewer.
- Reconciled 21 real loopback experiments independently against event journals and native qlog, including loss recovery, persistent-outage timeouts and isolated stream cancellation.
- Added race-enabled lifecycle tests, actual certificate/stream-credit failure drills, corruption regressions and automated Chromium execution with recorded evidence.

Use the measured counts from `RESULTS.md` only with their local-lab scope. Describe code and evidence you can personally walk through; do not imply this was employer work or production customer traffic.
