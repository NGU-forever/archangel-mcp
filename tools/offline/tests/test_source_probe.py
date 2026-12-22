from __future__ import annotations

import io
import json
import sqlite3
import ssl
import tempfile
import unittest
import urllib.error
from datetime import datetime, timedelta, timezone
from pathlib import Path
from unittest import mock

from sc_offline import gate, source_probe


def _sample_current(
    *,
    scmdb_ver: str = "4.10.3-live.13220821",
    scw_ver: str = "4.10.3-LIVE.13165946",
    loc_lm: str = "2026-11-15T13:35:28Z",
    loc_len: int = 10228179,
) -> dict:
    return {
        "sccraft": {
            "ok": True,
            "version": "5.0.0-live.13468618",
            "fingerprint": "5.0.0-live.13468618",
            "updated_at": "2026-12-19T08:16:22.000Z",
        },
        "uex": {
            "ok": True,
            "version": "5.0.0",
            "fingerprint": "5.0.0",
        },
        "scmdb": {
            "ok": True,
            "version": scmdb_ver,
            "fingerprint": scmdb_ver,
        },
        "scw": {
            "ok": True,
            "version": scw_ver,
            "fingerprint": scw_ver,
        },
        "localization": {
            "ok": True,
            "version": loc_lm,
            "fingerprint": f"{loc_lm}|{loc_len}",
            "last_modified": loc_lm,
            "content_length": loc_len,
        },
    }


class SourceProbeTests(unittest.TestCase):
    def test_probe_initial_baseline_and_transition_detection(self) -> None:
        res = source_probe.evaluate_probe(_sample_current(), prev_state=None)
        self.assertTrue(res["should_run"])
        self.assertEqual(res["target_version"], "5.0.0")
        self.assertTrue(res["is_transition"])
        lagging = {x["source"] for x in res["lagging_sources"]}
        self.assertEqual(lagging, {"scmdb", "scw", "localization"})
        md = source_probe.render_probe_markdown(res)
        self.assertIn("Waiting for 5.0.0", md)

    def test_probe_skips_when_unchanged_and_triggers_when_lagging_source_updates(self) -> None:
        baseline = source_probe.evaluate_probe(_sample_current(), prev_state=None)

        same = source_probe.evaluate_probe(_sample_current(), prev_state=baseline)
        self.assertFalse(same["should_run"])
        self.assertEqual(same["changed_sources"], [])

        updated = source_probe.evaluate_probe(
            _sample_current(scmdb_ver="5.0.0-live.13500001"),
            prev_state=baseline,
        )
        self.assertTrue(updated["should_run"])
        self.assertEqual([c["source"] for c in updated["changed_sources"]], ["scmdb"])
        lagging = {x["source"] for x in updated["lagging_sources"]}
        self.assertNotIn("scmdb", lagging)
        self.assertEqual(lagging, {"scw", "localization"})

    def test_probe_transient_error_preserves_baseline_without_false_trigger(self) -> None:
        baseline = source_probe.evaluate_probe(_sample_current(), prev_state=None)
        flaky = _sample_current()
        flaky["scw"] = {"ok": False, "error": "timed out"}

        res = source_probe.evaluate_probe(flaky, prev_state=baseline)
        self.assertFalse(res["should_run"])
        self.assertEqual(res["sources"]["scw"]["fingerprint"], "4.10.3-LIVE.13165946")
        self.assertEqual(len(res["probe_errors"]), 1)

    def test_gate_transition_mode_softens_minor_zh_dip_but_blocks_collapse(self) -> None:
        stats = {
            "quick_check": ["ok"],
            "fk_errors": 0,
            "entities_total": 5000,
            "prices_total": 5000,
            "prices_with_ts": 5000,
            "prices_max_ts": "",
            "ship_total": 300,
            "ship_cargo": 250,
            "mission_total": 1000,
            "mission_reward": 900,
            "item_total": 2000,
            "item_typed": 2000,
            "loc_total": 500,
            "loc_ancestry": 500,
            "kind_counts": {"ship": 300, "item": 2000, "blueprint": 1000},
            "zh_counts": {"ship": 225, "item": 1800, "blueprint": 850},
        }
        err_strict, _ = gate.check_contracts(stats, transition_mode=False)
        self.assertTrue(any("ship display_zh coverage" in e for e in err_strict))

        err_trans, warn_trans = gate.check_contracts(stats, transition_mode=True)
        self.assertEqual(err_trans, [])
        self.assertTrue(any("[transition]" in w and "ship display_zh coverage" in w for w in warn_trans))

        stats["zh_counts"]["ship"] = 100
        err_collapse, _ = gate.check_contracts(stats, transition_mode=True)
        self.assertTrue(any("ship display_zh coverage" in e for e in err_collapse))

    def test_probe_max_age_triggers_periodic_refresh_despite_cron_delay(self) -> None:
        t0 = datetime(2026, 12, 19, 17, 30, tzinfo=timezone.utc)
        baseline = source_probe.evaluate_probe(_sample_current(), prev_state=None, now=t0)
        baseline["synced_at"] = "2026-12-19T17:32:00Z"

        before = source_probe.evaluate_probe(
            _sample_current(),
            prev_state=baseline,
            max_age_hours=6.5 * 24.0,
            now=t0 + timedelta(days=6),
        )
        self.assertFalse(before["should_run"])

        after = source_probe.evaluate_probe(
            _sample_current(),
            prev_state=baseline,
            max_age_hours=6.5 * 24.0,
            now=t0 + timedelta(days=6, hours=15),
        )
        self.assertTrue(after["should_run"])
        self.assertTrue(any("periodic refresh" in r for r in after["reasons"]))

    def test_probe_recovery_from_failed_source_triggers_sync(self) -> None:
        baseline = source_probe.evaluate_probe(_sample_current(), prev_state=None)
        baseline["sources"]["scw"] = {"ok": False, "error": "ingest incomplete"}

        res = source_probe.evaluate_probe(_sample_current(scw_ver="5.0.0-LIVE.13500000"), prev_state=baseline)
        self.assertTrue(res["should_run"])
        self.assertEqual([c["source"] for c in res["changed_sources"]], ["scw"])
        self.assertEqual(res["changed_sources"][0]["prev"], "missing")

    def test_reconcile_probe_reverts_failed_source_to_prev_baseline(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            db_path = root / "sc.sqlite"
            conn = sqlite3.connect(db_path)
            conn.execute(
                "CREATE TABLE ingest_runs ("
                "id INTEGER PRIMARY KEY, source TEXT, game_version TEXT, status TEXT, row_count INT)"
            )
            conn.executemany(
                "INSERT INTO ingest_runs (source, game_version, status, row_count) VALUES (?, ?, ?, ?)",
                [
                    ("sccraft", "5.0.0-live.13468618", "ok", 1711),
                    ("uex", "5.0.0", "ok", 14871),
                    ("scmdb", "5.0.0-live.13468618", "ok", 3937),
                    ("scw_api", "scw-live", "ok", 311),
                    ("scw_items", "5.0.0-LIVE", "failed", 0),
                    ("localization", "localization-full", "ok", 15084),
                ],
            )
            conn.commit()
            conn.close()

            prev_state = source_probe.evaluate_probe(_sample_current(scw_ver="4.10.3-LIVE.13165946"), prev_state=None)
            curr_state = source_probe.evaluate_probe(
                _sample_current(scw_ver="5.0.0-LIVE.13500000"), prev_state=prev_state
            )
            prev_path = root / "prev_sources_state.json"
            state_path = root / "sources_state.json"
            summary_path = root / "probe_summary.md"
            prev_path.write_text(json.dumps(prev_state), encoding="utf-8")
            state_path.write_text(json.dumps(curr_state), encoding="utf-8")

            rec = source_probe.reconcile_probe_state(
                db_path, state_path, prev_path=prev_path, summary_out=summary_path
            )
            self.assertEqual(len(rec["reverted_sources"]), 1)
            self.assertEqual(rec["reverted_sources"][0]["source"], "scw")
            self.assertEqual(rec["reverted_sources"][0]["action"], "reverted_to_prev")

            reconciled = json.loads(state_path.read_text(encoding="utf-8"))
            self.assertEqual(reconciled["sources"]["scw"]["version"], "4.10.3-LIVE.13165946")
            self.assertIn("Post-Sync Reconciliation", summary_path.read_text(encoding="utf-8"))

            # Next probe must see scw as still updated and retry.
            next_probe = source_probe.evaluate_probe(
                _sample_current(scw_ver="5.0.0-LIVE.13500000"), prev_state=reconciled
            )
            self.assertTrue(next_probe["should_run"])
            self.assertEqual([c["source"] for c in next_probe["changed_sources"]], ["scw"])

            # Without a prior baseline, failed source is cleared so next probe retries too.
            state_path.write_text(json.dumps(curr_state), encoding="utf-8")
            rec_no_prev = source_probe.reconcile_probe_state(db_path, state_path)
            self.assertEqual(rec_no_prev["reverted_sources"][0]["action"], "cleared")
            cleared = json.loads(state_path.read_text(encoding="utf-8"))
            self.assertFalse(cleared["sources"]["scw"]["ok"])
            retry_probe = source_probe.evaluate_probe(
                _sample_current(scw_ver="5.0.0-LIVE.13500000"), prev_state=cleared
            )
            self.assertTrue(retry_probe["should_run"])

    def test_http_request_retries_on_transient_ssl_eof_and_skips_404(self) -> None:
        class _FakeResp:
            status = 200
            headers = {"Content-Type": "application/json"}

            def read(self, _n: int) -> bytes:
                return b'{"ok":true}'

            def __enter__(self):
                return self

            def __exit__(self, *args):
                return False

        calls = {"n": 0}

        def _flaky_urlopen(*args, **kwargs):
            calls["n"] += 1
            if calls["n"] == 1:
                raise ssl.SSLError("EOF occurred in violation of protocol")
            return _FakeResp()

        with mock.patch("urllib.request.urlopen", side_effect=_flaky_urlopen):
            status, _, body = source_probe._http_request("https://example.invalid", retries=2, backoff=0.0)
        self.assertEqual(status, 200)
        self.assertEqual(body, b'{"ok":true}')
        self.assertEqual(calls["n"], 2)

        calls_404 = {"n": 0}

        def _not_found(*args, **kwargs):
            calls_404["n"] += 1
            raise urllib.error.HTTPError("https://example.invalid", 404, "Not Found", {}, None)

        with mock.patch("urllib.request.urlopen", side_effect=_not_found):
            with self.assertRaises(urllib.error.HTTPError):
                source_probe._http_request("https://example.invalid", retries=2, backoff=0.0)
        self.assertEqual(calls_404["n"], 1)


if __name__ == "__main__":
    unittest.main()
