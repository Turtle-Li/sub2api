#!/usr/bin/env python3
"""SQLite persistence for gallery auto-like evaluations, plans, and audit actions."""

from __future__ import annotations

import json
import sqlite3
from dataclasses import dataclass
from datetime import datetime, timedelta, timezone
from pathlib import Path
from typing import Any, Optional


def utc_now_iso() -> str:
    return datetime.now(timezone.utc).replace(microsecond=0).isoformat().replace("+00:00", "Z")


def parse_iso_utc(raw: str) -> datetime:
    text = (raw or "").strip()
    if not text:
        return datetime.now(timezone.utc)
    if text.endswith("Z"):
        text = text[:-1] + "+00:00"
    dt = datetime.fromisoformat(text)
    if dt.tzinfo is None:
        return dt.replace(tzinfo=timezone.utc)
    return dt.astimezone(timezone.utc)


@dataclass
class ItemRecord:
    public_id: str
    author_key: str
    is_official: bool
    media_type: str
    title: str
    item_created_at: str
    quality_score: int
    quality_tier: str
    evaluator_kind: str
    reason: str
    raw_metrics: dict[str, Any]
    target_seed_likes: int
    warmup_delay_minutes: int
    horizon_hours: float
    curve_shape: float
    official_stagger_hours: float
    evaluated_at: str
    last_liked_at: str = ""
    excluded: bool = False


class StateStore:
    def __init__(self, db_path: str | Path) -> None:
        self.path = Path(db_path).expanduser()
        self.path.parent.mkdir(parents=True, exist_ok=True)
        self.conn = sqlite3.connect(str(self.path), timeout=30.0)
        self.conn.row_factory = sqlite3.Row
        self.conn.execute("PRAGMA journal_mode=WAL;")
        self.conn.execute("PRAGMA foreign_keys=ON;")
        self._init_schema()

    def close(self) -> None:
        self.conn.close()

    def __enter__(self) -> "StateStore":
        return self

    def __exit__(self, *_: Any) -> None:
        self.close()

    def _init_schema(self) -> None:
        self.conn.executescript(
            """
            CREATE TABLE IF NOT EXISTS item_evaluations (
                public_id TEXT PRIMARY KEY,
                author_key TEXT NOT NULL,
                is_official INTEGER NOT NULL DEFAULT 0,
                media_type TEXT NOT NULL DEFAULT '',
                title TEXT NOT NULL DEFAULT '',
                item_created_at TEXT NOT NULL DEFAULT '',
                quality_score INTEGER NOT NULL DEFAULT 0,
                quality_tier TEXT NOT NULL DEFAULT 'D',
                evaluator_kind TEXT NOT NULL DEFAULT '',
                reason TEXT NOT NULL DEFAULT '',
                raw_metrics_json TEXT NOT NULL DEFAULT '{}',
                target_seed_likes INTEGER NOT NULL DEFAULT 0,
                warmup_delay_minutes INTEGER NOT NULL DEFAULT 15,
                horizon_hours REAL NOT NULL DEFAULT 72.0,
                curve_shape REAL NOT NULL DEFAULT 1.0,
                official_stagger_hours REAL NOT NULL DEFAULT 0.0,
                evaluated_at TEXT NOT NULL,
                last_liked_at TEXT NOT NULL DEFAULT '',
                excluded INTEGER NOT NULL DEFAULT 0
            );

            CREATE INDEX IF NOT EXISTS idx_item_eval_author_created
                ON item_evaluations(author_key, item_created_at DESC);

            CREATE TABLE IF NOT EXISTS bot_actions (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                run_id TEXT NOT NULL,
                public_id TEXT NOT NULL,
                idempotency_key TEXT NOT NULL,
                delta INTEGER NOT NULL,
                dry_run INTEGER NOT NULL DEFAULT 0,
                applied INTEGER NOT NULL DEFAULT 0,
                duplicate INTEGER NOT NULL DEFAULT 0,
                error TEXT NOT NULL DEFAULT '',
                created_at TEXT NOT NULL
            );

            CREATE INDEX IF NOT EXISTS idx_bot_actions_created
                ON bot_actions(created_at DESC);
            """
        )
        self.conn.commit()

    def get_item(self, public_id: str) -> Optional[ItemRecord]:
        row = self.conn.execute(
            "SELECT * FROM item_evaluations WHERE public_id = ?",
            (public_id,),
        ).fetchone()
        if row is None:
            return None
        return self._row_to_item(row)

    def list_items(self) -> list[ItemRecord]:
        rows = self.conn.execute(
            "SELECT * FROM item_evaluations ORDER BY evaluated_at DESC, public_id ASC"
        ).fetchall()
        return [self._row_to_item(r) for r in rows]

    def upsert_item(self, rec: ItemRecord) -> None:
        self.conn.execute(
            """
            INSERT INTO item_evaluations (
                public_id, author_key, is_official, media_type, title, item_created_at,
                quality_score, quality_tier, evaluator_kind, reason, raw_metrics_json,
                target_seed_likes, warmup_delay_minutes, horizon_hours, curve_shape,
                official_stagger_hours, evaluated_at, last_liked_at, excluded
            ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
            ON CONFLICT(public_id) DO UPDATE SET
                author_key = excluded.author_key,
                is_official = excluded.is_official,
                media_type = excluded.media_type,
                title = excluded.title,
                item_created_at = excluded.item_created_at,
                quality_score = excluded.quality_score,
                quality_tier = excluded.quality_tier,
                evaluator_kind = excluded.evaluator_kind,
                reason = excluded.reason,
                raw_metrics_json = excluded.raw_metrics_json,
                target_seed_likes = excluded.target_seed_likes,
                warmup_delay_minutes = excluded.warmup_delay_minutes,
                horizon_hours = excluded.horizon_hours,
                curve_shape = excluded.curve_shape,
                official_stagger_hours = excluded.official_stagger_hours,
                evaluated_at = excluded.evaluated_at,
                excluded = excluded.excluded
            """,
            (
                rec.public_id,
                rec.author_key,
                1 if rec.is_official else 0,
                rec.media_type,
                rec.title,
                rec.item_created_at,
                int(rec.quality_score),
                rec.quality_tier,
                rec.evaluator_kind,
                rec.reason,
                json.dumps(rec.raw_metrics, ensure_ascii=False),
                int(rec.target_seed_likes),
                int(rec.warmup_delay_minutes),
                float(rec.horizon_hours),
                float(rec.curve_shape),
                float(rec.official_stagger_hours),
                rec.evaluated_at,
                rec.last_liked_at,
                1 if rec.excluded else 0,
            ),
        )
        self.conn.commit()

    def delete_item_evaluation(self, public_id: str) -> bool:
        cur = self.conn.execute("DELETE FROM item_evaluations WHERE public_id = ?", (public_id,))
        self.conn.commit()
        return cur.rowcount > 0

    def set_excluded(self, public_id: str, excluded: bool) -> bool:
        cur = self.conn.execute(
            "UPDATE item_evaluations SET excluded = ? WHERE public_id = ?",
            (1 if excluded else 0, public_id),
        )
        self.conn.commit()
        return cur.rowcount > 0

    def mark_liked(self, public_id: str, when_iso: str) -> None:
        self.conn.execute(
            "UPDATE item_evaluations SET last_liked_at = ? WHERE public_id = ?",
            (when_iso, public_id),
        )
        self.conn.commit()

    def count_recent_author_targeted(
        self,
        author_key: str,
        now: datetime,
        window_hours: int = 24,
        exclude_public_id: str = "",
    ) -> int:
        if not author_key or author_key == "official":
            return 0
        cutoff = now - timedelta(hours=window_hours)
        rows = self.conn.execute(
            """
            SELECT public_id, item_created_at, evaluated_at
            FROM item_evaluations
            WHERE author_key = ? AND target_seed_likes > 0 AND excluded = 0
            """,
            (author_key,),
        ).fetchall()
        count = 0
        for r in rows:
            if exclude_public_id and r["public_id"] == exclude_public_id:
                continue
            ts = parse_iso_utc(r["item_created_at"] or r["evaluated_at"])
            if ts >= cutoff:
                count += 1
        return count

    def record_action(
        self,
        *,
        run_id: str,
        public_id: str,
        idempotency_key: str,
        delta: int,
        dry_run: bool,
        applied: bool,
        duplicate: bool = False,
        error: str = "",
        created_at: str = "",
    ) -> None:
        self.conn.execute(
            """
            INSERT INTO bot_actions (
                run_id, public_id, idempotency_key, delta, dry_run,
                applied, duplicate, error, created_at
            ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
            """,
            (
                run_id,
                public_id,
                idempotency_key,
                int(delta),
                1 if dry_run else 0,
                1 if applied else 0,
                1 if duplicate else 0,
                (error or "")[:500],
                created_at or utc_now_iso(),
            ),
        )
        self.conn.commit()

    def tier_histogram(self) -> dict[str, dict[str, int]]:
        rows = self.conn.execute(
            """
            SELECT quality_tier,
                   COUNT(*) AS item_count,
                   SUM(CASE WHEN target_seed_likes > 0 AND excluded = 0 THEN 1 ELSE 0 END) AS targeted_count,
                   COALESCE(SUM(CASE WHEN excluded = 0 THEN target_seed_likes ELSE 0 END), 0) AS total_target
            FROM item_evaluations
            GROUP BY quality_tier
            """
        ).fetchall()
        out: dict[str, dict[str, int]] = {}
        for r in rows:
            out[str(r["quality_tier"])] = {
                "items": int(r["item_count"]),
                "targeted": int(r["targeted_count"]),
                "target_likes": int(r["total_target"]),
            }
        return out

    @staticmethod
    def _row_to_item(row: sqlite3.Row) -> ItemRecord:
        try:
            metrics = json.loads(row["raw_metrics_json"] or "{}")
            if not isinstance(metrics, dict):
                metrics = {}
        except json.JSONDecodeError:
            metrics = {}
        return ItemRecord(
            public_id=str(row["public_id"]),
            author_key=str(row["author_key"]),
            is_official=bool(row["is_official"]),
            media_type=str(row["media_type"]),
            title=str(row["title"]),
            item_created_at=str(row["item_created_at"]),
            quality_score=int(row["quality_score"]),
            quality_tier=str(row["quality_tier"]),
            evaluator_kind=str(row["evaluator_kind"]),
            reason=str(row["reason"]),
            raw_metrics=metrics,
            target_seed_likes=int(row["target_seed_likes"]),
            warmup_delay_minutes=int(row["warmup_delay_minutes"]),
            horizon_hours=float(row["horizon_hours"]),
            curve_shape=float(row["curve_shape"]),
            official_stagger_hours=float(row["official_stagger_hours"]),
            evaluated_at=str(row["evaluated_at"]),
            last_liked_at=str(row["last_liked_at"] or ""),
            excluded=bool(row["excluded"]),
        )
