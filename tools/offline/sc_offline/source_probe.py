"""Lightweight upstream source version probe for staggered patch rollouts.

Zero third-party dependencies. Issues at most 5 tiny read-only HTTP requests
(small JSON / HEAD) to detect when any upstream Star Citizen data source
advances to a new game patch or updated localization file.
"""

from __future__ import annotations

import concurrent.futures
import email.utils
import json
import os
import re
import ssl
import urllib.request
from datetime import datetime, timezone
from pathlib import Path
from typing import Any

USER_AGENT = "SC_Search-monitor/1.0 (+https://github.com/NGU-forever/archangel-mcp)"
SEMVER_RE = re.compile(r"(\d+)\.(\d+)(?:\.(\d+))?")
SCCRAFT_VER_RE = re.compile(r"^(live|ptu)[-_ ]+(\d+\.\d+(?:\.\d+)?)(?:[-_ ](.+))?$", re.IGNORECASE)

VERSIONED_SOURCES = ("sccraft", "uex", "scmdb", "scw")
ALL_SOURCES = ("sccraft", "uex", "scmdb", "scw", "localization")


def _utc_now() -> str:
    return datetime.now(timezone.utc).replace(microsecond=0).isoformat().replace("+00:00", "Z")


def parse_semver(raw: str) -> tuple[int, int, int] | None:
    m = SEMVER_RE.search((raw or "").strip())
    if not m:
        return None
    return int(m.group(1)), int(m.group(2)), int(m.group(3) or 0)


def short_semver(raw: str) -> str:
    t = parse_semver(raw)
    if not t:
        return ""
    return f"{t[0]}.{t[1]}.{t[2]}"


def normalize_sccraft_version(raw: str) -> str:
    s = (raw or "").strip()
    if not s:
        return ""
    if re.match(r"^\d+\.\d+", s):
        return s
    m = SCCRAFT_VER_RE.match(s)
    if not m:
        return s
    ch = m.group(1).lower()
    ver = m.group(2)
    build = (m.group(3) or "").strip()
    return f"{ver}-{ch}.{build}" if build else f"{ver}-{ch}"


def _http_request(
    url: str,
    *,
    method: str = "GET",
    headers: dict[str, str] | None = None,
    timeout: float = 15.0,
    max_bytes: int = 200_000,
) -> tuple[int, dict[str, str], bytes]:
    hdrs = {"User-Agent": USER_AGENT, "Accept": "application/json, */*"}
    if headers:
        hdrs.update(headers)
    req = urllib.request.Request(url, headers=hdrs, method=method)
    ctx = ssl.create_default_context()
    with urllib.request.urlopen(req, timeout=timeout, context=ctx) as resp:
        data = b"" if method == "HEAD" else resp.read(max_bytes)
        return int(resp.status), {k.lower(): v for k, v in resp.headers.items()}, data


def _probe_sccraft() -> dict[str, Any]:
    _, _, body = _http_request("https://sc-craft.tools/api/versions")
    versions = json.loads(body.decode("utf-8"))
    if not isinstance(versions, list) or not versions:
        raise ValueError("empty versions list")
    chosen = None
    for item in versions:
        if str(item.get("channel", "")).lower() == "live" and item.get("active") == 1:
            chosen = item
            break
    if chosen is None:
        for item in versions:
            if str(item.get("channel", "")).lower() == "live":
                chosen = item
                break
    if chosen is None:
        chosen = versions[0]
    raw_ver = str(chosen.get("version") or "").strip()
    norm_ver = normalize_sccraft_version(raw_ver)
    return {
        "ok": True,
        "version": norm_ver,
        "raw_version": raw_ver,
        "fingerprint": norm_ver,
        "updated_at": str(chosen.get("created_at") or ""),
    }


def _probe_uex(token: str = "") -> dict[str, Any]:
    hdrs = {"Authorization": f"Bearer {token}"} if token else None
    _, _, body = _http_request("https://api.uexcorp.space/2.0/game_versions", headers=hdrs)
    env = json.loads(body.decode("utf-8"))
    data = env.get("data") if isinstance(env, dict) else None
    if not isinstance(data, dict):
        raise ValueError("unexpected game_versions payload")
    live = str(data.get("live") or "").strip()
    ptu = str(data.get("ptu") or "").strip()
    if not live:
        raise ValueError("empty live version")
    out: dict[str, Any] = {
        "ok": True,
        "version": live,
        "fingerprint": live,
    }
    if ptu:
        out["ptu"] = ptu
    return out


def _probe_scmdb() -> dict[str, Any]:
    last_err: Exception | None = None
    arr = None
    for url in (
        "https://raw.githubusercontent.com/KrovaxCode/SCMDB_DATA/main/data/versions.json",
        "https://scmdb.net/data/versions.json",
    ):
        try:
            _, _, body = _http_request(url)
            parsed = json.loads(body.decode("utf-8-sig"))
            if isinstance(parsed, list) and parsed:
                arr = parsed
                break
        except Exception as exc:
            last_err = exc
    if arr is None:
        raise last_err or RuntimeError("scmdb versions unavailable")
    live_ver = ""
    ptu_ver = ""
    for item in arr:
        v = str((item or {}).get("version") or "").strip()
        lv = v.lower()
        if not live_ver and "-live." in lv:
            live_ver = v
        elif not ptu_ver and "-ptu." in lv:
            ptu_ver = v
    chosen = live_ver or str((arr[0] or {}).get("version") or "").strip()
    if not chosen:
        raise ValueError("no valid version in scmdb versions.json")
    out: dict[str, Any] = {
        "ok": True,
        "version": chosen,
        "fingerprint": chosen,
    }
    if ptu_ver:
        out["ptu"] = ptu_ver
    return out


def _probe_scw() -> dict[str, Any]:
    _, _, body = _http_request(
        "https://api.star-citizen.wiki/api/items?page[size]=1&filter[type]=Shield"
    )
    env = json.loads(body.decode("utf-8"))
    data = env.get("data") if isinstance(env, dict) else None
    if not isinstance(data, list) or not data:
        raise ValueError("empty scw items response")
    first = data[0] if isinstance(data[0], dict) else {}
    ver = str(first.get("version") or "").strip()
    if not ver:
        raise ValueError("missing version on scw item")
    return {
        "ok": True,
        "version": ver,
        "fingerprint": ver,
        "updated_at": str(first.get("updated_at") or ""),
    }


def _probe_localization() -> dict[str, Any]:
    _, hdrs, _ = _http_request("https://ini.42kit.com/full/global.ini", method="HEAD")
    lm_raw = hdrs.get("last-modified", "").strip()
    cl_raw = hdrs.get("content-length", "").strip()
    lm_iso = lm_raw
    if lm_raw:
        try:
            dt = email.utils.parsedate_to_datetime(lm_raw)
            if dt.tzinfo is None:
                dt = dt.replace(tzinfo=timezone.utc)
            lm_iso = dt.astimezone(timezone.utc).replace(microsecond=0).isoformat().replace("+00:00", "Z")
        except Exception:
            pass
    fp = f"{lm_iso}|{cl_raw}" if (lm_iso or cl_raw) else ""
    if not fp:
        raise ValueError("missing Last-Modified and Content-Length")
    return {
        "ok": True,
        "version": lm_iso or "unknown",
        "fingerprint": fp,
        "last_modified": lm_iso,
        "content_length": int(cl_raw) if cl_raw.isdigit() else cl_raw,
    }


def probe_upstream(uex_token: str = "") -> dict[str, dict[str, Any]]:
    tasks = {
        "sccraft": _probe_sccraft,
        "uex": lambda: _probe_uex(uex_token),
        "scmdb": _probe_scmdb,
        "scw": _probe_scw,
        "localization": _probe_localization,
    }
    results: dict[str, dict[str, Any]] = {}
    with concurrent.futures.ThreadPoolExecutor(max_workers=len(tasks)) as pool:
        futs = {pool.submit(fn): name for name, fn in tasks.items()}
        for fut in concurrent.futures.as_completed(futs):
            name = futs[fut]
            try:
                results[name] = fut.result()
            except Exception as exc:
                results[name] = {"ok": False, "error": str(exc)}
    return {k: results[k] for k in ALL_SOURCES}


def evaluate_probe(
    current: dict[str, dict[str, Any]],
    prev_state: dict[str, Any] | None = None,
    *,
    force_reason: str = "",
) -> dict[str, Any]:
    prev_sources = (prev_state or {}).get("sources") or {}
    merged_sources: dict[str, dict[str, Any]] = {}
    changed_sources: list[dict[str, Any]] = []
    probe_errors: list[str] = []

    for name in ALL_SOURCES:
        cur = dict(current.get(name) or {})
        prev = prev_sources.get(name) if isinstance(prev_sources, dict) else None
        if cur.get("ok"):
            merged_sources[name] = cur
            prev_fp = str((prev or {}).get("fingerprint") or "")
            cur_fp = str(cur.get("fingerprint") or "")
            if prev is not None and prev_fp and cur_fp and prev_fp != cur_fp:
                changed_sources.append(
                    {
                        "source": name,
                        "prev": (prev or {}).get("version") or prev_fp,
                        "curr": cur.get("version") or cur_fp,
                    }
                )
        else:
            probe_errors.append(f"{name}: {cur.get('error', 'unknown error')}")
            # Preserve prior known-good state on transient network failure so we
            # neither false-trigger nor erase the baseline.
            if isinstance(prev, dict) and prev.get("fingerprint"):
                preserved = dict(prev)
                preserved["probe_error"] = cur.get("error", "")
                merged_sources[name] = preserved
            else:
                merged_sources[name] = cur

    # Determine highest semver across versioned sources.
    best_tuple: tuple[int, int, int] | None = None
    target_version = ""
    for name in VERSIONED_SOURCES:
        ver = str((merged_sources.get(name) or {}).get("version") or "")
        tup = parse_semver(ver)
        if tup and (best_tuple is None or tup > best_tuple):
            best_tuple = tup
            target_version = f"{tup[0]}.{tup[1]}.{tup[2]}"

    lagging_sources: list[dict[str, Any]] = []
    if best_tuple is not None:
        target_mm = (best_tuple[0], best_tuple[1])
        for name in VERSIONED_SOURCES:
            info = merged_sources.get(name) or {}
            ver = str(info.get("version") or "")
            tup = parse_semver(ver)
            if tup is None or (tup[0], tup[1]) < target_mm:
                lagging_sources.append({"source": name, "version": ver or "unknown"})

        # Check whether localization predates the newest source's cut to target_version.
        loc_info = merged_sources.get("localization") or {}
        loc_lm = str(loc_info.get("last_modified") or "")
        newest_cut = ""
        for name in VERSIONED_SOURCES:
            info = merged_sources.get(name) or {}
            tup = parse_semver(str(info.get("version") or ""))
            ua = str(info.get("updated_at") or "")
            if tup and (tup[0], tup[1]) == target_mm and ua:
                if not newest_cut or ua < newest_cut:
                    newest_cut = ua
        if loc_lm and newest_cut and loc_lm < newest_cut:
            lagging_sources.append({"source": "localization", "version": loc_lm})

    no_baseline = not isinstance(prev_state, dict) or not prev_sources
    reasons: list[str] = []
    if no_baseline:
        reasons.append("no previous sources_state.json baseline")
    if changed_sources:
        reasons.append(
            "upstream updated: "
            + ", ".join(f"{c['source']} ({c['prev']} -> {c['curr']})" for c in changed_sources)
        )
    if force_reason:
        reasons.append(force_reason)

    should_run = bool(reasons)
    is_transition = len(lagging_sources) > 0

    return {
        "ok": True,
        "checked_at": _utc_now(),
        "target_version": target_version,
        "should_run": should_run,
        "is_transition": is_transition,
        "reasons": reasons,
        "changed_sources": changed_sources,
        "lagging_sources": lagging_sources,
        "probe_errors": probe_errors,
        "sources": merged_sources,
    }


def render_probe_markdown(result: dict[str, Any]) -> str:
    target = result.get("target_version") or "unknown"
    target_tup = parse_semver(target)
    lagging_names = {x["source"] for x in result.get("lagging_sources") or []}
    changed_map = {x["source"]: x for x in result.get("changed_sources") or []}

    lines = [
        "## Upstream Source Alignment",
        "",
        f"- **Target Patch**: `{target}` | **Checked**: `{result.get('checked_at', '')}`",
        f"- **Sync Triggered**: `{result.get('should_run')}` | **Transition Window**: `{result.get('is_transition')}`",
    ]
    if result.get("reasons"):
        lines.append("- **Reason**: " + "; ".join(result["reasons"]))
    lines += [
        "",
        "| Source | Current Version / Stamp | Status | Notes |",
        "| :--- | :--- | :--- | :--- |",
    ]
    for name in ALL_SOURCES:
        info = (result.get("sources") or {}).get(name) or {}
        ver = str(info.get("version") or "unknown")
        notes: list[str] = []
        if info.get("ptu"):
            notes.append(f"PTU: `{info['ptu']}`")
        if info.get("probe_error"):
            notes.append(f"transient error (kept prev): {info['probe_error']}")
        elif not info.get("ok", True):
            notes.append(f"error: {info.get('error', 'failed')}")

        if name in changed_map:
            c = changed_map[name]
            status = "UPDATED"
            notes.insert(0, f"`{c['prev']}` -> `{c['curr']}`")
        elif name in lagging_names:
            status = f"Waiting for {target}"
        elif name in VERSIONED_SOURCES and target_tup:
            status = f"Aligned ({target})"
        else:
            status = "Current"

        lines.append(f"| `{name}` | `{ver}` | {status} | {'; '.join(notes) or '-'} |")

    return "\n".join(lines) + "\n"


def run_probe(
    *,
    prev_path: str | Path | None = None,
    out_path: str | Path | None = None,
    summary_out: str | Path | None = None,
    uex_token: str = "",
    force_reason: str = "",
) -> dict[str, Any]:
    prev_state = None
    if prev_path and Path(prev_path).is_file():
        try:
            prev_state = json.loads(Path(prev_path).read_text(encoding="utf-8"))
        except Exception:
            prev_state = None
    if not uex_token:
        uex_token = os.environ.get("UEX_API_TOKEN", "").strip()
    current = probe_upstream(uex_token=uex_token)
    result = evaluate_probe(current, prev_state, force_reason=force_reason)
    if out_path:
        p = Path(out_path)
        p.parent.mkdir(parents=True, exist_ok=True)
        p.write_text(json.dumps(result, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    if summary_out:
        p = Path(summary_out)
        p.parent.mkdir(parents=True, exist_ok=True)
        p.write_text(render_probe_markdown(result), encoding="utf-8")
    return result
