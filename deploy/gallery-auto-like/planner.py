#!/usr/bin/env python3
"""Human-like power-law target planner and time-decay drip scheduler."""

from __future__ import annotations

import hashlib
import math
import random
from dataclasses import dataclass
from datetime import datetime, timedelta, timezone
from typing import Any

from state_store import ItemRecord, parse_iso_utc

SHANGHAI_TZ = timezone(timedelta(hours=8))

# Default Asia/Shanghai hourly activity curve (0..23).
DEFAULT_HOUR_WEIGHTS: dict[int, float] = {
    0: 0.35,
    1: 0.06,
    2: 0.03,
    3: 0.02,
    4: 0.02,
    5: 0.03,
    6: 0.08,
    7: 0.25,
    8: 0.50,
    9: 0.70,
    10: 0.75,
    11: 0.85,
    12: 1.05,
    13: 1.00,
    14: 0.75,
    15: 0.70,
    16: 0.75,
    17: 0.85,
    18: 1.00,
    19: 1.15,
    20: 1.35,
    21: 1.40,
    22: 1.25,
    23: 0.75,
}


@dataclass
class ItemPlanParams:
    target_seed_likes: int
    warmup_delay_minutes: int
    horizon_hours: float
    curve_shape: float
    official_stagger_hours: float


@dataclass
class PlannedAction:
    public_id: str
    title: str
    delta: int
    idempotency_key: str
    quality_tier: str
    quality_score: int
    reason: str
    current_seed_likes: int
    current_real_likes: int
    effective_target: int
    expected_now: int
    priority: float
    is_new_creator_boost: bool


def _deterministic_rng(salt: str, public_id: str) -> random.Random:
    digest = hashlib.sha256(f"{salt}:{public_id}".encode("utf-8")).digest()
    seed_int = int.from_bytes(digest[:8], "big")
    return random.Random(seed_int)


def _skewed_int(rng: random.Random, low: int, high: int, mode_ratio: float = 0.28) -> int:
    """Right-skewed integer sample (most items cluster near low, few reach high)."""
    if high <= low:
        return low
    mode = low + (high - low) * mode_ratio
    return int(round(rng.triangular(low, high, mode)))


def assign_item_plan(
    candidate: dict[str, Any],
    *,
    quality_score: int,
    quality_tier: str,
    recent_author_targeted_24h: int,
    strategy_cfg: dict[str, Any],
) -> ItemPlanParams:
    """Assign a permanent, natural-looking per-item target and pace curve."""
    public_id = str(candidate["public_id"])
    salt = str(strategy_cfg.get("seed_salt") or "ttapi-gallery-auto-like-v1")
    rng = _deterministic_rng(salt, public_id)

    scale = float(strategy_cfg.get("scale_multiplier", 1.0))
    max_per_item = int(strategy_cfg.get("max_target_per_item", 30))
    is_official = bool(candidate.get("is_official"))

    tier = quality_tier.upper()
    target = 0
    if tier == "D":
        target = 0
    elif tier == "C":
        c_prob = float(strategy_cfg.get("tier_c_like_prob", 0.26))
        if rng.random() < c_prob:
            target = rng.choice([1, 1, 2])
    elif tier == "B":
        b_zero_prob = float(strategy_cfg.get("tier_b_zero_prob", 0.12))
        if rng.random() < b_zero_prob:
            target = rng.choice([0, 1])
        else:
            target = _skewed_int(rng, 2, 6, mode_ratio=0.30)
    elif tier == "A":
        target = _skewed_int(rng, 6, 15, mode_ratio=0.32)
    elif tier == "S":
        target = _skewed_int(rng, 12, 26, mode_ratio=0.35)

    # Small craft bonuses for high-effort B/A/S items (transparent prompts, multi-scene clips, canvas).
    if target > 0 and tier in ("B", "A", "S"):
        prompt = str(candidate.get("prompt") or "").strip()
        if candidate.get("prompt_public") and len(prompt) >= 40 and rng.random() < 0.65:
            target += 1
        if int(candidate.get("duration_ms") or 0) >= 15000 and rng.random() < 0.55:
            target += 1
        if str(candidate.get("channel") or "") == "canvas" and rng.random() < 0.5:
            target += 1

    # Official seed cases get subtle natural spread so the 14 initial items never look uniform.
    official_stagger_hours = 0.0
    if is_official:
        stagger_max = float(strategy_cfg.get("official_stagger_max_hours", 36.0))
        official_stagger_hours = round(rng.uniform(0.0, max(0.0, stagger_max)), 2)
        if target > 0 and rng.random() < float(strategy_cfg.get("official_low_tail_prob", 0.14)):
            target = max(0, int(round(target * rng.uniform(0.15, 0.45))))

    # Scale with community size config.
    if target > 0:
        target = int(round(target * scale))

    # Same-author 24h anti-spam decay (prevents liking every post from a burst uploader).
    if not is_official and target > 0 and recent_author_targeted_24h > 0:
        if recent_author_targeted_24h == 1:
            target = max(1, int(round(target * 0.65)))
        elif recent_author_targeted_24h == 2:
            target = max(0, int(round(target * 0.35)))
        else:
            # 4th+ post in 24h: only truly standout S-tier gets a couple of likes.
            target = min(2, target) if tier == "S" else 0

    target = max(0, min(max_per_item, target))

    warmup_min = int(strategy_cfg.get("warmup_delay_min_minutes", 12))
    warmup_max = int(strategy_cfg.get("warmup_delay_max_minutes", 28))
    warmup_delay = rng.randint(min(warmup_min, warmup_max), max(warmup_min, warmup_max))

    horizon_min = float(strategy_cfg.get("horizon_min_hours", 48.0))
    horizon_max = float(strategy_cfg.get("horizon_max_hours", 120.0))
    horizon_hours = round(rng.uniform(min(horizon_min, horizon_max), max(horizon_min, horizon_max)), 1)

    curve_shape = round(rng.uniform(0.75, 1.35), 3)

    return ItemPlanParams(
        target_seed_likes=target,
        warmup_delay_minutes=warmup_delay,
        horizon_hours=horizon_hours,
        curve_shape=curve_shape,
        official_stagger_hours=official_stagger_hours,
    )


def effective_item_target(
    record: ItemRecord,
    real_like_count: int,
    strategy_cfg: dict[str, Any],
) -> int:
    """Organic takeover: reduce or stop bot likes as real users engage."""
    if record.excluded or record.target_seed_likes <= 0:
        return 0
    takeover_threshold = int(strategy_cfg.get("real_like_takeover_threshold", 8))
    if real_like_count >= takeover_threshold or real_like_count >= record.target_seed_likes:
        return 0
    discount = float(strategy_cfg.get("real_like_discount", 0.7))
    reduced = record.target_seed_likes - int(math.floor(real_like_count * discount))
    return max(0, reduced)


def expected_seed_likes_at(
    record: ItemRecord,
    *,
    now: datetime,
    real_like_count: int,
    strategy_cfg: dict[str, Any],
) -> tuple[int, int]:
    """Return (effective_target, expected_seed_likes_by_now)."""
    eff_target = effective_item_target(record, real_like_count, strategy_cfg)
    if eff_target <= 0:
        return 0, 0

    if record.is_official:
        anchor = parse_iso_utc(record.evaluated_at)
        elapsed_hours = (now - anchor).total_seconds() / 3600.0 - record.official_stagger_hours
    else:
        anchor = parse_iso_utc(record.item_created_at or record.evaluated_at)
        elapsed_hours = (now - anchor).total_seconds() / 3600.0 - (record.warmup_delay_minutes / 60.0)

    if elapsed_hours <= 0.0:
        return eff_target, 0

    max_active_days = float(strategy_cfg.get("max_active_age_days", 7.0))
    if not record.is_official and elapsed_hours > max_active_days * 24.0:
        return eff_target, 0

    horizon = max(6.0, float(record.horizon_hours))
    ratio = min(1.0, elapsed_hours / horizon)
    alpha = float(strategy_cfg.get("log_curve_alpha", 30.0))
    raw_progress = math.log1p(alpha * ratio) / math.log1p(alpha)
    curved = max(0.0, min(1.0, raw_progress ** max(0.5, float(record.curve_shape))))

    expected = int(math.floor(eff_target * curved + 1e-9))
    # Once past its per-item warmup silence window (12-28m), a B+ item with target >= 2
    # becomes eligible for its first welcoming like while subsequent likes follow the log curve.
    if expected == 0 and elapsed_hours >= 0.15 and eff_target >= 2:
        expected = 1
    return eff_target, min(eff_target, expected)


def hour_activity_weight(now: datetime, strategy_cfg: dict[str, Any]) -> float:
    shanghai_hour = now.astimezone(SHANGHAI_TZ).hour
    custom = strategy_cfg.get("hour_weights") or {}
    if str(shanghai_hour) in custom:
        return max(0.0, float(custom[str(shanghai_hour)]))
    if shanghai_hour in custom:
        return max(0.0, float(custom[shanghai_hour]))
    return DEFAULT_HOUR_WEIGHTS.get(shanghai_hour, 0.7)


def organic_daily_budget_factor(today_real_likes: int, strategy_cfg: dict[str, Any]) -> float:
    """Smoothly fade bot volume down as real community likes grow."""
    fade_start = int(strategy_cfg.get("organic_fade_start_daily_real_likes", 30))
    fade_full = int(strategy_cfg.get("organic_fade_full_daily_real_likes", 120))
    min_factor = float(strategy_cfg.get("organic_min_budget_factor", 0.15))
    if today_real_likes <= fade_start or fade_full <= fade_start:
        return 1.0
    if today_real_likes >= fade_full:
        return max(0.0, min(1.0, min_factor))
    t = (today_real_likes - fade_start) / float(fade_full - fade_start)
    return max(min_factor, 1.0 - t * (1.0 - min_factor))


def select_actions_for_run(
    candidates: list[dict[str, Any]],
    records: dict[str, ItemRecord],
    *,
    now: datetime,
    today_seed_likes: int,
    today_real_likes: int,
    server_daily_cap: int,
    server_per_item_cap: int,
    strategy_cfg: dict[str, Any],
    rng: random.Random,
) -> list[PlannedAction]:
    """Select up to a small randomized batch of +1 seed-like drip actions for this tick."""
    cfg_daily_cap = int(strategy_cfg.get("daily_cap", 60))
    effective_daily_cap = min(cfg_daily_cap, server_daily_cap)
    fade_factor = organic_daily_budget_factor(today_real_likes, strategy_cfg)
    effective_daily_cap = int(math.floor(effective_daily_cap * fade_factor))
    remaining_daily = max(0, effective_daily_cap - today_seed_likes)
    if remaining_daily <= 0:
        return []

    weight = hour_activity_weight(now, strategy_cfg)
    max_per_run = max(1, int(strategy_cfg.get("max_likes_per_run", 3)))

    # Probabilistic gating: during quiet night hours, most ticks do 0 actions.
    if weight <= 0.0:
        return []
    if weight < 1.0 and rng.random() > weight:
        return []

    expected_budget = min(max_per_run, max(1, int(round(max_per_run * min(1.2, weight)))))
    run_budget = min(remaining_daily, rng.randint(1, expected_budget))

    min_item_interval = float(strategy_cfg.get("min_item_interval_minutes", 35.0))
    eligible: list[PlannedAction] = []

    for cand in candidates:
        public_id = str(cand["public_id"])
        rec = records.get(public_id)
        if rec is None or rec.excluded:
            continue

        seed_likes = int(cand.get("seed_like_count") or 0)
        real_likes = int(cand.get("real_like_count") or 0)
        if seed_likes >= server_per_item_cap:
            continue

        # Cooldown between consecutive bot likes on the exact same item.
        if rec.last_liked_at:
            mins_since = (now - parse_iso_utc(rec.last_liked_at)).total_seconds() / 60.0
            if mins_since < min_item_interval:
                continue

        eff_target, expected_now = expected_seed_likes_at(
            rec,
            now=now,
            real_like_count=real_likes,
            strategy_cfg=strategy_cfg,
        )
        capped_expected = min(expected_now, server_per_item_cap)
        if seed_likes >= capped_expected:
            continue

        deficit = capped_expected - seed_likes
        ratio_behind = deficit / max(1.0, float(eff_target))

        # Prioritize welcoming new community creators' first decent posts (B+).
        author_pub_count = int(cand.get("author_published_count") or 0)
        total_likes = seed_likes + real_likes
        new_creator_boost = (
            not rec.is_official
            and rec.quality_tier in ("S", "A", "B")
            and author_pub_count <= 2
            and total_likes == 0
        )

        # Priority mixes deficit, quality, slight community-over-official preference, and noise.
        priority = (
            ratio_behind * 2.0
            + (rec.quality_score / 100.0) * 0.6
            + (0.45 if not rec.is_official else 0.0)
            + (0.85 if new_creator_boost else 0.0)
            + rng.uniform(0.0, 0.55)
        )

        next_seed = seed_likes + 1
        idem_key = f"galbot:v1:{public_id}:s{next_seed}"
        eligible.append(
            PlannedAction(
                public_id=public_id,
                title=str(cand.get("title") or rec.title),
                delta=1,
                idempotency_key=idem_key,
                quality_tier=rec.quality_tier,
                quality_score=rec.quality_score,
                reason=rec.reason,
                current_seed_likes=seed_likes,
                current_real_likes=real_likes,
                effective_target=eff_target,
                expected_now=capped_expected,
                priority=priority,
                is_new_creator_boost=new_creator_boost,
            )
        )

    eligible.sort(key=lambda a: a.priority, reverse=True)
    return eligible[:run_budget]
