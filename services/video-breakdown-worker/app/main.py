import asyncio
import hmac
from pathlib import Path
from tempfile import TemporaryDirectory

from fastapi import Depends, FastAPI, Request
from fastapi.responses import JSONResponse, StreamingResponse
from pydantic import ValidationError
from starlette.concurrency import run_in_threadpool
from starlette.datastructures import Headers, UploadFile

from .config import Settings
from .mlx_analyzer import Analyzer, Engine, comfy_busy
from .preprocess import preprocess
from .schemas import Options, WorkerError


async def run_in_slot(function, *args):
    # Cancelling an asyncio task cannot stop a native decoder or Metal kernel.
    # Don't release the slot (or its temporary files) while that work continues.
    task = asyncio.create_task(run_in_threadpool(function, *args))
    try:
        return await asyncio.shield(task)
    except asyncio.CancelledError:
        await asyncio.gather(task, return_exceptions=True)
        raise


class BearerAuth:
    def __init__(self, app, key: str):
        self.app = app
        self.expected = b"Bearer " + key.encode()

    async def __call__(self, scope, receive, send):
        if scope["type"] == "http" and scope["path"].startswith("/v1/"):
            headers = Headers(scope=scope).getlist("authorization")
            if len(headers) != 1 or not hmac.compare_digest(headers[0].encode("latin-1"), self.expected):
                response = JSONResponse(
                    {"error": {"code": "unauthorized", "message": "invalid token"}}, 401
                )
                return await response(scope, receive, send)
        await self.app(scope, receive, send)


def create_app(settings: Settings | None = None, engine: Engine | None = None) -> FastAPI:
    settings = settings or Settings.from_env()
    app = FastAPI(openapi_url=None, docs_url=None, redoc_url=None)
    if settings.api_key:
        app.add_middleware(BearerAuth, key=settings.api_key)
    analyzer = Analyzer(settings, engine)
    cpu = asyncio.Lock()

    @app.exception_handler(WorkerError)
    async def error_response(request: Request, exc: WorkerError):
        return JSONResponse({"error": {"code": exc.code, "message": str(exc)}}, exc.status)

    @app.get("/health")
    async def health():
        try:
            comfy = settings.mlx_enabled and await comfy_busy(settings.comfy_health_url)
        except WorkerError:
            comfy = True  # Unknown GPU occupancy is unsafe for admission.
        return dict(
            status="ok",
            role=settings.role,
            mlx_enabled=settings.mlx_enabled,
            mlx_model=settings.mlx_model,
            busy=analyzer.lock.locked() or cpu.locked(),
            queue_depth=analyzer.waiting,
            comfy_busy=comfy,
            peak_metal_gb=analyzer.peak_metal_gb,
        )

    async def workspace():
        # Request-scoped dependency keeps files alive through the last response
        # chunk and cleans them on exceptions and client disconnects, too.
        if cpu.locked():
            raise WorkerError(429, "worker_busy", "preprocessor busy")
        async with cpu:
            with TemporaryDirectory(prefix="video-preprocess-") as temp:
                yield Path(temp)

    @app.post("/v1/preprocess", max_body_size=settings.max_video_bytes + 65536)
    async def preprocess_video(request: Request, folder: Path = Depends(workspace)):
        async with request.form(max_files=1, max_fields=7, max_part_size=1024) as form:
            values = dict(form)
            upload = values.pop("file", None)
            if not isinstance(upload, UploadFile) or not upload.filename:
                raise WorkerError(422, "invalid_request", "video file required")
            if upload.size is None or upload.size > settings.max_video_bytes:
                raise WorkerError(413, "video_too_large", "video exceeds byte limit")
            try:
                options = Options.model_validate(values)
            except ValidationError:
                raise WorkerError(422, "invalid_request", "invalid preprocessing options") from None
            suffix = Path(upload.filename).suffix.lower()
            chunks = await run_in_slot(preprocess, upload.file, suffix, folder, settings, options)
        return StreamingResponse(chunks, media_type="application/json")

    @app.post("/v1/analyze/mlx", max_body_size=4 * ((settings.max_video_bytes + 2) // 3) + 1024 * 1024)
    async def analyze(request: Request):
        if not settings.mlx_enabled:
            raise WorkerError(503, "mlx_disabled", "mlx analyzer not enabled on this worker")
        async with analyzer.slot():
            return await run_in_slot(analyzer.analyze, await request.body())

    return app


app = create_app()
