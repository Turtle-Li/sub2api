import asyncio
import base64
import io
import json
import subprocess
import sys
import tempfile
from pathlib import Path
from threading import Event
from types import SimpleNamespace

import httpx
import pytest
from PIL import Image

from app.config import Settings
from app.main import create_app
from app.mlx_analyzer import Inference, MLXEngine
from app.preprocess import merge_shots


@pytest.fixture(scope="session")
def video(tmp_path_factory):
    # Red -> blue hard cut at 2s, then blue -> white dissolve at 3.7–4.3s.
    path = tmp_path_factory.mktemp("media") / "test.mp4"
    subprocess.run(
        [
            "ffmpeg",
            "-v",
            "error",
            "-f",
            "lavfi",
            "-i",
            "color=red:s=960x540:r=30:d=2",
            "-f",
            "lavfi",
            "-i",
            "color=blue:s=960x540:r=30:d=2.3",
            "-f",
            "lavfi",
            "-i",
            "color=white:s=960x540:r=30:d=2.3",
            "-filter_complex",
            "[1:v][2:v]xfade=transition=fade:duration=0.6:offset=1.7[tail];"
            "[0:v][tail]concat=n=2:v=1:a=0,format=yuv420p",
            "-an",
            "-c:v",
            "libx264",
            str(path),
        ],
        check=True,
    )
    return path.read_bytes()


def client(app):
    return httpx.AsyncClient(transport=httpx.ASGITransport(app=app), base_url="http://worker")


def test_auth_and_role(tmp_path, monkeypatch):
    path = tmp_path / "test-key"
    path.write_text(" test-token\n")
    monkeypatch.setenv("WORKER_API_KEY_FILE", str(path))
    monkeypatch.setenv("WORKER_API_KEY", "ignored")
    monkeypatch.setenv("WORKER_ROLE", "preprocess_only")
    settings = Settings.from_env()
    assert "test-token" not in repr(settings)

    async def check():
        async with client(create_app(settings)) as c:
            health = await c.get("/health")
            assert health.status_code == 200
            assert health.json() == dict(
                status="ok",
                role="preprocess_only",
                mlx_enabled=False,
                mlx_model=settings.mlx_model,
                busy=False,
                queue_depth=0,
                comfy_busy=False,
                peak_metal_gb=0.0,
            )
            for url in ("/v1/preprocess", "/v1/analyze/mlx", "/v1/unknown"):
                for auth in ("", "Bearer ignored", "Basic test-token"):
                    r = await c.post(url, headers={"Authorization": auth}, content=b"not json")
                    assert r.status_code == 401
                    assert r.json() == {"error": {"code": "unauthorized", "message": "invalid token"}}
            r = await c.post("/v1/analyze/mlx", headers={"Authorization": "Bearer test-token"})
            assert r.status_code == 503
            assert r.json() == {
                "error": {"code": "mlx_disabled", "message": "mlx analyzer not enabled on this worker"}
            }

    asyncio.run(check())


def test_preprocess(video, tmp_path):
    async def check():
        async with client(create_app(Settings(api_key="test"))) as c:
            return await c.post(
                "/v1/preprocess",
                files={"file": ("sample.MP4", video)},
                headers={"Authorization": "Bearer test"},
            )

    r = asyncio.run(check())
    assert r.status_code == 200, r.text[:180]
    data = r.json()
    assert data["source_meta"] == dict(
        duration_ms=6000, width=960, height=540, fps=30.0, has_audio=False, size_bytes=len(video)
    )
    assert data["detector_used"] == "histogram(0.03)"
    shots = data["shots"]
    assert [s["shot_id"] for s in shots] == [1, 2, 3]
    assert shots[0]["start_ms"] == 0 and shots[0]["end_ms"] == 2000
    assert shots[0]["transition_out_detected"] == "hard_cut"
    assert shots[1]["transition_out_detected"].startswith("fade_dissolve (37")
    assert shots[2]["transition_out_detected"] == "none"
    assert sum(s["duration_ms"] for s in shots) == shots[-1]["end_ms"] == 6000
    for shot in shots:
        assert set(shot["keyframes_b64"]) == {"start", "mid", "end"}
        for b64 in shot["keyframes_b64"].values():
            frame = Image.open(io.BytesIO(base64.b64decode(b64, validate=True)))
            assert frame.format == "JPEG" and frame.width == 640
    sheet = Image.open(io.BytesIO(base64.b64decode(data["contact_sheet_b64"], validate=True)))
    assert sheet.format == "JPEG" and sheet.height > 0
    out = tmp_path / "analysis.mp4"
    out.write_bytes(base64.b64decode(data["analysis_480p_b64"], validate=True))
    streams = json.loads(
        subprocess.check_output(
            [
                "ffprobe",
                "-v",
                "error",
                "-show_streams",
                "-of",
                "json",
                str(out),
            ]
        )
    )["streams"]
    assert len(streams) == 1 and streams[0]["codec_name"] == "h264"
    assert (streams[0]["width"], streams[0]["height"], streams[0]["avg_frame_rate"]) == (854, 480, "15/1")
    assert data["elapsed_ms"] > 0


def test_audio_and_optional_outputs(tmp_path):
    path = tmp_path / "audio.mp4"
    subprocess.run(
        [
            "ffmpeg",
            "-v",
            "error",
            "-f",
            "lavfi",
            "-i",
            "color=red:r=24:d=1",
            "-f",
            "lavfi",
            "-i",
            "anullsrc=d=1",
            "-c:v",
            "libx264",
            "-c:a",
            "aac",
            str(path),
        ],
        check=True,
    )

    async def check():
        async with client(create_app(Settings())) as c:
            for include in (True, False):
                r = await c.post(
                    "/v1/preprocess",
                    files={"file": ("clip.mp4", path.read_bytes())},
                    data={
                        "detector": "content",
                        "include_keyframes_b64": "false",
                        "include_analysis_video_b64": str(include),
                        "max_analysis_fps": "8",
                    },
                )
                assert r.status_code == 200, r.text[:120]
                data = r.json()
                assert data["source_meta"]["has_audio"] is True
                assert data["detector_used"] == "content(27.0)"
                assert data["shots"] == [
                    dict(
                        shot_id=1,
                        start_ms=0,
                        end_ms=1000,
                        duration_ms=1000,
                        transition_out_detected="none",
                        keyframes_b64={},
                    )
                ]
                assert data["contact_sheet_b64"]
                if not include:
                    assert data["analysis_480p_b64"] == ""
                    continue
                out = tmp_path / "out.mp4"
                out.write_bytes(base64.b64decode(data["analysis_480p_b64"], validate=True))
                streams = json.loads(
                    subprocess.check_output(
                        [
                            "ffprobe",
                            "-v",
                            "error",
                            "-show_streams",
                            "-of",
                            "json",
                            str(out),
                        ]
                    )
                )["streams"]
                assert streams[0]["avg_frame_rate"] == "8/1"
                assert streams[1]["codec_name"] == "aac" and streams[1]["channels"] == 1

    asyncio.run(check())


def test_upload_limits_and_cleanup(video, tmp_path, monkeypatch):
    monkeypatch.setattr(tempfile, "tempdir", str(tmp_path))

    async def check():
        for settings, name, value, code in [
            (Settings(max_video_bytes=len(video) - 1), "a.mp4", video, 413),
            (Settings(max_video_bytes=10), "a.mp4", b"x" * 70000, 413),
            (Settings(max_duration_sec=5), "a.mp4", video, 422),
            (Settings(), "a.exe", video, 415),
            (Settings(), "a.webm", video, 415),
            (Settings(), "a.mp4", b"not video", 415),
            (Settings(), "a.mp4", b"....ftypisom", 422),
            (Settings(max_video_bytes=len(video)), "a.mp4", video, 200),
        ]:
            async with client(create_app(settings)) as c:
                r = await c.post("/v1/preprocess", files={"file": (name, value)})
                assert r.status_code == code, r.text[:180]
                assert not list(tmp_path.iterdir())

    asyncio.run(check())


def test_dissolve_threshold_and_boundaries():
    shots = merge_shots([500, 1300, 1800, 2400, 3600], 3900, 800)
    assert [s.duration_ms for s in shots] == [500, 1900, 1200, 300]
    assert shots[1].transition_out_detected == "fade_dissolve (1300ms-2400ms)"
    assert shots[-1].transition_out_detected == "none"


@pytest.fixture
def payload(video):
    return dict(
        analysis_480p_b64=base64.b64encode(video).decode(),
        source_meta=dict(
            duration_ms=6000, width=960, height=540, fps=30.0, has_audio=False, size_bytes=len(video)
        ),
        shots=[
            dict(
                shot_id=1,
                start_ms=0,
                end_ms=6000,
                duration_ms=6000,
                transition_out_detected="none",
                keyframes_b64={"mid": "not-in-prompt"},
            )
        ],
        transcript="测试文本",
        model=Settings().mlx_model,
        fps=1.0,
        max_tokens=2200,
    )


class MockEngine:
    def __init__(self, payload):
        self.started = Event()
        self.finish = Event()
        self.finish.set()
        self.paths = []
        self.result = dict(
            schema_version="video_breakdown.v1",
            source_meta=payload["source_meta"],
            global_profile={"summary": "色彩变换"},
            shots=[
                dict(
                    shot_id=1,
                    start_ms=0,
                    end_ms=6000,
                    duration_ms=6000,
                    source_type="动画",
                    shot_size="全景",
                    camera_angle="平视",
                    camera_movement="固定",
                    transition_in="none",
                    transition_out="none",
                    subject_action="红色变为蓝色",
                    lighting_color="鲜明",
                    on_screen_text="",
                    narration="",
                    sfx_cue="",
                    clone_blueprint=dict(
                        replaceable_slots=["颜色"],
                        first_frame_prompt="红色",
                        video_prompt="颜色变化",
                        video_ref_recommended=True,
                    ),
                )
            ],
        )

    def infer(self, video_path, prompt, fps, max_tokens):
        self.paths.append(Path(video_path))
        assert self.paths[-1].read_bytes()[4:8] == b"ftyp"
        assert "测试文本" in prompt and "not-in-prompt" not in prompt
        assert fps == 1.0 and max_tokens == 2200
        self.started.set()
        assert self.finish.wait(5)
        return Inference(json.dumps(self.result), 0.0, 1.2, 6.65)


@pytest.mark.parametrize("state", [{"busy": True}, {"in_flight": 1}, {"queue_depth": 2}, {}])
def test_comfy_admission(state, monkeypatch, payload):
    engine = MockEngine(payload)
    url = "http://comfy.test/health"

    async def get(self, endpoint):
        assert endpoint == url and self.timeout.read == 2
        return httpx.Response(200, json=state, request=httpx.Request("GET", endpoint))

    async def check():
        app = create_app(Settings(role="full_mlx", comfy_health_url=url), engine)
        async with client(app) as c:
            r = await c.post("/v1/analyze/mlx", json=payload)
            if state:
                assert r.status_code == 429
                assert r.json() == {
                    "error": {"code": "worker_busy_comfy", "message": "edge node busy with image upscale"}
                }
            else:
                assert r.status_code == 503 and r.json()["error"]["code"] == "comfy_unavailable"
            assert not engine.paths

    monkeypatch.setattr(httpx.AsyncClient, "get", get)
    asyncio.run(check())


@pytest.mark.parametrize("queue", [0, 1])
def test_mlx_lock_and_markdown(payload, queue):
    engine = MockEngine(payload)
    engine.finish.clear()

    async def check():
        app = create_app(Settings(role="full_mlx", mlx_max_queue=queue), engine)
        async with client(app) as c:
            url = "/v1/analyze/mlx"
            tasks = [asyncio.create_task(c.post(url, json=payload))]
            try:
                assert await asyncio.to_thread(engine.started.wait, 3)
                if queue:
                    tasks.append(asyncio.create_task(c.post(url, json=payload)))
                    await asyncio.sleep(0)
                health = (await c.get("/health")).json()
                assert health["busy"] and health["queue_depth"] == queue
                r = await c.post(url, json=payload)
                assert r.status_code == 429 and r.json()["error"]["code"] == "worker_busy"
                assert len(engine.paths) == 1
            finally:
                engine.finish.set()
            for response in await asyncio.gather(*tasks):
                assert response.status_code == 200, response.text[:160]
                result = response.json()
                assert result["breakdown"] == engine.result
                assert "timeline.md" in result["video_md"] and "色彩变换" in result["video_md"]
                assert "shot_01.md" in result["timeline_md"]
                page = result["shot_markdowns"]["shot_01.md"]
                assert "VIDEO.md" in page and "颜色变化" in page
                assert result["metrics"]["gen_s"] == 1.2 and result["metrics"]["peak_rss_gb"] > 0
            health = (await c.get("/health")).json()
            assert not health["busy"] and health["peak_metal_gb"] == 6.65
            assert all(not path.parent.exists() for path in engine.paths)

    asyncio.run(check())


def test_mlx_limits_and_invalid_output(payload):
    engine = MockEngine(payload)

    async def check():
        url = "/v1/analyze/mlx"
        async with client(create_app(Settings(role="full_mlx", mlx_max_duration_sec=5), engine)) as c:
            assert (await c.post(url, json=payload)).status_code == 422
            shorter = dict(
                payload,
                source_meta=dict(payload["source_meta"], duration_ms=1000),
                shots=[dict(shot_id=1, start_ms=0, end_ms=1000, duration_ms=1000)],
            )
            assert (await c.post(url, json=shorter)).json()["error"]["code"] == "video_too_long"
        async with client(create_app(Settings(role="full_mlx"), engine)) as c:
            for bad in (dict(model="other"), dict(analysis_480p_b64="!"), dict(shots=[])):
                assert (await c.post(url, json=payload | bad)).status_code == 422
            assert not engine.paths
            original = engine.result
            for bad in (
                dict(schema_version="unknown"),
                dict(shots=[]),
                dict(shots=[dict(engine.result["shots"][0], end_ms=1)]),
            ):
                engine.result = original | bad
                response = await c.post(url, json=payload)
                assert response.status_code == 502
                assert response.json()["error"]["code"] == "invalid_mlx_output"
                assert "测试文本" not in response.text
                assert not engine.paths[-1].parent.exists()

    asyncio.run(check())


def test_cancel_keeps_slot_until_native_engine_returns(payload):
    engine = MockEngine(payload)
    engine.finish.clear()

    async def check():
        async with client(create_app(Settings(role="full_mlx"), engine)) as c:
            url = "/v1/analyze/mlx"
            task = asyncio.create_task(c.post(url, json=payload))
            try:
                assert await asyncio.to_thread(engine.started.wait, 3)
                task.cancel()
                await asyncio.sleep(0)
                assert (await c.post(url, json=payload)).status_code == 429
                assert engine.paths[0].exists()
            finally:
                engine.finish.set()
            with pytest.raises(asyncio.CancelledError):
                await task
            assert not engine.paths[0].parent.exists()
            assert not (await c.get("/health")).json()["busy"]

    asyncio.run(check())


def test_mlx_native_call_and_cache(monkeypatch):
    calls = []
    model_name = Settings().mlx_model
    engine = MLXEngine(model_name)

    def load(name):
        calls.append(name)
        return "model", "processor"

    def format_prompt(processor, config, prompt, *, video):
        assert (processor, config, prompt, video) == ("processor", model_name, "test", "test.mp4")
        return "formatted"

    def generate(model, processor, formatted, **kwargs):
        assert (model, processor, formatted) == ("model", "processor", "formatted")
        assert kwargs == dict(video="test.mp4", fps=1.0, max_tokens=2200, temperature=0.1)
        return SimpleNamespace(text="result")

    core = SimpleNamespace(get_peak_memory=lambda: 6_650_000_000)
    monkeypatch.setitem(sys.modules, "mlx", SimpleNamespace(core=core))
    monkeypatch.setitem(sys.modules, "mlx.core", core)
    monkeypatch.setitem(sys.modules, "mlx_vlm", SimpleNamespace(load=load, generate=generate))
    monkeypatch.setitem(sys.modules, "mlx_vlm.utils", SimpleNamespace(load_config=lambda name: name))
    monkeypatch.setitem(
        sys.modules, "mlx_vlm.prompt_utils", SimpleNamespace(apply_chat_template=format_prompt)
    )
    for _ in range(2):
        out = engine.infer("test.mp4", "test", 1.0, 2200)
        assert out.text == "result" and out.peak_metal_gb == 6.65
    assert calls == [model_name] and out.load_s == 0.0


def test_mlx_strips_think_and_fenced_json_with_structured_profile(payload):
    engine = MockEngine(payload)
    engine.result["global_profile"] = {
        "category": "商业广告",
        "hook_0_3s": "红蓝强对比切入",
        "visual_style": "高饱和极简",
        "narrative_formula": ["开场撞色", "叠化收尾"],
    }
    raw_without_meta = {k: v for k, v in engine.result.items() if k != "source_meta"}

    class WrappedEngine(MockEngine):
        def infer(self, video_path, prompt, fps, max_tokens):
            self.paths.append(Path(video_path))
            wrapped = f"<think>分析中</think>\n```json\n{json.dumps(raw_without_meta, ensure_ascii=False)}\n```"
            return Inference(wrapped, 0.0, 0.8, 6.4)

    async def check():
        async with client(create_app(Settings(role="full_mlx"), WrappedEngine(payload))) as c:
            r = await c.post("/v1/analyze/mlx", json=payload)
            assert r.status_code == 200, r.text[:200]
            data = r.json()
            assert data["breakdown"]["source_meta"] == payload["source_meta"]
            assert data["breakdown"]["global_profile"]["narrative_formula"] == ["开场撞色", "叠化收尾"]
            assert "开场撞色 → 叠化收尾" in data["video_md"]

    asyncio.run(check())
