#!/usr/bin/env python3
"""Unit tests for gallery auto-like evaluator, power-law planner, state store, and runner."""

from __future__ import annotations

import random
import sys
import tempfile
import unittest
from datetime import datetime, timedelta, timezone
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))

from evaluator import (
    EvaluationResult,
    GalleryEvaluator,
    check_l1_rules,
    parse_vlm_score_payload,
    score_to_tier,
)
from gallery_auto_like import run_cycle
from planner import (
    assign_item_plan,
    effective_item_target,
    expected_seed_likes_at,
    hour_activity_weight,
    organic_daily_budget_factor,
    select_actions_for_run,
)
from state_store import ItemRecord, StateStore


class TestEvaluator(unittest.TestCase):
    def test_l1_rejects_low_effort_and_missing_media(self) -> None:
        bad_title = check_l1_rules(
            {
                "public_id": "gal_1",
                "title": "测试123",
                "subtitle": "",
                "poster_url": "https://cdn.example.test/p.webp",
                "is_official": False,
            },
            {},
        )
        self.assertIsNotNone(bad_title)
        assert bad_title is not None
        self.assertEqual(bad_title.tier, "D")
        self.assertEqual(bad_title.evaluator_kind, "rule_rejected")

        # Legitimate creative title should pass L1.
        good = check_l1_rules(
            {
                "public_id": "gal_2",
                "title": "赛博雨夜机甲少女",
                "subtitle": "",
                "poster_url": "https://cdn.example.test/p.webp",
                "is_official": False,
            },
            {},
        )
        self.assertIsNone(good)

        missing_url = check_l1_rules(
            {"public_id": "gal_3", "title": "好作品", "poster_url": "", "media_url": ""},
            {},
        )
        self.assertIsNotNone(missing_url)
        assert missing_url is not None
        self.assertEqual(missing_url.tier, "D")

    def test_parse_vlm_payload_clamps_severe_defects(self) -> None:
        fenced = """```json
        {
          "score": 82,
          "composition": 80,
          "defect_free": 25,
          "appeal": 75,
          "metadata_fit": 70,
          "defects": ["多出两根手指", "文字乱码"],
          "reason": "人物手部明显畸变"
        }
        ```"""
        res = parse_vlm_score_payload(fenced)
        self.assertEqual(res.tier, "D")
        self.assertLessEqual(res.score, 48)
        self.assertEqual(res.evaluator_kind, "vlm")

        clean = parse_vlm_score_payload(
            '{"score": 92, "composition": 94, "defect_free": 92, "appeal": 90, "metadata_fit": 88, "defects": [], "reason": "电影级光影构图"}'
        )
        self.assertEqual(clean.tier, "S")
        self.assertGreaterEqual(clean.score, 90)
        self.assertEqual(score_to_tier(clean.score), "S")

    def test_local_mlx_defers_when_comfyui_busy(self) -> None:
        from http.server import BaseHTTPRequestHandler, HTTPServer
        import threading

        class _BusyHandler(BaseHTTPRequestHandler):
            def do_GET(self) -> None:  # noqa: N802
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.end_headers()
                self.wfile.write(b'{"queue_running": [["job-1"]], "queue_pending": []}')

            def log_message(self, *_: object) -> None:
                return

        srv = HTTPServer(("127.0.0.1", 0), _BusyHandler)
        t = threading.Thread(target=srv.serve_forever, daemon=True)
        t.start()
        try:
            ev = GalleryEvaluator(
                {
                    "vlm": {
                        "enabled": True,
                        "provider_format": "local_mlx",
                        "comfyui_queue_url": f"http://127.0.0.1:{srv.server_port}/queue",
                        "fallback_to_heuristic_on_error": False,
                    }
                },
                vlm_api_key="",
            )
            with self.assertRaisesRegex(RuntimeError, "ComfyUI upscale busy"):
                ev.evaluate(
                    {
                        "public_id": "gal_test",
                        "title": "雪山日出",
                        "poster_url": "https://cdn.example.test/p.webp",
                        "is_official": False,
                    }
                )
        finally:
            srv.shutdown()
            srv.server_close()


class TestPlannerRealism(unittest.TestCase):
    def test_power_law_distribution_leaves_zeros_and_scales_by_tier(self) -> None:
        strategy = {"seed_salt": "unit-test-salt"}
        d_targets = [
            assign_item_plan(
                {"public_id": f"gal_d_{i}", "is_official": False},
                quality_score=40,
                quality_tier="D",
                recent_author_targeted_24h=0,
                strategy_cfg=strategy,
            ).target_seed_likes
            for i in range(40)
        ]
        self.assertTrue(all(t == 0 for t in d_targets))

        c_targets = [
            assign_item_plan(
                {"public_id": f"gal_c_{i}", "is_official": False},
                quality_score=62,
                quality_tier="C",
                recent_author_targeted_24h=0,
                strategy_cfg=strategy,
            ).target_seed_likes
            for i in range(200)
        ]
        zero_ratio_c = sum(1 for t in c_targets if t == 0) / len(c_targets)
        self.assertGreater(zero_ratio_c, 0.55)
        self.assertLess(zero_ratio_c, 0.90)
        self.assertLessEqual(max(c_targets), 2)

        a_targets = [
            assign_item_plan(
                {"public_id": f"gal_a_{i}", "is_official": False},
                quality_score=85,
                quality_tier="A",
                recent_author_targeted_24h=0,
                strategy_cfg=strategy,
            ).target_seed_likes
            for i in range(100)
        ]
        s_targets = [
            assign_item_plan(
                {"public_id": f"gal_s_{i}", "is_official": False},
                quality_score=93,
                quality_tier="S",
                recent_author_targeted_24h=0,
                strategy_cfg=strategy,
            ).target_seed_likes
            for i in range(100)
        ]
        self.assertGreater(sum(s_targets) / len(s_targets), sum(a_targets) / len(a_targets))
        # Ensure targets are not uniform.
        self.assertGreater(len(set(a_targets)), 4)

    def test_same_author_burst_decay(self) -> None:
        strategy = {"seed_salt": "burst-salt"}
        base = assign_item_plan(
            {"public_id": "gal_same", "is_official": False},
            quality_score=86,
            quality_tier="A",
            recent_author_targeted_24h=0,
            strategy_cfg=strategy,
        ).target_seed_likes
        second = assign_item_plan(
            {"public_id": "gal_same", "is_official": False},
            quality_score=86,
            quality_tier="A",
            recent_author_targeted_24h=1,
            strategy_cfg=strategy,
        ).target_seed_likes
        fourth = assign_item_plan(
            {"public_id": "gal_same", "is_official": False},
            quality_score=86,
            quality_tier="A",
            recent_author_targeted_24h=3,
            strategy_cfg=strategy,
        ).target_seed_likes
        self.assertLess(second, base)
        self.assertEqual(fourth, 0)

    def test_warmup_silence_and_log_decay_and_organic_takeover(self) -> None:
        now = datetime(2026, 12, 30, 12, 0, 0, tzinfo=timezone.utc)
        rec = ItemRecord(
            public_id="gal_fresh",
            author_key="u_abc",
            is_official=False,
            media_type="image",
            title="晨雾森林",
            item_created_at=(now - timedelta(minutes=8)).isoformat(),
            quality_score=88,
            quality_tier="A",
            evaluator_kind="vlm",
            reason="光影干净",
            raw_metrics={},
            target_seed_likes=12,
            warmup_delay_minutes=20,
            horizon_hours=72.0,
            curve_shape=1.0,
            official_stagger_hours=0.0,
            evaluated_at=(now - timedelta(minutes=5)).isoformat(),
        )
        # Inside warmup silence window -> strictly 0 expected likes.
        _, exp_early = expected_seed_likes_at(rec, now=now, real_like_count=0, strategy_cfg={})
        self.assertEqual(exp_early, 0)

        # At 2 hours after creation -> partial release (not instant dump).
        _, exp_2h = expected_seed_likes_at(
            rec,
            now=now + timedelta(hours=2),
            real_like_count=0,
            strategy_cfg={},
        )
        self.assertGreaterEqual(exp_2h, 1)
        self.assertLess(exp_2h, 10)

        # At 70 hours -> nearly complete.
        _, exp_70h = expected_seed_likes_at(
            rec,
            now=now + timedelta(hours=70),
            real_like_count=0,
            strategy_cfg={},
        )
        self.assertGreaterEqual(exp_70h, 10)

        # After real users take over -> bot stops immediately.
        self.assertEqual(effective_item_target(rec, real_like_count=8, strategy_cfg={}), 0)
        self.assertLess(effective_item_target(rec, real_like_count=4, strategy_cfg={}), 12)

    def test_shanghai_hour_weights_and_organic_fade(self) -> None:
        # 2026-12-30 19:00 UTC = 2026-12-31 03:00 Asia/Shanghai (deep night)
        night_utc = datetime(2026, 12, 30, 19, 0, 0, tzinfo=timezone.utc)
        # 2026-12-30 13:00 UTC = 2026-12-30 21:00 Asia/Shanghai (evening peak)
        peak_utc = datetime(2026, 12, 30, 13, 0, 0, tzinfo=timezone.utc)
        self.assertLess(hour_activity_weight(night_utc, {}), 0.1)
        self.assertGreater(hour_activity_weight(peak_utc, {}), 1.2)

        self.assertEqual(organic_daily_budget_factor(10, {}), 1.0)
        self.assertLess(organic_daily_budget_factor(75, {}), 0.7)
        self.assertAlmostEqual(organic_daily_budget_factor(200, {}), 0.15)

    def test_select_actions_respects_item_cooldown_and_new_creator_boost(self) -> None:
        # 21:00 Asia/Shanghai peak
        now = datetime(2026, 12, 30, 13, 0, 0, tzinfo=timezone.utc)
        rec_new = ItemRecord(
            public_id="gal_new_creator",
            author_key="u_new",
            is_official=False,
            media_type="image",
            title="新人首作",
            item_created_at=(now - timedelta(hours=1)).isoformat(),
            quality_score=78,
            quality_tier="B",
            evaluator_kind="vlm",
            reason="构图干净",
            raw_metrics={},
            target_seed_likes=5,
            warmup_delay_minutes=15,
            horizon_hours=60.0,
            curve_shape=1.0,
            official_stagger_hours=0.0,
            evaluated_at=(now - timedelta(minutes=45)).isoformat(),
        )
        rec_cooldown = ItemRecord(
            public_id="gal_recent_liked",
            author_key="u_old",
            is_official=False,
            media_type="image",
            title="刚赞过不久",
            item_created_at=(now - timedelta(hours=6)).isoformat(),
            quality_score=92,
            quality_tier="S",
            evaluator_kind="vlm",
            reason="很惊艳",
            raw_metrics={},
            target_seed_likes=20,
            warmup_delay_minutes=15,
            horizon_hours=60.0,
            curve_shape=1.0,
            official_stagger_hours=0.0,
            evaluated_at=(now - timedelta(hours=6)).isoformat(),
            last_liked_at=(now - timedelta(minutes=10)).isoformat(),
        )
        candidates = [
            {
                "public_id": "gal_new_creator",
                "title": "新人首作",
                "author_published_count": 1,
                "seed_like_count": 0,
                "real_like_count": 0,
            },
            {
                "public_id": "gal_recent_liked",
                "title": "刚赞过不久",
                "author_published_count": 5,
                "seed_like_count": 1,
                "real_like_count": 0,
            },
        ]
        actions = select_actions_for_run(
            candidates,
            {"gal_new_creator": rec_new, "gal_recent_liked": rec_cooldown},
            now=now,
            today_seed_likes=0,
            today_real_likes=0,
            server_daily_cap=100,
            server_per_item_cap=40,
            strategy_cfg={"max_likes_per_run": 3, "min_item_interval_minutes": 35},
            rng=random.Random(42),
        )
        self.assertEqual([a.public_id for a in actions], ["gal_new_creator"])
        self.assertTrue(actions[0].is_new_creator_boost)
        self.assertEqual(actions[0].idempotency_key, "galbot:v1:gal_new_creator:s1")


class _FakeAPIClient:
    def __init__(self, candidates: list[dict]) -> None:
        self.candidates = candidates
        self.applied: list[dict] = []

    def list_candidates(self, *, limit: int = 120, max_age_days: int = 14) -> dict:
        return {
            "items": self.candidates,
            "total": len(self.candidates),
            "has_more": False,
            "today_seed_likes": len(self.applied),
            "today_real_likes": 0,
            "daily_cap": 100,
            "per_item_cap": 40,
            "enabled": True,
        }

    def apply_seed_like(self, **kwargs) -> dict:
        self.applied.append(kwargs)
        return {
            "applied": True,
            "duplicate": False,
            "public_id": kwargs["public_id"],
            "like_count": 1,
            "seed_like_count": 1,
            "real_like_count": 0,
            "today_seed_likes": len(self.applied),
        }


class _FixedEvaluator(GalleryEvaluator):
    def __init__(self, scores: dict[str, int]) -> None:
        super().__init__({"vlm": {"enabled": False}}, vlm_api_key="")
        self.scores = scores
        self.calls = 0

    def evaluate(self, candidate: dict) -> EvaluationResult:
        self.calls += 1
        sc = self.scores[candidate["public_id"]]
        return EvaluationResult(
            score=sc,
            tier=score_to_tier(sc),
            evaluator_kind="vlm",
            reason="mock review",
            metrics={},
        )


class TestEndToEndCycle(unittest.TestCase):
    def test_caches_evaluation_and_honors_dry_run(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            db_path = Path(tmp) / "state.db"
            created = (datetime.now(timezone.utc) - timedelta(hours=3)).isoformat()
            api = _FakeAPIClient(
                [
                    {
                        "public_id": "gal_great",
                        "author_key": "u_1",
                        "author_published_count": 1,
                        "is_official": False,
                        "media_type": "image",
                        "title": "雪山日出",
                        "poster_url": "https://cdn.example.test/a.webp",
                        "seed_like_count": 0,
                        "real_like_count": 0,
                        "created_at": created,
                    },
                    {
                        "public_id": "gal_bad",
                        "author_key": "u_2",
                        "author_published_count": 1,
                        "is_official": False,
                        "media_type": "image",
                        "title": "畸变图",
                        "poster_url": "https://cdn.example.test/b.webp",
                        "seed_like_count": 0,
                        "real_like_count": 0,
                        "created_at": created,
                    },
                ]
            )
            evaluator = _FixedEvaluator({"gal_great": 91, "gal_bad": 42})
            cfg = {
                "bot_actor": "gallery-auto-like",
                "inter_action_delay_min_sec": 0,
                "inter_action_delay_max_sec": 0,
                "strategy": {
                    "seed_salt": "e2e-salt",
                    "hour_weights": {str(h): 1.2 for h in range(24)},
                },
            }

            with StateStore(db_path) as store:
                # First pass: dry-run evaluates both once, applies 0 to server.
                rc = run_cycle(cfg, api, store, evaluator, dry_run=True, evaluate_only=False)
                self.assertEqual(rc, 0)
                self.assertEqual(evaluator.calls, 2)
                self.assertEqual(len(api.applied), 0)

                # Second pass: real run reuses cached evaluations (0 new VLM calls) and likes only gal_great.
                rc = run_cycle(cfg, api, store, evaluator, dry_run=False, evaluate_only=False)
                self.assertEqual(rc, 0)
                self.assertEqual(evaluator.calls, 2)
                self.assertEqual([a["public_id"] for a in api.applied], ["gal_great"])


if __name__ == "__main__":
    unittest.main()
