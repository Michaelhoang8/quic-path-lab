"""Mutations prove the independent reconciler fails on corrupted evidence."""

import gzip
import hashlib
import json
from pathlib import Path
import shutil
import tempfile
import unittest

from reconcile import expected_policy, verify_run

ROOT = Path(__file__).resolve().parents[1]
RUNS = ROOT / "evidence" / "runs"


class ReconciliationMutations(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        source = next(RUNS.glob("loss-*"))
        self.directory = Path(self.temporary.name) / source.name
        shutil.copytree(source, self.directory)
        self.result_path = self.directory / "result.json"
        self.result = json.loads(self.result_path.read_bytes())

    def tearDown(self):
        self.temporary.cleanup()

    def save_result(self):
        self.result_path.write_text(json.dumps(self.result), encoding="utf-8")

    def mutate_events(self, mutate):
        path = self.directory / "events.jsonl"
        events = [json.loads(line) for line in path.read_bytes().splitlines()]
        mutate(events)
        raw = ("\n".join(json.dumps(row) for row in events) + "\n").encode()
        path.write_bytes(raw)
        self.result["event_sha256"] = hashlib.sha256(raw).hexdigest()
        self.save_result()

    def test_valid_capture_passes(self):
        self.assertTrue(verify_run(self.directory)["passed"])

    def test_event_hash_tampering_fails(self):
        with (self.directory / "events.jsonl").open("ab") as output:
            output.write(b"\n")
        with self.assertRaisesRegex(AssertionError, "event hash"):
            verify_run(self.directory)

    def test_payload_hash_tampering_fails(self):
        self.result["streams"][0]["sha256"] = "0" * 64
        self.save_result()
        with self.assertRaisesRegex(AssertionError, "prefix hash"):
            verify_run(self.directory)

    def test_statistic_tampering_fails(self):
        self.result["network"]["forward_order_inversions"] += 1
        self.save_result()
        with self.assertRaisesRegex(AssertionError, "reorder count"):
            verify_run(self.directory)

    def test_policy_reason_tampering_fails_even_after_rehash(self):
        def mutate(events):
            next(
                row
                for row in events
                if row["kind"] == "drop" and row["reason"] == "periodic_loss"
            )["reason"] = "blackout"

        self.mutate_events(mutate)
        with self.assertRaisesRegex(AssertionError, "fault decision"):
            verify_run(self.directory)

    def test_terminal_payload_tampering_fails_even_after_rehash(self):
        def mutate(events):
            next(row for row in events if row["kind"] == "forwarded")["bytes"] += 1

        self.mutate_events(mutate)
        with self.assertRaisesRegex(AssertionError, "payload identity"):
            verify_run(self.directory)

    def test_credential_leak_in_qlog_fails_even_after_rehash(self):
        record = self.result["traces"][0]
        path = self.directory / "traces" / record["path"]
        clean = gzip.decompress(path.read_bytes()).replace(
            b'"[redacted]"', b'"leaked-test-marker"', 1
        )
        raw = gzip.compress(clean)
        path.write_bytes(raw)
        record["sha256"] = hashlib.sha256(raw).hexdigest()
        self.save_result()
        with self.assertRaisesRegex(AssertionError, "credential field"):
            verify_run(self.directory)

    def test_unsent_loss_reference_fails_even_after_rehash(self):
        record = next(
            record
            for record in self.result["traces"]
            if record["event_counts"].get("recovery:packet_lost")
        )
        path = self.directory / "traces" / record["path"]
        rows = [
            json.loads(part)
            for part in gzip.decompress(path.read_bytes()).decode().split("\x1e")
            if part.strip()
        ]
        next(row for row in rows if row.get("name") == "recovery:packet_lost")["data"][
            "header"
        ]["packet_number"] = 999999
        raw = gzip.compress(
            "".join("\x1e" + json.dumps(row) + "\n" for row in rows).encode()
        )
        path.write_bytes(raw)
        record["sha256"] = hashlib.sha256(raw).hexdigest()
        self.save_result()
        with self.assertRaisesRegex(AssertionError, "unsent packet"):
            verify_run(self.directory)

    def test_false_release_verdict_fails(self):
        self.result["passed"] = False
        self.save_result()
        with self.assertRaisesRegex(AssertionError, "verdict mismatch"):
            verify_run(self.directory)

    def test_exact_clock_boundaries_and_explicit_arm_state(self):
        profile = self.result["profile"] | {
            "blackout_start_ms": 30,
            "blackout_duration_ms": 220,
            "drop_every": 0,
        }
        self.assertEqual(
            expected_policy(profile, 1, 29_999_999, 0, True), ("pass", 0, False)
        )
        self.assertEqual(
            expected_policy(profile, 1, 30_000_000, 0, True), ("blackout", 0, True)
        )
        self.assertEqual(
            expected_policy(profile, 1, 249_999_999, 0, True), ("blackout", 0, True)
        )
        self.assertEqual(
            expected_policy(profile, 1, 250_000_000, 0, True), ("pass", 0, False)
        )
        self.assertEqual(
            expected_policy(profile, 1, 0, 0, False),
            ("handshake_passthrough", 0, False),
        )
        self.assertEqual(expected_policy(profile, 1, 0, 0, True), ("pass", 0, False))


if __name__ == "__main__":
    unittest.main(verbosity=2)
