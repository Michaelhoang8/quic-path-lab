# Architecture

```mermaid
flowchart LR
  UI[Browser flight recorder] --> HTTP[Loopback HTTP control API]
  HTTP --> Run[One bounded experiment]
  Run --> Client[quic-go client]
  Client --> Proxy[Two-socket UDP proxy]
  Proxy --> Server[quic-go server]
  Proxy --> Journal[Monotonic event journal]
  Client --> Qlog[Native endpoint qlogs]
  Server --> Qlog
  Qlog --> Redact[Credential redaction and gzip]
  Journal --> Verify[Independent Python verifier]
  Redact --> Verify
```

## Connection and stream lifecycle

`Run` creates an ephemeral P-256 CA and a leaf for `quic-path.local`. The client trusts that CA, validates the DNS name and negotiates a fixed ALPN over TLS 1.3. It never sets `InsecureSkipVerify`. No certificate trust is installed in the operating system. This is server authentication, not mutual TLS or an end-user identity system.

Client and server each own an ephemeral IPv4 loopback UDP socket. The proxy owns a downstream socket and an upstream socket and pins the first local client address. It accepts return traffic only from the known server socket. Neither the HTTP API nor a transfer request accepts a destination address.

Only after both endpoint handshake acceptance and client chain/name/ALPN verification does the proxy arm its impairment policy. Three client goroutines open bidirectional streams. Each sends one bounded, strict JSON request followed by FIN; the server validates version, fixture and exact byte count, then streams a generated pattern. Each client hashes every received byte and requires exact length and SHA-256 before marking completion.

The request parser rejects duplicate keys, case aliases, unknown fields, trailing objects/garbage, oversized lines and extra bytes after the request. A protocol violation resets the stream with application code `0x43`. Intentional cancellation uses `0x42`; sibling streams remain independent.

## Bounded proxy

Two reader goroutines feed a 256-entry channel. A single scheduler maintains a heap of at most 1,024 datagrams ordered by due time, then packet ID. A timer forwards ready packets. There is no sleeping goroutine per packet. Datagrams over 1,500 bytes, unknown peers and capacity loss have distinct event reasons. The normal profiles use 1,280-byte initial packet sizing and disable path MTU discovery.

Directional ordinals count scheduler ingress for the entire connection, including handshake packets. A periodic profile applies only after arming; “every 17th” is a directional ordinal, not a claim that exactly 1/17 of all application bytes are lost. Timing and packet formation depend on the actual transport and host.

Shutdown closes sockets, waits for both readers, then records a terminal cleanup discard for every queued datagram. This ordering prevents an ingress from arriving after the final drain. Every admitted datagram has exactly one terminal forward or drop. Shutdown discards are reported separately from injected faults.

## Clocks and evidence

The journal serializes records under a mutex and assigns contiguous sequence numbers. Its `at_ms` is the time the record is appended. Ingress also retains its exact integer monotonic `ingress_ns`; the arming event retains `reference_ns`. Millisecond displays are derived from those same nanoseconds.

The scheduler records its explicit `policy_armed` snapshot. On Windows, an ingress, scheduling decision and arm transition can share the same observable clock value. The snapshot distinguishes decisions made before arming without inferring order from a timestamp tie. The Python oracle recomputes policy with integer nanoseconds and that state snapshot.

Native qlog has a separate per-endpoint monotonic reference with a wall-clock anchor. It is retained as native JSON-SEQ with credential fields replaced. The UI does not pretend its timestamps share the proxy's epoch. Cross-endpoint evidence is matched by packet-number space and packet number, not by clock equality. ACK references and loss declarations must identify packets actually present in the corresponding sender trace.

The journal's SHA-256 covers encrypted datagram bytes at ingress and terminal delivery; it does not log plaintext packet contents. Hash equality proves the proxy's recorded bytes remained identical. Qlog packet-number checks establish endpoint packet provenance. They do not establish a one-to-one UDP-to-QUIC mapping because datagrams can contain coalesced packets.

## Control interface

The HTTP listener only accepts `127.0.0.1`. Exact Host checking rejects DNS-rebinding hostnames. Mutating requests require an exact local Origin, JSON media type and a process-random CSRF token. Requests are capped at 1,024 bytes. One experiment may run at a time; a process admits at most 20 live runs. Unknown identifiers cannot become filesystem paths. Static assets are an embedded allowlist, and downloads must refer to a loaded run and known trace filename.

Closing the service prevents new admission, cancels its active experiment and joins workers. UI content uses text nodes, including event reasons and capture labels. The restrictive CSP and isolated browser XSS fixture supplement that rendering boundary.

## Release verdict

All profiles require certificate verification, three stream results, no proxy capacity loss and complete packet conservation. Profile-specific gates then assert completion, actual native loss, actual order inversions, observable interruption/recovery or expected timeouts. A cancelled run is visibly labelled cancelled and is not presented as a successful transport experiment.
