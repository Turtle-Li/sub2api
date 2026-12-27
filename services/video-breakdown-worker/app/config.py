import os
from dataclasses import dataclass, field
from pathlib import Path
from typing import Literal

DEFAULT_MODEL = "mlx-community/Qwen3-VL-8B-Instruct-4bit"


@dataclass(frozen=True)
class Settings:
    role: Literal["preprocess_only", "full_mlx"] = "preprocess_only"
    api_key: str = field(default="", repr=False)
    max_video_bytes: int = 128 * 1024 * 1024
    max_duration_sec: int = 180
    mlx_model: str = DEFAULT_MODEL
    mlx_max_duration_sec: int = 60
    mlx_max_queue: int = 0
    comfy_health_url: str = field(default="", repr=False)

    def __post_init__(self):
        if self.role not in ("preprocess_only", "full_mlx"):
            raise ValueError("invalid WORKER_ROLE")
        if min(self.max_video_bytes, self.max_duration_sec, self.mlx_max_duration_sec) < 1:
            raise ValueError("worker limits must be positive")
        if self.mlx_max_queue < 0 or not self.mlx_model:
            raise ValueError("invalid MLX configuration")

    @property
    def mlx_enabled(self) -> bool:
        return self.role == "full_mlx"

    @classmethod
    def from_env(cls):
        path = os.getenv("WORKER_API_KEY_FILE", "").strip()
        if path:
            key = Path(path).read_text(encoding="utf-8").strip()
            if not key:
                raise ValueError("empty WORKER_API_KEY_FILE")
        else:
            key = os.getenv("WORKER_API_KEY", "").strip()
        return cls(
            role=os.getenv("WORKER_ROLE", cls.role),
            api_key=key,
            max_video_bytes=int(os.getenv("WORKER_MAX_VIDEO_BYTES", cls.max_video_bytes)),
            max_duration_sec=int(os.getenv("WORKER_MAX_DURATION_SEC", cls.max_duration_sec)),
            mlx_model=os.getenv("WORKER_MLX_MODEL", DEFAULT_MODEL).strip(),
            mlx_max_duration_sec=int(os.getenv("WORKER_MLX_MAX_DURATION_SEC", cls.mlx_max_duration_sec)),
            mlx_max_queue=int(os.getenv("WORKER_MLX_MAX_QUEUE", cls.mlx_max_queue)),
            comfy_health_url=os.getenv("WORKER_COMFY_HEALTH_URL", "").strip(),
        )
