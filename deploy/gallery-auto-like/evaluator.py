#!/usr/bin/env python3
"""Two-stage gallery quality evaluator: L1 rule filters + L2 VLM aesthetic review."""

from __future__ import annotations

import base64
import json
import os
import re
import shutil
import subprocess
import tempfile
import urllib.error
import urllib.parse
import urllib.request
from dataclasses import dataclass
from typing import Any, Optional

DEFAULT_VLM_SYSTEM_PROMPT = """你是 AI 创意作品画廊的资深视觉艺术总监，负责对作品进行严格、挑剔、真实分层的审美打分。
严禁当“老好人”把所有作品都打 80 分以上！请严格拉出真实质量梯度：

评分维度（总分 0-100 整数）：
1. composition (0-100, 权重 40%)：构图均衡、主体突出、光影氛围、色彩与画质清晰度。
2. defect_free (0-100, 权重 30%)：无明显 AI 崩坏（人脸五官错位、多余手指/肢体、文字乱码、鬼畜形变、拼接断层、大面积糊块或黑屏）。若存在明显畸变、严重乱码或黑屏废片，该项必须 <= 35，总分必须 < 55。
3. appeal (0-100, 权重 20%)：视觉冲击力、审美完成度、故事感或商业可用性，而非随手生成的无意义杂乱画面。
4. metadata_fit (0-100, 权重 10%)：标题/简介/标签与画面是否契合、是否有创作诚意。

分档参考（不要手软）：
- 90-100 (S)：真正惊艳、电影级或顶级商业海报/短片水准，极少数作品能达到。
- 80-89 (A)：明显好看、完成度高、光影与主体扎实，值得推荐。
- 70-79 (B)：不错、画面干净可用，但创意或细节不算惊艳。
- 55-69 (C)：普通、略显平庸或有轻微瑕疵。
- 0-54 (D)：明显低质、敷衍测试、严重 AI 畸变/崩坏、画面混乱或疑似低俗违规。

你必须只输出严格 JSON（不要 markdown 代码块，不要额外解释；请严格根据当前实际画面独立打分，不同作品分数必须拉开真实差距，严禁套用固定模板分数或空洞套话）：
{
  "subject": "<15字以内概括你实际看到的画面主体与场景>",
  "score": <0-100整数>,
  "composition": <0-100整数>,
  "defect_free": <0-100整数>,
  "appeal": <0-100整数>,
  "metadata_fit": <0-100整数>,
  "defects": ["<具体瑕疵，无瑕疵则为空数组>"],
  "reason": "<结合具体画面细节的简明中文评价，不超过40字>"
}"""

_LOW_EFFORT_EXACT = {
    "test",
    "testing",
    "demo",
    "tmp",
    "temp",
    "asdf",
    "qwer",
    "zxcv",
    "hello",
    "hi",
    "1",
    "12",
    "123",
    "1234",
    "12345",
    "111",
    "222",
    "666",
    "测试",
    "测试一下",
    "随便",
    "随便试试",
    "试一下",
    "试试",
    "无标题",
    "untitled",
    "新建作品",
    "默认标题",
}

_LOW_EFFORT_PATTERNS = [
    re.compile(r"^(?:test|demo|tmp|temp|测试)[\s_\-0-9]{0,8}$", re.IGNORECASE),
    re.compile(r"^(.)\1{2,}$"),  # e.g. "aaaa", "1111", "哈哈哈哈"
    re.compile(r"^[\W_0-9]+$"),  # only punctuation/digits
]


@dataclass
class EvaluationResult:
    score: int
    tier: str
    evaluator_kind: str
    reason: str
    metrics: dict[str, Any]


def score_to_tier(score: int) -> str:
    if score >= 90:
        return "S"
    if score >= 80:
        return "A"
    if score >= 70:
        return "B"
    if score >= 55:
        return "C"
    return "D"


def check_l1_rules(candidate: dict[str, Any], rules_cfg: dict[str, Any]) -> Optional[EvaluationResult]:
    """Return a D-tier rejection if the item fails zero-cost L1 quality checks."""
    title = str(candidate.get("title") or "").strip()
    subtitle = str(candidate.get("subtitle") or "").strip()
    poster_url = str(candidate.get("poster_url") or "").strip()
    media_url = str(candidate.get("media_url") or "").strip()
    is_official = bool(candidate.get("is_official"))

    if not poster_url and not media_url:
        return EvaluationResult(
            score=10,
            tier="D",
            evaluator_kind="rule_rejected",
            reason="缺少可访问的封面与媒体地址",
            metrics={"rule": "missing_media_url"},
        )

    check_url = poster_url or media_url
    parsed = urllib.parse.urlparse(check_url)
    if parsed.scheme not in ("http", "https") or not parsed.netloc:
        return EvaluationResult(
            score=10,
            tier="D",
            evaluator_kind="rule_rejected",
            reason="媒体地址格式无效",
            metrics={"rule": "invalid_media_url"},
        )

    if is_official:
        return None

    normalized = title.lower()
    extra_blocked = [str(w).strip().lower() for w in rules_cfg.get("blocked_title_keywords", []) if str(w).strip()]
    for kw in extra_blocked:
        if kw and kw in normalized:
            return EvaluationResult(
                score=25,
                tier="D",
                evaluator_kind="rule_rejected",
                reason=f"命中屏蔽标题关键词: {kw}",
                metrics={"rule": "blocked_keyword", "keyword": kw},
            )

    if normalized in _LOW_EFFORT_EXACT and len(subtitle) < 10:
        return EvaluationResult(
            score=20,
            tier="D",
            evaluator_kind="rule_rejected",
            reason="疑似随手测试标题，自动跳过",
            metrics={"rule": "low_effort_exact_title"},
        )

    for pattern in _LOW_EFFORT_PATTERNS:
        if pattern.match(title) and len(subtitle) < 10:
            return EvaluationResult(
                score=22,
                tier="D",
                evaluator_kind="rule_rejected",
                reason="标题为纯数字/测试字符，自动跳过",
                metrics={"rule": "low_effort_pattern"},
            )

    min_title_len = int(rules_cfg.get("min_title_chars", 2))
    if len(title) < min_title_len and len(subtitle) < 8:
        return EvaluationResult(
            score=30,
            tier="D",
            evaluator_kind="rule_rejected",
            reason="标题信息过短且无简介",
            metrics={"rule": "short_title"},
        )

    return None


def heuristic_evaluate(candidate: dict[str, Any]) -> EvaluationResult:
    """Conservative fallback heuristic when VLM is explicitly disabled."""
    score = 62
    if candidate.get("is_official"):
        score += 18
    if candidate.get("is_featured"):
        score += 8
    prompt = str(candidate.get("prompt") or "").strip()
    if candidate.get("prompt_public") and len(prompt) >= 40:
        score += 6
    tags = candidate.get("tags") or []
    if len(tags) >= 1:
        score += 3
    if str(candidate.get("subtitle") or "").strip():
        score += 3
    duration_ms = int(candidate.get("duration_ms") or 0)
    if str(candidate.get("media_type")) == "video" and duration_ms >= 10000:
        score += 4
    score = max(0, min(92, score))
    return EvaluationResult(
        score=score,
        tier=score_to_tier(score),
        evaluator_kind="heuristic_fallback",
        reason="启发式元数据保底评分（未启用视觉评审）",
        metrics={"heuristic": True},
    )


def _download_bytes(url: str, *, max_bytes: int, timeout_sec: float, user_agent: str = "ttapi-gallery-auto-like/1.0") -> tuple[bytes, str]:
    req = urllib.request.Request(url, headers={"User-Agent": user_agent})
    with urllib.request.urlopen(req, timeout=timeout_sec) as resp:
        ctype = (resp.headers.get("Content-Type") or "").split(";")[0].strip().lower()
        chunks: list[bytes] = []
        total = 0
        while True:
            chunk = resp.read(65536)
            if not chunk:
                break
            total += len(chunk)
            if total > max_bytes:
                raise ValueError(f"media exceeds max_bytes ({max_bytes})")
            chunks.append(chunk)
        return b"".join(chunks), ctype


def _guess_image_mime(data: bytes, content_type: str, url: str) -> str:
    if content_type.startswith("image/"):
        return content_type
    if data.startswith(b"\x89PNG\r\n\x1a\n"):
        return "image/png"
    if data.startswith(b"\xff\xd8\xff"):
        return "image/jpeg"
    if data.startswith(b"RIFF") and data[8:12] == b"WEBP":
        return "image/webp"
    lower = url.lower()
    if lower.endswith(".png"):
        return "image/png"
    if lower.endswith(".webp"):
        return "image/webp"
    return "image/jpeg"


def _build_video_contact_sheet(
    media_url: str,
    duration_ms: int,
    *,
    timeout_sec: float,
    max_video_bytes: int,
    ffmpeg_bin: str = "",
) -> Optional[tuple[bytes, str]]:
    """Use ffmpeg (if installed) to create a lightweight 3-frame horizontal JPEG strip."""
    ffmpeg = ffmpeg_bin.strip() if ffmpeg_bin and os.path.exists(ffmpeg_bin.strip()) else shutil.which("ffmpeg")
    if not ffmpeg or not media_url:
        return None
    parsed = urllib.parse.urlparse(media_url)
    if parsed.scheme not in ("http", "https"):
        return None

    # Download bounded bytes to a temp file so ffmpeg never streams unbounded remote media.
    try:
        video_bytes, _ = _download_bytes(media_url, max_bytes=max_video_bytes, timeout_sec=timeout_sec)
    except Exception:
        return None

    with tempfile.TemporaryDirectory(prefix="gal_vlm_") as tmpdir:
        src_path = os.path.join(tmpdir, "input.mp4")
        out_path = os.path.join(tmpdir, "strip.jpg")
        with open(src_path, "wb") as f:
            f.write(video_bytes)

        duration_s = max(3.0, (duration_ms / 1000.0) if duration_ms > 0 else 10.0)
        t1 = round(min(duration_s * 0.15, max(0.5, duration_s - 1.5)), 2)
        t2 = round(min(duration_s * 0.50, max(1.0, duration_s - 1.0)), 2)
        t3 = round(min(duration_s * 0.85, max(1.5, duration_s - 0.5)), 2)
        filter_expr = (
            f"select='isnan(prev_selected_t)+gte(t,{t1})*lt(prev_selected_t,{t1})"
            f"+gte(t,{t2})*lt(prev_selected_t,{t2})+gte(t,{t3})*lt(prev_selected_t,{t3})',"
            "scale=384:-2,tile=3x1"
        )
        cmd = [
            ffmpeg,
            "-hide_banner",
            "-loglevel",
            "error",
            "-y",
            "-i",
            src_path,
            "-vf",
            filter_expr,
            "-frames:v",
            "1",
            "-q:v",
            "5",
            out_path,
        ]
        try:
            proc = subprocess.run(cmd, capture_output=True, timeout=timeout_sec, check=False)
            if proc.returncode != 0 or not os.path.exists(out_path) or os.path.getsize(out_path) < 1024:
                return None
            with open(out_path, "rb") as f:
                return f.read(), "image/jpeg"
        except Exception:
            return None


def _extract_json_object(text: str) -> dict[str, Any]:
    cleaned = (text or "").strip()
    if cleaned.startswith("```"):
        cleaned = re.sub(r"^```(?:json)?\s*", "", cleaned, flags=re.IGNORECASE)
        cleaned = re.sub(r"\s*```$", "", cleaned)
    try:
        parsed = json.loads(cleaned)
        if isinstance(parsed, dict):
            return parsed
    except json.JSONDecodeError:
        pass
    start = cleaned.find("{")
    end = cleaned.rfind("}")
    if start >= 0 and end > start:
        parsed = json.loads(cleaned[start : end + 1])
        if isinstance(parsed, dict):
            return parsed
    raise ValueError("VLM response did not contain a valid JSON object")


def parse_vlm_score_payload(raw_text: str) -> EvaluationResult:
    data = _extract_json_object(raw_text)

    def _clamp(key: str, default: int) -> int:
        val = data.get(key, default)
        try:
            return max(0, min(100, int(round(float(val)))))
        except (TypeError, ValueError):
            return default

    composition = _clamp("composition", 60)
    defect_free = _clamp("defect_free", 60)
    appeal = _clamp("appeal", 60)
    metadata_fit = _clamp("metadata_fit", 60)
    weighted = int(round(composition * 0.40 + defect_free * 0.30 + appeal * 0.20 + metadata_fit * 0.10))
    reported = _clamp("score", weighted)
    # Blend reported score and sub-scores, and hard-cap severe defect items below 55.
    final_score = int(round(reported * 0.5 + weighted * 0.5))
    if defect_free <= 35:
        final_score = min(final_score, 48)
    final_score = max(0, min(100, final_score))

    defects = data.get("defects")
    if not isinstance(defects, list):
        defects = []
    defects_clean = [str(d).strip()[:60] for d in defects[:5] if str(d).strip()]
    reason = str(data.get("reason") or "").strip()[:180]
    if not reason:
        reason = "视觉综合评估完成"

    return EvaluationResult(
        score=final_score,
        tier=score_to_tier(final_score),
        evaluator_kind="vlm",
        reason=reason,
        metrics={
            "reported_score": reported,
            "composition": composition,
            "defect_free": defect_free,
            "appeal": appeal,
            "metadata_fit": metadata_fit,
            "defects": defects_clean,
        },
    )


class GalleryEvaluator:
    def __init__(self, cfg: dict[str, Any], vlm_api_key: str = "") -> None:
        self.cfg = cfg
        self.vlm_cfg = cfg.get("vlm") or {}
        self.rules_cfg = cfg.get("rules") or {}
        self.vlm_api_key = vlm_api_key

    def evaluate(self, candidate: dict[str, Any]) -> EvaluationResult:
        l1 = check_l1_rules(candidate, self.rules_cfg)
        if l1 is not None:
            return l1

        if not self.vlm_cfg.get("enabled", True):
            return heuristic_evaluate(candidate)

        provider_format = str(self.vlm_cfg.get("provider_format", "openai")).strip().lower()
        if provider_format != "local_mlx" and not self.vlm_api_key:
            if self.vlm_cfg.get("fallback_to_heuristic_on_error", False):
                return heuristic_evaluate(candidate)
            raise RuntimeError("VLM is enabled but API key is missing")

        try:
            if provider_format == "local_mlx":
                self._check_local_busy_guard()
            images = self._collect_visual_inputs(candidate)
            if not images:
                raise RuntimeError("no downloadable image/poster available for visual review")
            raw_text = self._call_vlm(candidate, images)
            return parse_vlm_score_payload(raw_text)
        except Exception:
            if self.vlm_cfg.get("fallback_to_heuristic_on_error", False):
                return heuristic_evaluate(candidate)
            raise

    def _check_local_busy_guard(self) -> None:
        queue_url = str(self.vlm_cfg.get("comfyui_queue_url") or "").strip()
        if not queue_url:
            return
        try:
            req = urllib.request.Request(queue_url, headers={"User-Agent": "ttapi-gallery-auto-like/1.0"})
            with urllib.request.urlopen(req, timeout=3.0) as resp:
                data = json.loads(resp.read().decode("utf-8"))
        except Exception:
            return
        if isinstance(data, dict):
            running = data.get("queue_running") or []
            pending = data.get("queue_pending") or []
            if len(running) > 0 or len(pending) > 0:
                raise RuntimeError(
                    f"local_mlx deferred: ComfyUI upscale busy (running={len(running)}, pending={len(pending)})"
                )

    def _collect_visual_inputs(self, candidate: dict[str, Any]) -> list[tuple[bytes, str, str]]:
        timeout = float(self.vlm_cfg.get("media_download_timeout_sec", 20))
        max_img_bytes = int(self.vlm_cfg.get("max_image_bytes", 12 * 1024 * 1024))
        max_vid_bytes = int(self.vlm_cfg.get("max_video_bytes", 35 * 1024 * 1024))
        images: list[tuple[bytes, str, str]] = []

        poster_url = str(candidate.get("poster_url") or "").strip()
        media_url = str(candidate.get("media_url") or "").strip()
        media_type = str(candidate.get("media_type") or "").strip().lower()

        primary_img_url = poster_url if poster_url else (media_url if media_type == "image" else "")
        if primary_img_url:
            data, ctype = _download_bytes(primary_img_url, max_bytes=max_img_bytes, timeout_sec=timeout)
            mime = _guess_image_mime(data, ctype, primary_img_url)
            images.append((data, mime, "作品封面/原图"))

        if (
            media_type == "video"
            and media_url
            and self.vlm_cfg.get("video_storyboard_enabled", True)
        ):
            strip = _build_video_contact_sheet(
                media_url,
                int(candidate.get("duration_ms") or 0),
                timeout_sec=timeout,
                max_video_bytes=max_vid_bytes,
                ffmpeg_bin=str(self.vlm_cfg.get("ffmpeg_bin") or ""),
            )
            if strip is not None:
                images.append((strip[0], strip[1], "视频前/中/后三帧拼图"))

        return images

    def _build_user_text(self, candidate: dict[str, Any], image_labels: list[str]) -> str:
        tags = ", ".join(str(t) for t in (candidate.get("tags") or []))
        prompt = str(candidate.get("prompt") or "").strip()
        if len(prompt) > 360:
            prompt = prompt[:360] + "..."
        lines = [
            f"作品类型: {candidate.get('media_type', '')} / 频道: {candidate.get('channel', '')}",
            f"标题: {candidate.get('title', '')}",
            f"副标题: {candidate.get('subtitle', '')}",
            f"标签: {tags or '无'}",
            f"模型: {candidate.get('model', '')} / 画幅: {candidate.get('ratio', '')} / 时长ms: {candidate.get('duration_ms', 0)}",
            f"公开提示词: {prompt if candidate.get('prompt_public') and prompt else '未公开'}",
            f"附带视觉素材: {', '.join(image_labels)}",
            "请结合画面实际观感严格打分并仅输出 JSON。",
        ]
        return "\n".join(lines)

    def _call_vlm(self, candidate: dict[str, Any], images: list[tuple[bytes, str, str]]) -> str:
        provider_format = str(self.vlm_cfg.get("provider_format", "openai")).strip().lower()
        system_prompt = str(self.vlm_cfg.get("system_prompt") or DEFAULT_VLM_SYSTEM_PROMPT)
        user_text = self._build_user_text(candidate, [lbl for _, _, lbl in images])
        timeout = float(self.vlm_cfg.get("request_timeout_sec", 45))

        if provider_format == "local_mlx":
            return self._call_local_mlx(system_prompt, user_text, images, timeout)
        if provider_format == "gemini":
            return self._call_gemini_native(system_prompt, user_text, images, timeout)
        return self._call_openai_compat(system_prompt, user_text, images, timeout)

    def _call_local_mlx(
        self,
        system_prompt: str,
        user_text: str,
        images: list[tuple[bytes, str, str]],
        timeout: float,
    ) -> str:
        mlx_python = str(self.vlm_cfg.get("mlx_python") or "").strip()
        model = str(self.vlm_cfg.get("model") or "mlx-community/Qwen2.5-VL-3B-Instruct-4bit").strip()
        if not mlx_python:
            raise ValueError("vlm.mlx_python is required for local_mlx provider_format")
        helper = str(
            self.vlm_cfg.get("mlx_helper_script")
            or os.path.join(os.path.dirname(os.path.abspath(__file__)), "mlx_vlm_score.py")
        )
        with tempfile.TemporaryDirectory(prefix="gal_mlx_") as tmpdir:
            sys_file = os.path.join(tmpdir, "system.txt")
            usr_file = os.path.join(tmpdir, "user.txt")
            with open(sys_file, "w", encoding="utf-8") as f:
                f.write(system_prompt)
            with open(usr_file, "w", encoding="utf-8") as f:
                f.write(user_text)

            cmd = [
                mlx_python,
                helper,
                "--model",
                model,
                "--system-prompt-file",
                sys_file,
                "--user-text-file",
                usr_file,
                "--max-tokens",
                str(int(self.vlm_cfg.get("max_tokens", 260))),
                "--max-side",
                str(int(self.vlm_cfg.get("max_image_side", 768))),
            ]
            hf_home = str(self.vlm_cfg.get("hf_home") or "").strip()
            if hf_home:
                cmd.extend(["--hf-home", hf_home])
            hf_endpoint = str(self.vlm_cfg.get("hf_endpoint") or "").strip()
            if hf_endpoint:
                cmd.extend(["--hf-endpoint", hf_endpoint])
            if self.vlm_cfg.get("offline", True):
                cmd.append("--offline")

            for idx, (raw, mime, _) in enumerate(images):
                ext = ".webp" if "webp" in mime else (".png" if "png" in mime else ".jpg")
                img_path = os.path.join(tmpdir, f"input_{idx}{ext}")
                with open(img_path, "wb") as f:
                    f.write(raw)
                cmd.extend(["--image", img_path])

            proc = subprocess.run(
                cmd,
                capture_output=True,
                text=True,
                timeout=max(30.0, timeout),
                check=False,
            )
            if proc.returncode != 0:
                err_tail = (proc.stderr or proc.stdout or "").strip()[-400:]
                raise RuntimeError(f"local_mlx scorer exited {proc.returncode}: {err_tail}")
            return (proc.stdout or "").strip()

    def _call_openai_compat(
        self,
        system_prompt: str,
        user_text: str,
        images: list[tuple[bytes, str, str]],
        timeout: float,
    ) -> str:
        base_url = str(self.vlm_cfg.get("base_url") or "").rstrip("/")
        model = str(self.vlm_cfg.get("model") or "gemini-2.5-flash")
        if not base_url:
            raise ValueError("vlm.base_url is required")
        endpoint = base_url if base_url.endswith("/chat/completions") else f"{base_url}/chat/completions"

        content: list[dict[str, Any]] = [{"type": "text", "text": user_text}]
        for raw, mime, _ in images:
            b64 = base64.b64encode(raw).decode("ascii")
            content.append(
                {
                    "type": "image_url",
                    "image_url": {"url": f"data:{mime};base64,{b64}", "detail": "low"},
                }
            )

        payload = {
            "model": model,
            "temperature": 0.15,
            "max_tokens": 350,
            "messages": [
                {"role": "system", "content": system_prompt},
                {"role": "user", "content": content},
            ],
        }
        req = urllib.request.Request(
            endpoint,
            data=json.dumps(payload).encode("utf-8"),
            method="POST",
            headers={
                "Content-Type": "application/json",
                "Authorization": f"Bearer {self.vlm_api_key}",
                "User-Agent": "ttapi-gallery-auto-like/1.0",
            },
        )
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            body = json.loads(resp.read().decode("utf-8"))
        choices = body.get("choices") or []
        if not choices:
            raise ValueError("empty choices from OpenAI-compatible VLM endpoint")
        message = choices[0].get("message") or {}
        content_val = message.get("content")
        if isinstance(content_val, list):
            parts = [str(p.get("text") or "") for p in content_val if isinstance(p, dict)]
            return "\n".join(parts)
        return str(content_val or "")

    def _call_gemini_native(
        self,
        system_prompt: str,
        user_text: str,
        images: list[tuple[bytes, str, str]],
        timeout: float,
    ) -> str:
        base_url = str(self.vlm_cfg.get("base_url") or "https://generativelanguage.googleapis.com").rstrip("/")
        model = str(self.vlm_cfg.get("model") or "gemini-2.5-flash")
        endpoint = f"{base_url}/v1beta/models/{urllib.parse.quote(model, safe='')}:generateContent"

        parts: list[dict[str, Any]] = [{"text": user_text}]
        for raw, mime, _ in images:
            parts.append(
                {
                    "inline_data": {
                        "mime_type": mime,
                        "data": base64.b64encode(raw).decode("ascii"),
                    }
                }
            )
        payload = {
            "system_instruction": {"parts": [{"text": system_prompt}]},
            "contents": [{"role": "user", "parts": parts}],
            "generationConfig": {
                "temperature": 0.15,
                "maxOutputTokens": 350,
                "responseMimeType": "application/json",
            },
        }
        headers = {
            "Content-Type": "application/json",
            "User-Agent": "ttapi-gallery-auto-like/1.0",
        }
        auth_mode = str(self.vlm_cfg.get("auth_mode") or "x-goog-api-key").strip().lower()
        if auth_mode == "bearer":
            headers["Authorization"] = f"Bearer {self.vlm_api_key}"
        else:
            headers["x-goog-api-key"] = self.vlm_api_key

        req = urllib.request.Request(
            endpoint,
            data=json.dumps(payload).encode("utf-8"),
            method="POST",
            headers=headers,
        )
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            body = json.loads(resp.read().decode("utf-8"))
        candidates = body.get("candidates") or []
        if not candidates:
            raise ValueError("empty candidates from Gemini native VLM endpoint")
        resp_parts = (candidates[0].get("content") or {}).get("parts") or []
        return "\n".join(str(p.get("text") or "") for p in resp_parts if isinstance(p, dict))
