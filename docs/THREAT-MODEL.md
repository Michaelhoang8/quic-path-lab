# Threat model

This is an educational local protocol laboratory with disposable fixture traffic. The trust boundary assumes a trusted operating system, Go toolchain, vendored dependencies and project directory. It is not a multi-tenant service or an adversarial local-user sandbox.

| Input or asset | Boundary and check | Residual limitation |
| --- | --- | --- |
| Remote-looking HTTP Host/Origin | Exact loopback Host and Origin; process CSRF token; CSP | Another trusted local process can read the local API; no local-user authentication |
| Run request | Known profile only; strict 1 KiB JSON; one active run and 20-run cap | CLI operators can run repeated processes; disk use is not globally quota-controlled |
| UDP peer | First loopback client pin, exact server socket; max datagram and queue limits | A malicious local process could race the first-client pin and cause denial of service |
| Transfer request | Strict bounded object, exact fixture size and FIN; stream reset on violations | No arbitrary-file transfer or generic RPC is provided |
| Certificate | Ephemeral local CA, DNS name, TLS 1.3 and ALPN validation | Server authenticated only; no mTLS or public PKI deployment |
| Endpoint logs | Recursive token/reset-token/secret/key field redaction; hash-pinned gzip derivatives | Redaction is tied to pinned quic-go 0.66.0 schema; re-audit before upgrading |
| Keys and credentials | Private CA/server keys never leave memory; raw qlogs ignored | Raw qlogs in `runtime/private/` can contain valid-lifetime resumption/reset material and must not be published |
| Published artifact | SHA-256 hashes in each result, independent semantic replay, mutation tests | Hashes detect changes relative to a trusted copy; an attacker controlling both can replace both |
| UI evidence | textContent/SVG text nodes, restrictive CSP, real HTML-like rendering test | Browser-only fixture proves tested paths, not a universal browser security guarantee |

All endpoint traffic is local. The lab does not scan external systems, inject traffic on another host, execute malware, edit firewall rules, install trust roots, configure routes or expose a public proxy. No production credentials are required.

Limits are per run: 7-second run context, 1-second handshake idle timeout, 1.2-second connection idle timeout, 6-second client read deadline, three incoming bidirectional streams, no incoming unidirectional streams, fixed 64 KiB stream receive windows and 256 KiB connection receive window, 50,000 journal events and 16 MiB per raw endpoint qlog. A logger overflow or trace failure prevents successful evidence publication.

The experiment implements transport diagnostics using established crypto/protocol libraries. It makes no compliance, internet hardening, production availability or high-scale throughput claim.
