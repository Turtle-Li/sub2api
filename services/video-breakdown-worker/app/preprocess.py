import base64
import json
import shutil
import subprocess
from collections.abc import Iterator
from fractions import Fraction
from pathlib import Path
from time import monotonic
from typing import BinaryIO

import cv2
from PIL import Image, ImageDraw, ImageFont, ImageOps
from scenedetect import ContentDetector, HistogramDetector, SceneManager
from scenedetect.backends.opencv import VideoCaptureAdapter

from .config import Settings
from .schemas import Options, Shot, SourceMeta, WorkerError

cv2.setNumThreads(1)
POSITIONS = ("start", "mid", "end")


def check_container(suffix: str, header: bytes) -> str:
    if suffix == ".webm" and header.startswith(b"\x1a\x45\xdf\xa3"):
        return "matroska"
    if suffix in (".mp4", ".mov") and header[4:8] == b"ftyp" and len(header) >= 12:
        return "mov"
    raise WorkerError(415, "invalid_video", "expected MP4, MOV or WebM")


def media_command(args: list[str], timeout: int) -> bytes:
    try:
        return subprocess.run(
            args,
            stdin=subprocess.DEVNULL,
            stdout=subprocess.PIPE,
            stderr=subprocess.DEVNULL,
            timeout=timeout,
            check=True,
        ).stdout
    except subprocess.TimeoutExpired:
        raise WorkerError(504, "media_timeout", "video processing timed out") from None
    except subprocess.CalledProcessError:
        raise WorkerError(422, "invalid_video", "cannot process video") from None


def probe(path: Path, duration_limit: int) -> SourceMeta:
    with path.open("rb") as f:
        container = check_container(path.suffix, f.read(12))
    raw = media_command(
        [
            "ffprobe",
            "-v",
            "error",
            "-protocol_whitelist",
            "file",
            "-f",
            container,
            "-show_entries",
            "format=duration:stream=codec_type,width,height,avg_frame_rate,r_frame_rate,duration",
            "-of",
            "json",
            str(path),
        ],
        15,
    )
    try:
        info = json.loads(raw)
        streams = info["streams"]
        video = next(s for s in streams if s["codec_type"] == "video")
        duration = max(float(info["format"].get("duration", 0)), float(video.get("duration", 0)))
        if duration > duration_limit:
            raise WorkerError(422, "video_too_long", "video exceeds duration limit")
        rate = video.get("avg_frame_rate")
        if not rate or rate == "0/0":
            rate = video["r_frame_rate"]
        meta = SourceMeta(
            duration_ms=round(duration * 1000),
            width=video["width"],
            height=video["height"],
            fps=float(Fraction(rate)),
            has_audio=any(s["codec_type"] == "audio" for s in streams),
            size_bytes=path.stat().st_size,
        )
    except (KeyError, ValueError, ZeroDivisionError, OverflowError, StopIteration):
        raise WorkerError(422, "invalid_video", "invalid video metadata") from None
    # Bound decoded buffers independently of the compressed upload limit.
    if max(meta.width, meta.height) > 4096 or meta.width * meta.height > 4096 * 2160 or meta.fps > 120:
        raise WorkerError(422, "video_too_complex", "video exceeds decoder limits")
    return meta


def merge_shots(cuts: list[int], duration: int, merge_ms: int) -> list[Shot]:
    # Cut points are half-open. A dissolve belongs to the outgoing shot, never
    # leaving a hole in the authoritative timeline or swallowing the last shot.
    bounds = [0, *sorted({ms for ms in cuts if 0 < ms < duration}), duration]
    shots: list[Shot] = []
    dissolve_start = None
    for start, end in zip(bounds, bounds[1:]):
        if shots and end < duration and end - start < merge_ms:
            prev = shots[-1]
            if dissolve_start is None:
                dissolve_start = start
            prev.transition_out_detected = f"fade_dissolve ({dissolve_start}ms-{end}ms)"
            prev.end_ms = end
            prev.duration_ms = end - prev.start_ms
            continue
        dissolve_start = None
        shots.append(
            Shot(
                shot_id=len(shots) + 1,
                start_ms=start,
                end_ms=end,
                duration_ms=end - start,
                transition_out_detected="none" if end == duration else "hard_cut",
            )
        )
    return shots


def load_font(size: int):
    for name in (
        "DejaVuSans.ttf",
        "/System/Library/Fonts/Supplemental/Arial.ttf",
        "/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf",
    ):
        try:
            return ImageFont.truetype(name, size)
        except OSError:
            continue
    return ImageFont.load_default(size=size)


def extract_frames(cap, shots: list[Shot], meta: SourceMeta, folder: Path, include: bool):
    # Keep one sheet and one decoded frame live. JPEG's longest side is limited.
    cell_h = min(144, 64000 // len(shots))
    if cell_h < 24:
        raise WorkerError(422, "too_many_shots", "too many shots for a contact sheet")
    cell_w = max(144, cell_h * 16 // 9)
    sheet = Image.new("RGB", (cell_w * 3, cell_h * len(shots)), "black")
    draw = ImageDraw.Draw(sheet)
    font = load_font(11 if cell_w < 190 else 15)
    frame_count = int(cap.get(cv2.CAP_PROP_FRAME_COUNT))
    for row, shot in enumerate(shots):
        first = round(shot.start_ms * meta.fps / 1000)
        last = max(first, round(shot.end_ms * meta.fps / 1000) - 1)
        # Container audio can run a few frames past the video stream.
        if frame_count > 0:
            first, last = min(first, frame_count - 1), min(last, frame_count - 1)
        # Step slightly inward from hard/dissolve boundaries to avoid transition bleed frames.
        inset = min(round(0.25 * meta.fps), max(0, (last - first) // 8))
        sample_first, sample_last = first + inset, max(first + inset, last - inset)
        for col, frame_no in enumerate((sample_first, (first + last) // 2, sample_last)):
            cap.set(cv2.CAP_PROP_POS_FRAMES, frame_no)
            ok, frame = cap.read()
            if not ok:
                raise WorkerError(422, "invalid_video", "cannot decode keyframe")
            height, width = frame.shape[:2]
            if width > 640:
                frame = cv2.resize(
                    frame, (640, max(1, round(height * 640 / width))), interpolation=cv2.INTER_AREA
                )
            if include:
                name = folder / f"{shot.shot_id}-{POSITIONS[col]}.jpg"
                if not cv2.imwrite(str(name), frame, [cv2.IMWRITE_JPEG_QUALITY, 85]):
                    raise OSError("cannot save frame")
            image = Image.fromarray(cv2.cvtColor(frame, cv2.COLOR_BGR2RGB))
            if row == 0 and col == 1:
                cover = ImageOps.fit(image, (320, 180), method=Image.Resampling.LANCZOS)
                cover.save(folder / "cover_thumb.jpg", quality=78)
            tile = ImageOps.contain(image, (cell_w, cell_h))
            x, y = col * cell_w, row * cell_h
            sheet.paste(tile, (x + (cell_w - tile.width) // 2, y + (cell_h - tile.height) // 2))
            draw.text(
                (x + 4, y + 2),
                f"#{shot.shot_id:02d}  {frame_no / meta.fps:.3f}s",
                font=font,
                fill="white",
                stroke_width=1,
                stroke_fill="black",
            )
    sheet.save(folder / "contact_sheet.jpg", quality=85)


def transcode(path: Path, meta: SourceMeta, fps: int):
    audio = ["-map", "0:a:0", "-c:a", "aac", "-ac", "1", "-b:a", "64k"] if meta.has_audio else ["-an"]
    media_command(
        [
            "ffmpeg",
            "-v",
            "error",
            "-protocol_whitelist",
            "file",
            "-threads",
            "1",
            "-i",
            str(path),
            "-map",
            "0:v:0",
            "-filter_threads",
            "1",
            "-vf",
            f"scale='min(854,iw)':-2,fps={fps}",
            "-c:v",
            "libx264",
            "-threads",
            "1",
            "-preset",
            "veryfast",
            "-crf",
            "26",
            "-pix_fmt",
            "yuv420p",
            *audio,
            "-movflags",
            "+faststart",
            str(path.parent / "analysis.mp4"),
        ],
        300,
    )


def response_chunks(
    folder: Path, meta: SourceMeta, detector: str, shots: list[Shot], options: Options, elapsed: int
) -> Iterator[bytes]:
    # Encode one shot at a time. Do not materialize the MP4, base64 and JSON
    # copies of an entire response simultaneously on the CPU node.
    header = dict(source_meta=meta.model_dump(), detector_used=detector, elapsed_ms=elapsed)
    yield json.dumps(header).encode()[:-1] + b',"shots":['
    for i, shot in enumerate(shots):
        frames = {}
        if options.include_keyframes_b64:
            for pos in POSITIONS:
                jpeg = folder / f"{shot.shot_id}-{pos}.jpg"
                frames[pos] = base64.b64encode(jpeg.read_bytes()).decode("ascii")
        yield (b"," if i else b"") + json.dumps(dict(**shot.model_dump(), keyframes_b64=frames)).encode()
    yield b'],"contact_sheet_b64":"'
    yield base64.b64encode((folder / "contact_sheet.jpg").read_bytes())
    cover_path = folder / "cover_thumb.jpg"
    if cover_path.exists():
        yield b'","cover_thumb_b64":"'
        yield base64.b64encode(cover_path.read_bytes())
    yield b'","analysis_480p_b64":"'
    if options.include_analysis_video_b64:
        with (folder / "analysis.mp4").open("rb") as f:
            while block := f.read(3 * 65536):
                yield base64.b64encode(block)
    yield b'"}'


def preprocess(source: BinaryIO, suffix: str, folder: Path, settings: Settings, options: Options):
    started = monotonic()
    check_container(suffix, source.read(12))
    source.seek(0)
    path = folder / f"source{suffix}"
    with path.open("wb") as output:
        shutil.copyfileobj(source, output, length=256 * 1024)
    meta = probe(path, settings.max_duration_sec)
    if options.detector == "histogram":
        threshold = options.histogram_threshold
        detector = HistogramDetector(threshold=threshold, min_scene_len=15)
    else:
        threshold = options.content_threshold
        detector = ContentDetector(threshold=threshold, min_scene_len=15)
    cap = cv2.VideoCapture(str(path), cv2.CAP_FFMPEG, [cv2.CAP_PROP_N_THREADS, 1])
    try:
        manager = SceneManager()
        manager.add_detector(detector)
        manager.detect_scenes(video=VideoCaptureAdapter(cap))
        cuts = [round(start.seconds * 1000) for start, _ in manager.get_scene_list()]
        shots = merge_shots(cuts, meta.duration_ms, options.merge_dissolve_ms)
        extract_frames(cap, shots, meta, folder, options.include_keyframes_b64)
    except (cv2.error, ValueError):
        raise WorkerError(422, "invalid_video", "cannot decode video") from None
    finally:
        cap.release()
    if options.include_analysis_video_b64:
        transcode(path, meta, options.max_analysis_fps)
    return response_chunks(
        folder,
        meta,
        f"{options.detector}({threshold})",
        shots,
        options,
        round((monotonic() - started) * 1000),
    )
