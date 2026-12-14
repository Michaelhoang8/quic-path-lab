# QUIC Path Lab

Real QUIC connections under controlled packet loss, delay, reordering and outages. A Go experiment runner, bounded UDP proxy and browser flight recorder expose what happened to each datagram and application stream.

![Packet flight recorder: datagrams dropped during a temporary blackout, then recovered](evidence/screenshots/readme-hero.png)

<sub>[Full screen](evidence/screenshots/blackout-recovery.png)</sub>

[Actual browser recording](evidence/walkthrough.mp4) · [Measured results](docs/RESULTS.md) · [Architecture](docs/ARCHITECTURE.md) · [Runbook](docs/RUNBOOK.md) · [Interview guide](docs/INTERVIEW.md)

The endpoints use **quic-go 0.66.0**, real TLS 1.3 certificate-chain and server-name validation, and three concurrent bidirectional streams. The traffic payloads are explicitly deterministic test fixtures. The packet scheduling, retransmission, recovery, cancellation and timeout observations come from actual local execution.

## Experiments

| Condition | Applied after authentication | Required outcome |
| --- | --- | --- |
| Baseline | No impairment | Three complete SHA-256-matching payloads |
| Delay | 15 ms per datagram, both directions | Measured median residence ≥15 ms; all payloads complete |
| Loss | Drop each 17th ingress ordinal per direction | Actual proxy drops and native QUIC loss declarations; all payloads complete |
| Reorder | Hold each 9th datagram for 45 ms | Observed forwarding-order inversions; all payloads complete |
| Temporary blackout | Drop both directions from 30–250 ms after arming | Observed delivery interruption and subsequent complete recovery |
| Persistent blackout | Drop both directions after 30 ms | Three actual idle timeouts; intentionally incomplete transfers |
| Cancel one stream | Cancel fixture 1 after at least 32 KiB | Peer-visible cancellation; the two sibling payloads still complete |

Every run owns its loopback UDP sockets and workers. The proxy has bounded queues, known endpoints, a fixed set of profiles and no route/firewall privileges. Separate actual QUIC drills verify wrong-root/wrong-name rejection, blocked stream admission, released stream credit and disabled unidirectional streams.

## Run locally

Install Go **1.27.4** and Python **3.13**. Go dependencies and their original licences are vendored; the transport and evidence checks work without downloading datasets or contacting external services.

```sh
go test -mod=vendor -count=1 -timeout=90s ./...
python scripts/reconcile.py --output runtime/reconciliation.json
go run -mod=vendor ./cmd/pathlab -serve
```

Open **http://127.0.0.1:8851**. The retained 21-run library is available immediately. Run another bounded experiment from the controls, inspect linked datagram evidence, and download exact result JSON or sanitized native qlog files.

```sh
# Fresh measurements; this deliberately runs real UDP/TLS connections.
go run -mod=vendor ./cmd/pathlab -suite -repetitions 3 -output runtime/new-runs
python scripts/reconcile.py --runs runtime/new-runs --output runtime/new-reconciliation.json
```

The runner exits nonzero if any release gate fails. A persistent-blackout experiment can pass its test while its three transfers fail, because the asserted outcome is a real idle timeout. The UI reports both the test verdict and the individual stream outcomes.

## Evidence and verification

- **21 retained executions**, three repetitions of each condition, with original event journals and sanitized client/server qlogs.
- **Independent Python reconciliation** checks datagram conservation, exact policy decisions, fixture hashes, delay quantiles, ordering, progress gaps, native loss provenance and cross-endpoint packet/ACK references.
- **24 Go test functions**, including real UDP/TLS, stream lifecycle, concurrent admission, bounded shutdown, strict input and trace privacy cases. Windows race-detector execution is retained.
- **10 Python corruption/boundary tests** demonstrate failures for tampered hashes, payloads, loss references, policy decisions, statistics and leaked qlog credentials.
- **23 actual Chromium checks**, including all seven live profiles, cancellation, saved browser download bytes, keyboard evidence inspection, narrow layout and an isolated untrusted-text fixture.

See [validation provenance](docs/VALIDATION.md) for exact executed environments and artifact hashes. The workflow runs fresh transport measurements on Linux and Windows, Linux race checks and Chromium on Ubuntu 24.04. Local retained evidence does not by itself establish hosted CI success.

## Role reference

This project is motivated by the live-verified Canadian [Tailscale Software Engineer, Networking (Dataplane) posting](https://job-boards.greenhouse.io/tailscale/jobs/4732874005). It maps protocol diagnostics, concurrent Go and reliability testing to concrete local work. The role expects significant networking experience and is a **stretch reference**. QUIC is a project design choice; this is not a Tailscale, WireGuard, VPN or NAT-traversal implementation. [Source and requirement mapping](docs/job-source.json).

## Measurement boundaries

Three 256 KiB generated fixtures are sent in 4 KiB writes with deliberate 3 ms pacing. Reported completion time and delivery gaps describe that workload on one host; they are not bandwidth capacity, internet latency, fleet reliability or production-scale claims. A proxy “forward” means the local UDP write accepted the bytes, not a separate physical-wire arrival measurement. Native QUIC packets and UDP datagrams are counted separately.

Raw qlogs can contain resumption/reset credentials. They stay in ignored `runtime/private/`; only redacted, hash-pinned derivatives are published. Ephemeral CA/server private keys stay in process memory. [Threat model and privacy](docs/THREAT-MODEL.md) · [Third-party provenance](docs/PROVENANCE.md).
