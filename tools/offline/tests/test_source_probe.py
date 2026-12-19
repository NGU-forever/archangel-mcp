from __future__ import annotations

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


def test_probe_initial_baseline_and_transition_detection():
    res = source_probe.evaluate_probe(_sample_current(), prev_state=None)
    assert res["should_run"] is True
    assert res["target_version"] == "5.0.0"
    assert res["is_transition"] is True
    lagging = {x["source"] for x in res["lagging_sources"]}
    assert lagging == {"scmdb", "scw", "localization"}
    md = source_probe.render_probe_markdown(res)
    assert "Waiting for 5.0.0" in md


def test_probe_skips_when_unchanged_and_triggers_when_lagging_source_updates():
    baseline = source_probe.evaluate_probe(_sample_current(), prev_state=None)

    same = source_probe.evaluate_probe(_sample_current(), prev_state=baseline)
    assert same["should_run"] is False
    assert same["changed_sources"] == []

    # scmdb later releases 5.0.0-live
    updated = source_probe.evaluate_probe(
        _sample_current(scmdb_ver="5.0.0-live.13500001"),
        prev_state=baseline,
    )
    assert updated["should_run"] is True
    assert [c["source"] for c in updated["changed_sources"]] == ["scmdb"]
    lagging = {x["source"] for x in updated["lagging_sources"]}
    assert "scmdb" not in lagging
    assert lagging == {"scw", "localization"}


def test_probe_transient_error_preserves_baseline_without_false_trigger():
    baseline = source_probe.evaluate_probe(_sample_current(), prev_state=None)
    flaky = _sample_current()
    flaky["scw"] = {"ok": False, "error": "timed out"}

    res = source_probe.evaluate_probe(flaky, prev_state=baseline)
    assert res["should_run"] is False
    assert res["sources"]["scw"]["fingerprint"] == "4.10.3-LIVE.13165946"
    assert len(res["probe_errors"]) == 1


def test_gate_transition_mode_softens_minor_zh_dip_but_blocks_collapse():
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
        "zh_counts": {"ship": 225, "item": 1800, "blueprint": 850},  # ship zh = 75%
    }
    err_strict, _ = gate.check_contracts(stats, transition_mode=False)
    assert any("ship display_zh coverage" in e for e in err_strict)

    err_trans, warn_trans = gate.check_contracts(stats, transition_mode=True)
    assert err_trans == []
    assert any("[transition]" in w and "ship display_zh coverage" in w for w in warn_trans)

    # Catastrophic ZH drop (< 60%) must still block even in transition mode.
    stats["zh_counts"]["ship"] = 100  # 33%
    err_collapse, _ = gate.check_contracts(stats, transition_mode=True)
    assert any("ship display_zh coverage" in e for e in err_collapse)
