#!/usr/bin/env python3
"""TTAPI Public Gallery automated aesthetic curation & human-like seed-like scheduler.

Runs cleanly on Linux servers via systemd timer or cron with zero third-party packages.
Secrets are loaded from environment variables or mode-0600 secret files, never logged.
"""

from __future__ import annotations

import argparse
import fcntl
import json
import os
import random
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
import uuid
from datetime import datetime, timezone
from pathlib import Path
from typing import Any

from evaluator import GalleryEvaluator
from planner import (
    assign_item_plan,
    expected_seed_likes_at,
    hour_activity_weight,
    organic_daily_budget_factor,
    select_actions_for_run,
)
from state_store import ItemRecord, StateStore, utc_now_iso


class GalleryAPIClient:
    def __init__(self, base_url: str, admin_key: str, timeout_sec: float = 20.0) -> None:
        self.base_url = base_url.rstrip("/")
        self.admin_key = admin_key
        self.timeout_sec = timeout_sec

    def _request(self, method: str, path: str, body: dict[str, Any] | None = None) -> dict[str, Any]:
        url = f"{self.base_url}{path}"
        headers = {
            "x-api-key": self.admin_key,
            "User-Agent": "ttapi-gallery-auto-like/1.0",
            "Accept": "application/json",
        }
        data: bytes | None = None
        if body is not None:
            data = json.dumps(body, ensure_ascii=False).encode("utf-8")
            headers["Content-Type"] = "application/json"

        req = urllib.request.Request(url, data=data, method=method, headers=headers)
        try:
            with urllib.request.urlopen(req, timeout=self.timeout_sec) as resp:
                raw = json.loads(resp.read().decode("utf-8"))
        except urllib.error.HTTPError as exc:
            err_body = exc.read().decode("utf-8", errors="replace")[:300]
            raise RuntimeError(f"HTTP {exc.code} on {method} {path}: {err_body}") from exc

        if isinstance(raw, dict) and "code" in raw and raw["code"] != 0:
            raise RuntimeError(f"API error on {method} {path}: {raw.get('message') or raw}")
        if isinstance(raw, dict) and "data" in raw and isinstance(raw["data"], dict):
            return raw["data"]
        if isinstance(raw, dict):
            return raw
        raise RuntimeError(f"unexpected response shape from {method} {path}")

    def list_candidates(self, *, limit: int = 120, max_age_days: int = 14) -> dict[str, Any]:
        all_items: list[dict[str, Any]] = []
        offset = 0
        meta: dict[str, Any] = {}
        while True:
            page_limit = min(200, max(1, limit - len(all_items)))
            qs = urllib.parse.urlencode(
                {"limit": page_limit, "offset": offset, "max_age_days": max_age_days}
            )
            page = self._request("GET", f"/api/v1/admin/gallery/auto-like/candidates?{qs}")
            meta = page
            items = page.get("items") or []
            all_items.extend(items)
            if not page.get("has_more") or not items or len(all_items) >= limit:
                break
            offset += len(items)
        meta["items"] = all_items
        return meta

    def apply_seed_like(
        self,
        *,
        public_id: str,
        idempotency_key: str,
        delta: int,
        quality_tier: str,
        quality_score: int,
        reason: str,
        bot_actor: str,
    ) -> dict[str, Any]:
        safe_id = urllib.parse.quote(public_id, safe="")
        return self._request(
            "POST",
            f"/api/v1/admin/gallery/items/{safe_id}/seed-like",
            {
                "idempotency_key": idempotency_key,
                "delta": delta,
                "quality_tier": quality_tier,
                "quality_score": quality_score,
                "reason": reason,
                "bot_actor": bot_actor,
            },
        )

    def reset_seed_like(self, *, public_id: str, reason: str, bot_actor: str) -> dict[str, Any]:
        safe_id = urllib.parse.quote(public_id, safe="")
        return self._request(
            "DELETE",
            f"/api/v1/admin/gallery/items/{safe_id}/seed-like",
            {"reason": reason, "bot_actor": bot_actor},
        )

    def summary(self, recent_limit: int = 20) -> dict[str, Any]:
        return self._request("GET", f"/api/v1/admin/gallery/auto-like/summary?recent_limit={recent_limit}")


def _read_secret(env_name: str, file_path: str | None, fallback_inline: str | None = None) -> str:
    if env_name and os.environ.get(env_name):
        return os.environ[env_name].strip()
    if file_path:
        p = Path(file_path).expanduser()
        if p.exists():
            return p.read_text(encoding="utf-8").strip()
    return (fallback_inline or "").strip()


def load_config(path: str | Path) -> dict[str, Any]:
    cfg_path = Path(path).expanduser()
    if not cfg_path.exists():
        raise FileNotFoundError(f"config file not found: {cfg_path}")
    data = json.loads(cfg_path.read_text(encoding="utf-8"))
    if not isinstance(data, dict):
        raise ValueError("config root must be a JSON object")
    return data


def _evaluate_missing_candidates(
    candidates: list[dict[str, Any]],
    store: StateStore,
    evaluator: GalleryEvaluator,
    cfg: dict[str, Any],
    *,
    now: datetime,
    force_public_id: str = "",
) -> int:
    strategy_cfg = cfg.get("strategy") or {}
    max_evals = int(cfg.get("max_evals_per_run", 10))
    evaluated_now = 0

    for cand in candidates:
        public_id = str(cand["public_id"])
        if force_public_id and public_id != force_public_id:
            continue
        existing = store.get_item(public_id)
        if existing is not None and not force_public_id:
            continue
        if not force_public_id and evaluated_now >= max_evals:
            break

        try:
            res = evaluator.evaluate(cand)
        except Exception as exc:
            print(f"[warn] evaluate failed for {public_id} ({cand.get('title', '')}): {exc}", file=sys.stderr)
            continue

        recent_author_targeted = store.count_recent_author_targeted(
            str(cand.get("author_key") or ""),
            now=now,
            window_hours=24,
            exclude_public_id=public_id,
        )
        plan = assign_item_plan(
            cand,
            quality_score=res.score,
            quality_tier=res.tier,
            recent_author_targeted_24h=recent_author_targeted,
            strategy_cfg=strategy_cfg,
        )
        rec = ItemRecord(
            public_id=public_id,
            author_key=str(cand.get("author_key") or ""),
            is_official=bool(cand.get("is_official")),
            media_type=str(cand.get("media_type") or ""),
            title=str(cand.get("title") or ""),
            item_created_at=str(cand.get("created_at") or utc_now_iso()),
            quality_score=res.score,
            quality_tier=res.tier,
            evaluator_kind=res.evaluator_kind,
            reason=res.reason,
            raw_metrics=res.metrics,
            target_seed_likes=plan.target_seed_likes,
            warmup_delay_minutes=plan.warmup_delay_minutes,
            horizon_hours=plan.horizon_hours,
            curve_shape=plan.curve_shape,
            official_stagger_hours=plan.official_stagger_hours,
            evaluated_at=utc_now_iso(),
            last_liked_at=existing.last_liked_at if existing else "",
            excluded=existing.excluded if existing else False,
        )
        store.upsert_item(rec)
        evaluated_now += 1
        print(
            f"[eval] {public_id} tier={rec.quality_tier} score={rec.quality_score} "
            f"target={rec.target_seed_likes} kind={rec.evaluator_kind} "
            f"title={rec.title!r} reason={rec.reason!r}"
        )
    return evaluated_now


def run_cycle(
    cfg: dict[str, Any],
    api: GalleryAPIClient,
    store: StateStore,
    evaluator: GalleryEvaluator,
    *,
    dry_run: bool,
    evaluate_only: bool,
    jitter_seconds: int = 0,
) -> int:
    if jitter_seconds > 0 and not dry_run and not evaluate_only:
        delay = random.randint(0, jitter_seconds)
        if delay > 0:
            time.sleep(delay)

    now = datetime.now(timezone.utc)
    strategy_cfg = cfg.get("strategy") or {}
    bot_actor = str(cfg.get("bot_actor") or "gallery-auto-like")
    max_age_days = int(strategy_cfg.get("candidate_max_age_days", 14))
    candidate_limit = int(strategy_cfg.get("candidate_limit", 120))

    page = api.list_candidates(limit=candidate_limit, max_age_days=max_age_days)
    candidates = page.get("items") or []
    today_seed_likes = int(page.get("today_seed_likes") or 0)
    today_real_likes = int(page.get("today_real_likes") or 0)
    server_daily_cap = int(page.get("daily_cap") or 120)
    server_per_item_cap = int(page.get("per_item_cap") or 45)
    server_enabled = bool(page.get("enabled", True))

    print(
        f"[info] candidates={len(candidates)} server_enabled={server_enabled} "
        f"today_seed={today_seed_likes}/{server_daily_cap} today_real={today_real_likes} "
        f"hour_weight={hour_activity_weight(now, strategy_cfg):.2f} "
        f"organic_factor={organic_daily_budget_factor(today_real_likes, strategy_cfg):.2f}"
    )

    _evaluate_missing_candidates(candidates, store, evaluator, cfg, now=now)

    if evaluate_only:
        return 0

    if not server_enabled and not dry_run:
        print("[info] server kill switch GALLERY_SEED_LIKE_ENABLED=false; skipping likes")
        return 0

    records = {r.public_id: r for r in store.list_items()}
    rng = random.Random()
    actions = select_actions_for_run(
        candidates,
        records,
        now=now,
        today_seed_likes=today_seed_likes,
        today_real_likes=today_real_likes,
        server_daily_cap=server_daily_cap,
        server_per_item_cap=server_per_item_cap,
        strategy_cfg=strategy_cfg,
        rng=rng,
    )

    if not actions:
        print("[info] no seed-like actions scheduled for this tick")
        if dry_run:
            _print_dry_run_board(candidates, records, now, strategy_cfg)
        return 0

    run_id = uuid.uuid4().hex[:12]
    inter_min = float(cfg.get("inter_action_delay_min_sec", 2.0))
    inter_max = float(cfg.get("inter_action_delay_max_sec", 8.0))

    for idx, act in enumerate(actions):
        if dry_run:
            print(
                f"[dry-run] WOULD +1 {act.public_id} ({act.title}) "
                f"tier={act.quality_tier} score={act.quality_score} "
                f"seed={act.current_seed_likes}->{act.current_seed_likes + act.delta}/{act.effective_target} "
                f"(expected={act.expected_now}, real={act.current_real_likes}, "
                f"new_creator={act.is_new_creator_boost}) key={act.idempotency_key}"
            )
            store.record_action(
                run_id=run_id,
                public_id=act.public_id,
                idempotency_key=act.idempotency_key,
                delta=act.delta,
                dry_run=True,
                applied=False,
            )
            continue

        if idx > 0 and inter_max > 0:
            time.sleep(rng.uniform(max(0.0, inter_min), max(inter_min, inter_max)))

        try:
            resp = api.apply_seed_like(
                public_id=act.public_id,
                idempotency_key=act.idempotency_key,
                delta=act.delta,
                quality_tier=act.quality_tier,
                quality_score=act.quality_score,
                reason=act.reason,
                bot_actor=bot_actor,
            )
            applied = bool(resp.get("applied"))
            duplicate = bool(resp.get("duplicate"))
            if applied:
                store.mark_liked(act.public_id, utc_now_iso())
            store.record_action(
                run_id=run_id,
                public_id=act.public_id,
                idempotency_key=act.idempotency_key,
                delta=act.delta,
                dry_run=False,
                applied=applied,
                duplicate=duplicate,
            )
            print(
                f"[like] {act.public_id} ({act.title}) applied={applied} dup={duplicate} "
                f"likes={resp.get('like_count')} (seed={resp.get('seed_like_count')}, real={resp.get('real_like_count')}) "
                f"today_seed={resp.get('today_seed_likes')}"
            )
        except Exception as exc:
            store.record_action(
                run_id=run_id,
                public_id=act.public_id,
                idempotency_key=act.idempotency_key,
                delta=act.delta,
                dry_run=False,
                applied=False,
                error=str(exc),
            )
            print(f"[error] failed to seed-like {act.public_id}: {exc}", file=sys.stderr)

    if dry_run:
        _print_dry_run_board(candidates, records, now, strategy_cfg)
    return 0


def _print_dry_run_board(
    candidates: list[dict[str, Any]],
    records: dict[str, ItemRecord],
    now: datetime,
    strategy_cfg: dict[str, Any],
) -> None:
    print("\n--- Gallery Evaluation & Schedule Snapshot ---")
    for cand in candidates[:30]:
        pid = str(cand["public_id"])
        rec = records.get(pid)
        if rec is None:
            print(f"  {pid:24s} [UNRATED] {cand.get('title', '')}")
            continue
        eff_target, expected_now = expected_seed_likes_at(
            rec,
            now=now,
            real_like_count=int(cand.get("real_like_count") or 0),
            strategy_cfg=strategy_cfg,
        )
        print(
            f"  {pid:24s} tier={rec.quality_tier} score={rec.quality_score:3d} "
            f"seed={int(cand.get('seed_like_count') or 0):2d}/{eff_target:2d} (exp={expected_now:2d}) "
            f"real={int(cand.get('real_like_count') or 0):2d} "
            f"{'[EXCLUDED] ' if rec.excluded else ''}{rec.title} | {rec.reason}"
        )


def print_status(api: GalleryAPIClient, store: StateStore) -> None:
    summary = api.summary(recent_limit=15)
    print("=== Server Seed-Like Summary ===")
    print(
        f"enabled={summary.get('enabled')} daily_cap={summary.get('daily_cap')} "
        f"per_item_cap={summary.get('per_item_cap')}"
    )
    print(
        f"today_seed={summary.get('today_seed_likes')} (7d={summary.get('last_7d_seed_likes')}) | "
        f"today_real={summary.get('today_real_likes')} (7d={summary.get('last_7d_real_likes')})"
    )
    print(
        f"seeded_items={summary.get('total_seeded_items')} total_seed_likes={summary.get('total_seed_likes')}"
    )

    print("\n=== Local Evaluation Tier Distribution ===")
    hist = store.tier_histogram()
    for tier in ("S", "A", "B", "C", "D"):
        bucket = hist.get(tier, {"items": 0, "targeted": 0, "target_likes": 0})
        print(
            f"  Tier {tier}: items={bucket['items']:3d}, targeted={bucket['targeted']:3d}, "
            f"planned_likes={bucket['target_likes']:4d}"
        )

    events = summary.get("recent_events") or []
    if events:
        print("\n=== Recent Server Bot Events ===")
        for ev in events[:10]:
            print(
                f"  {ev.get('created_at')} {ev.get('public_id')} delta={ev.get('delta'):+d} "
                f"tier={ev.get('quality_tier')} score={ev.get('quality_score')} "
                f"{ev.get('title')} ({ev.get('reason')})"
            )


def _acquire_lock(lock_path: Path):
    lock_path.parent.mkdir(parents=True, exist_ok=True)
    fp = open(lock_path, "w", encoding="utf-8")
    try:
        fcntl.flock(fp.fileno(), fcntl.LOCK_EX | fcntl.LOCK_NB)
    except BlockingIOError:
        fp.close()
        return None
    return fp


def build_parser() -> argparse.ArgumentParser:
    p = argparse.ArgumentParser(description="TTAPI Gallery aesthetic auto-like scheduler")
    p.add_argument("--config", required=True, help="Path to JSON configuration file")
    mode = p.add_mutually_exclusive_group(required=True)
    mode.add_argument("--once", action="store_true", help="Run one evaluation + drip-like tick")
    mode.add_argument("--dry-run", action="store_true", help="Evaluate new items and preview planned likes without writing")
    mode.add_argument("--evaluate-only", action="store_true", help="Only evaluate unrated items and cache scores")
    mode.add_argument("--status", action="store_true", help="Show server summary and local tier distribution")
    mode.add_argument("--re-evaluate", metavar="PUBLIC_ID", help="Force re-evaluation of a single gallery item")
    mode.add_argument("--reset-item", metavar="PUBLIC_ID", help="Clear all bot seed likes on one item (keeps real likes)")
    mode.add_argument("--exclude", metavar="PUBLIC_ID", help="Exclude an item from future bot likes")
    mode.add_argument("--include", metavar="PUBLIC_ID", help="Re-include a previously excluded item")
    p.add_argument("--reason", default="manual_reset", help="Audit reason for --reset-item")
    p.add_argument("--jitter-seconds", type=int, default=0, help="Random startup sleep 0..N seconds (useful under cron)")
    return p


def main(argv: list[str] | None = None) -> int:
    args = build_parser().parse_args(argv)
    cfg = load_config(args.config)

    state_db = Path(cfg.get("state_db") or "./state/gallery_auto_like.db").expanduser()
    lock_file = Path(cfg.get("lock_file") or f"{state_db}.lock").expanduser()
    lock_fp = _acquire_lock(lock_file)
    if lock_fp is None:
        print(f"[info] another instance holds lock {lock_file}; exiting cleanly")
        return 0

    try:
        with StateStore(state_db) as store:
            if args.exclude:
                ok = store.set_excluded(args.exclude, True)
                print(f"[exclude] {args.exclude} updated={ok}")
                return 0
            if args.include:
                ok = store.set_excluded(args.include, False)
                print(f"[include] {args.include} updated={ok}")
                return 0

            admin_key = _read_secret(
                str(cfg.get("admin_key_env") or "GALLERY_AUTO_LIKE_ADMIN_KEY"),
                cfg.get("admin_key_file"),
            )
            if not admin_key:
                raise RuntimeError(
                    "missing scoped admin key: set GALLERY_AUTO_LIKE_ADMIN_KEY or admin_key_file"
                )
            base_url = str(cfg.get("ttapi_base_url") or "").strip()
            if not base_url:
                raise RuntimeError("ttapi_base_url is required in config")
            api = GalleryAPIClient(
                base_url=base_url,
                admin_key=admin_key,
                timeout_sec=float(cfg.get("api_timeout_sec", 20.0)),
            )

            if args.status:
                print_status(api, store)
                return 0

            if args.reset_item:
                res = api.reset_seed_like(
                    public_id=args.reset_item,
                    reason=args.reason,
                    bot_actor=str(cfg.get("bot_actor") or "gallery-auto-like"),
                )
                print(json.dumps(res, ensure_ascii=False, indent=2))
                return 0

            vlm_cfg = cfg.get("vlm") or {}
            vlm_key = _read_secret(
                str(vlm_cfg.get("api_key_env") or "GALLERY_AUTO_LIKE_VLM_API_KEY"),
                vlm_cfg.get("api_key_file"),
            )
            evaluator = GalleryEvaluator(cfg, vlm_api_key=vlm_key)

            if args.re_evaluate:
                page = api.list_candidates(limit=200, max_age_days=365)
                found = _evaluate_missing_candidates(
                    page.get("items") or [],
                    store,
                    evaluator,
                    cfg,
                    now=datetime.now(timezone.utc),
                    force_public_id=args.re_evaluate,
                )
                if found == 0:
                    print(f"[warn] candidate {args.re_evaluate} not found or evaluation failed", file=sys.stderr)
                    return 1
                return 0

            return run_cycle(
                cfg,
                api,
                store,
                evaluator,
                dry_run=bool(args.dry_run),
                evaluate_only=bool(args.evaluate_only),
                jitter_seconds=max(0, int(args.jitter_seconds)),
            )
    finally:
        try:
            fcntl.flock(lock_fp.fileno(), fcntl.LOCK_UN)
        finally:
            lock_fp.close()


if __name__ == "__main__":
    raise SystemExit(main())
