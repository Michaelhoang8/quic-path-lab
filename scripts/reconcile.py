"""Independent stdlib-only verifier; imports no Go or application helpers."""

from __future__ import annotations

import argparse
from collections import Counter, defaultdict
from datetime import datetime, timezone
import gzip
import hashlib
import json
from pathlib import Path
import statistics


def require(condition, message):
    if not condition:
        raise AssertionError(message)


def digest(raw):
    return hashlib.sha256(raw).hexdigest()


def quantile(values, fraction):
    ordered = sorted(values)
    position = (len(ordered) - 1) * fraction
    lower = int(position)
    upper = min(lower + 1, len(ordered) - 1)
    return ordered[lower] + (ordered[upper] - ordered[lower]) * (position - lower)


def validate_privacy(value):
    redactions = 0
    if isinstance(value, dict):
        for key, item in value.items():
            if key in {"token", "stateless_reset_token", "key", "secret"}:
                require(
                    item == "[redacted]", f"qlog credential field not redacted: {key}"
                )
                redactions += 1
            else:
                redactions += validate_privacy(item)
    elif isinstance(value, list):
        redactions += sum(validate_privacy(item) for item in value)
    return redactions


def packet_key(event):
    header = event["data"]["header"]
    return header["packet_type"], header["packet_number"]


def read_trace(directory, record):
    raw = (directory / "traces" / record["path"]).read_bytes()
    require(digest(raw) == record["sha256"], "sanitized qlog hash mismatch")
    rows = [
        json.loads(part)
        for part in gzip.decompress(raw).decode().split("\x1e")
        if part.strip()
    ]
    require(
        rows[0]["trace"]["implementation"]["version"] == "v0.66.0",
        "unrecognized qlog implementation",
    )
    require(
        rows[0]["trace"]["vantage_point"]["type"] == record["endpoint"],
        "wrong vantage point",
    )
    require(
        sum(validate_privacy(row) for row in rows) == record["redacted_fields"],
        "redaction count mismatch",
    )
    counts = Counter(row["name"] for row in rows if "name" in row)
    require(dict(counts) == record["event_counts"], "qlog event counts mismatch")
    require(sum(counts.values()) == record["events"], "qlog total mismatch")
    sent = {
        packet_key(row) for row in rows if row.get("name") == "transport:packet_sent"
    }
    lost = [
        packet_key(row) for row in rows if row.get("name") == "recovery:packet_lost"
    ]
    require(
        all(packet in sent for packet in lost),
        "loss declaration references unsent packet",
    )
    return rows, sent, counts


def expected_policy(profile, ordinal, ingress_ns, arm_ns, armed):
    if not armed or ingress_ns < arm_ns:
        return "handshake_passthrough", 0, False
    since = ingress_ns - arm_ns
    if profile["permanent"] or profile["blackout_duration_ms"]:
        if since >= profile["blackout_start_ms"] * 1_000_000 and (
            profile["permanent"]
            or since
            < (profile["blackout_start_ms"] + profile["blackout_duration_ms"])
            * 1_000_000
        ):
            return "blackout", 0, True
    if profile["drop_every"] and ordinal % profile["drop_every"] == 0:
        return "periodic_loss", 0, True
    delay = profile["delay_ms"]
    reason = "fixed_delay" if delay else "pass"
    if profile["hold_every"] and ordinal % profile["hold_every"] == 0:
        delay += profile["hold_ms"]
        reason = "reorder_hold"
    return reason, delay, False


def verify_run(directory):
    result_raw = (directory / "result.json").read_bytes()
    result = json.loads(result_raw)
    require(result["id"] == directory.name, "run identity mismatch")
    raw = (directory / result["event_path"]).read_bytes()
    require(digest(raw) == result["event_sha256"], "event hash mismatch")
    events = [json.loads(line) for line in raw.splitlines()]
    require(
        [e["sequence"] for e in events] == list(range(1, len(events) + 1)),
        "noncontiguous ledger",
    )
    require(
        all(a["at_ms"] <= b["at_ms"] for a, b in zip(events, events[1:])),
        "journal clock regression",
    )
    armed = [e for e in events if e["kind"] == "faults_armed"]
    require(len(armed) == 1, "exactly one fault arm required")
    arm = armed[0]["reference_ms"]
    arm_ns = armed[0]["reference_ns"]
    require(arm == arm_ns / 1_000_000, "arm clock representations differ")
    require(
        any(
            e["kind"] == "handshake_authenticated" and e["at_ms"] <= arm for e in events
        ),
        "faults precede authentication",
    )
    ingress = {e["packet"]: e for e in events if e["kind"] == "ingress"}
    require(
        len(ingress) == sum(e["kind"] == "ingress" for e in events),
        "duplicate ingress identity",
    )
    terminals = defaultdict(list)
    scheduled = {}
    ordinals = defaultdict(set)
    delays = []
    highest = defaultdict(int)
    inversions = 0
    for event in events:
        kind = event["kind"]
        if kind == "scheduled":
            require(event["packet"] not in scheduled, "double scheduling")
            scheduled[event["packet"]] = event
        if kind not in {"drop", "forwarded"}:
            continue
        terminals[event["packet"]].append(event)
        arrival = ingress[event["packet"]]
        require(event["direction"] == arrival["direction"], "direction changed")
        require(
            event["bytes"] == arrival["bytes"] and event["sha256"] == arrival["sha256"],
            "payload identity changed in proxy",
        )
        require(event["at_ms"] >= arrival["at_ms"], "terminal precedes ingress")
        if event.get("ordinal", 0):
            ordinal = event["ordinal"]
            require(
                ordinal not in ordinals[event["direction"]],
                "duplicate directional ordinal",
            )
            ordinals[event["direction"]].add(ordinal)
            decision = scheduled.get(event["packet"], event)
            require(
                arrival["ingress_ms"] == arrival["ingress_ns"] / 1_000_000,
                "ingress clock representations differ",
            )
            reason, delay, drop = expected_policy(
                result["profile"],
                ordinal,
                arrival["ingress_ns"],
                arm_ns,
                decision["policy_armed"],
            )
            if event["reason"] != "shutdown":
                require(
                    decision["reason"] == reason,
                    "fault decision differs from independent policy",
                )
                require((kind == "drop") == drop, "incorrect policy terminal")
            if event["packet"] in scheduled:
                require(
                    not drop and decision["reason"] == reason,
                    "dropped packet was scheduled",
                )
                require(
                    abs(decision.get("delay_ms", 0) - delay) < 1e-6,
                    "scheduled delay mismatch",
                )
                require(
                    abs(decision["scheduled_ms"] - arrival["ingress_ms"] - delay)
                    < 1e-6,
                    "due time mismatch",
                )
        if kind == "forwarded":
            require(event["packet"] in scheduled, "forwarded without schedule")
            require(
                event["at_ms"] + 1e-6 >= event["scheduled_ms"],
                "forwarded before due time",
            )
            require(
                event.get("delay_ms", 0) + 1e-6
                >= scheduled[event["packet"]].get("delay_ms", 0),
                "measured delay below policy",
            )
            delays.append(event.get("delay_ms", 0))
            direction = event["direction"]
            inversions += event["ordinal"] < highest[direction]
            highest[direction] = max(highest[direction], event["ordinal"])
    require(set(terminals) == set(ingress), "unaccounted ingress or invented terminal")
    require(
        all(len(items) == 1 for items in terminals.values()),
        "multiple terminals for one datagram",
    )
    for values in ordinals.values():
        require(values == set(range(1, max(values) + 1)), "ordinal gap")
    counts = Counter(e["kind"] for e in events)
    drops = Counter(e["reason"] for e in events if e["kind"] == "drop")
    stats = result["network"]
    require(stats["ingress_datagrams"] == len(ingress), "ingress total mismatch")
    require(
        stats["forwarded_datagrams"] == counts["forwarded"], "forward total mismatch"
    )
    require(stats["dropped_datagrams"] == counts["drop"], "drop total mismatch")
    require(stats["drop_reasons"] == dict(drops), "drop reason counts mismatch")
    require(stats["forward_order_inversions"] == inversions, "reorder count mismatch")
    require(
        abs(stats["median_proxy_delay_ms"] - statistics.median(delays)) < 1e-8,
        "median mismatch",
    )
    require(
        abs(stats["p95_proxy_delay_ms"] - quantile(delays, 0.95)) < 1e-8, "p95 mismatch"
    )
    previous = {}
    gap = 0
    for event in events:
        if event["kind"] == "client_progress":
            stream = event["stream"]
            if stream in previous:
                gap = max(gap, event["at_ms"] - previous[stream])
            previous[stream] = event["at_ms"]
    require(abs(gap - stats["maximum_progress_gap_ms"]) < 1e-8, "progress gap mismatch")
    for stream in result["streams"]:
        payload = bytes(
            (offset * 31 + stream["fixture"] * 17) % 251 for offset in range(262144)
        )
        require(stream["expected_bytes"] == len(payload), "unexpected fixture length")
        require(
            stream["expected_sha256"] == digest(payload),
            "expected fixture hash mismatch",
        )
        require(
            stream["sha256"] == digest(payload[: stream["received_bytes"]]),
            "received prefix hash mismatch",
        )
        progress = [
            e
            for e in events
            if e["kind"] == "client_progress" and e["stream"] == stream["stream_id"]
        ]
        total = 0
        for event in progress:
            total += event["bytes"]
            require(event["total_bytes"] == total, "stream progress not cumulative")
        require(total == stream["received_bytes"], "stream ledger/result mismatch")
        require(
            not stream["complete"] or total == len(payload),
            "partial stream called complete",
        )
    traces = {}
    for record in result["traces"]:
        traces[record["endpoint"]] = read_trace(directory, record)
    require(set(traces) == {"client", "server"}, "two real endpoint traces required")
    peer_packets = 0
    ack_packets = 0
    cancellation_frames = 0
    for endpoint, (rows, own_sent, _) in traces.items():
        peer_sent = traces["server" if endpoint == "client" else "client"][1]
        for row in rows:
            name = row.get("name")
            if name == "transport:packet_received":
                require(
                    packet_key(row) in peer_sent,
                    "received packet has no peer send evidence",
                )
                peer_packets += 1
            if name not in {"transport:packet_sent", "transport:packet_received"}:
                continue
            for frame in row["data"].get("frames", []):
                if frame["frame_type"] in {"stop_sending", "reset_stream"}:
                    cancellation_frames += 1
                if name == "transport:packet_sent" and frame["frame_type"] == "ack":
                    kind = row["data"]["header"]["packet_type"]
                    for pair in frame["acked_ranges"]:
                        lower, upper = pair[0], pair[-1]
                        require(upper - lower < 100000, "unbounded ACK range")
                        for packet in range(lower, upper + 1):
                            require(
                                (kind, packet) in peer_sent,
                                "ACK references unsent peer packet",
                            )
                            ack_packets += 1
    lost = sum(item[2]["recovery:packet_lost"] for item in traces.values())
    checks = {
        "certificate_chain_name_and_ALPN_verified": result["certificate_verified"]
        and result["tls_version"] == "1.3",
        "all_ingress_datagrams_accounted": len(ingress)
        == counts["forwarded"] + counts["drop"],
        "no_proxy_capacity_loss": drops["scheduler_capacity"]
        == drops["ingress_capacity"]
        == 0,
        "three_stream_results": len(result["streams"]) == 3,
    }
    complete = sum(stream["complete"] for stream in result["streams"])
    profile = result["profile"]["id"]
    if profile == "blackhole":
        checks["persistent_blackout_times_out"] = (
            complete == 0
            and all(s.get("error") == "idle_timeout" for s in result["streams"])
            and drops["blackout"] > 0
        )
    elif profile == "cancel":
        checks["cancel_isolated_from_other_streams"] = (
            complete == 2 and sum(s["cancelled"] for s in result["streams"]) == 1
        )
        require(cancellation_frames > 0, "cancellation has no native protocol evidence")
    else:
        checks["three_complete_matching_payloads"] = complete == 3
    if profile == "loss":
        checks["actual_drop_and_transport_loss_observed"] = (
            drops["periodic_loss"] > 0 and lost > 0
        )
    if profile == "reorder":
        checks["actual_forward_order_changed"] = inversions > 0
    if profile == "outage":
        checks["blackout_recovery_is_observed"] = (
            drops["blackout"] > 0 and gap >= 100 and complete == 3
        )
    if profile == "delay":
        checks["configured_delay_observed"] = statistics.median(delays) >= 15
    require(
        result["assertions"] == checks,
        "release assertions differ from independent recomputation",
    )
    require(result["passed"] == all(checks.values()), "release verdict mismatch")
    return {
        "id": result["id"],
        "profile": profile,
        "result_sha256": digest(result_raw),
        "event_sha256": digest(raw),
        "ledger_events": len(events),
        "datagrams": len(ingress),
        "injected_drops": drops["blackout"] + drops["periodic_loss"],
        "cleanup_discards": drops["shutdown"],
        "transport_declared_losses": lost,
        "peer_received_packets_reconciled": peer_packets,
        "acknowledged_packet_references_reconciled": ack_packets,
        "cancellation_frames": cancellation_frames,
        "forward_order_inversions": inversions,
        "median_proxy_delay_ms": statistics.median(delays),
        "maximum_progress_gap_ms": gap,
        "duration_ms": result["duration_ms"],
        "passed": all(checks.values()),
    }


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--runs", type=Path, default=Path("evidence/runs"))
    parser.add_argument(
        "--output", type=Path, default=Path("evidence/independent-reconciliation.json")
    )
    args = parser.parse_args()
    suite = json.loads((args.runs / "suite.json").read_bytes())
    reports = [verify_run(args.runs / name) for name in suite["run_ids"]]
    require(all(suite["boundary_drills"]["checks"].values()), "boundary drills failed")
    require(
        all(report["passed"] for report in reports) and suite["passed"],
        "suite gate failed",
    )
    report = {
        "schema_version": 1,
        "verified_utc": datetime.now(timezone.utc).isoformat(),
        "method": "Independent Python standard-library implementation; no application helpers. Recomputes fixture hashes, packet conservation, policy, delay/order/progress, qlog event and packet-number/ACK provenance, and release assertions.",
        "limitations": "Does not independently authenticate TLS from encrypted packets, measure physical wire arrival, or prove a one-to-one mapping between proxy datagrams and QUIC packets. TLS rejection and stream-credit drills are retained executed application evidence, not re-executed by this verifier.",
        "runs": reports,
        "totals": {
            key: sum(r[key] for r in reports)
            for key in [
                "ledger_events",
                "datagrams",
                "injected_drops",
                "cleanup_discards",
                "transport_declared_losses",
                "peer_received_packets_reconciled",
                "acknowledged_packet_references_reconciled",
            ]
        },
        "passed": True,
    }
    args.output.parent.mkdir(parents=True, exist_ok=True)
    args.output.write_text(
        json.dumps(report, indent=2) + "\n", encoding="utf-8", newline="\n"
    )
    print(
        json.dumps({"runs": len(reports), "totals": report["totals"], "passed": True})
    )


if __name__ == "__main__":
    main()
