from typing import Literal

from pydantic import BaseModel, ConfigDict, Field, model_validator


class WorkerError(Exception):
    def __init__(self, status: int, code: str, message: str):
        super().__init__(message)
        self.status = status
        self.code = code


class Options(BaseModel):
    model_config = ConfigDict(allow_inf_nan=False, extra="forbid")
    detector: Literal["histogram", "content"] = "histogram"
    histogram_threshold: float = Field(default=0.03, ge=0, le=1)
    content_threshold: float = Field(default=27.0, ge=0, le=255)
    merge_dissolve_ms: int = Field(default=800, ge=0)
    max_analysis_fps: int = Field(default=15, ge=1, le=60)
    include_analysis_video_b64: bool = True
    include_keyframes_b64: bool = True


class SourceMeta(BaseModel):
    model_config = ConfigDict(extra="forbid", strict=True)
    duration_ms: int = Field(gt=0)
    width: int = Field(gt=0)
    height: int = Field(gt=0)
    fps: float = Field(gt=0, allow_inf_nan=False)
    has_audio: bool
    size_bytes: int = Field(gt=0)


class Shot(BaseModel):
    shot_id: int = Field(gt=0)
    start_ms: int = Field(ge=0)
    end_ms: int = Field(gt=0)
    duration_ms: int = Field(gt=0)
    transition_out_detected: str = Field(default="none", max_length=100)


class AnalyzeRequest(BaseModel):
    analysis_480p_b64: str = Field(min_length=1, repr=False)
    source_meta: SourceMeta
    shots: list[Shot] = Field(min_length=1)
    transcript: str = Field(default="", max_length=32000, repr=False)
    model: str | None = None
    fps: float = Field(default=1.0, gt=0, le=2)
    max_tokens: int = Field(default=2200, ge=1, le=8192)

    @model_validator(mode="after")
    def validate_timeline(self):
        start = 0
        for i, shot in enumerate(self.shots, 1):
            if shot.shot_id != i or shot.start_ms != start or shot.end_ms != start + shot.duration_ms:
                raise ValueError("invalid shot timeline")
            start = shot.end_ms
        if start != self.source_meta.duration_ms:
            raise ValueError("incomplete shot timeline")
        return self


class StrictModel(BaseModel):
    model_config = ConfigDict(extra="forbid", strict=True, allow_inf_nan=False)


class Blueprint(StrictModel):
    replaceable_slots: list[str]
    first_frame_prompt: str
    video_prompt: str
    video_ref_recommended: bool


class AnalyzedShot(StrictModel):
    shot_id: int
    start_ms: int
    end_ms: int
    duration_ms: int
    source_type: str
    shot_size: str
    camera_angle: str
    camera_movement: str
    transition_in: str
    transition_out: str
    subject_action: str = Field(min_length=1)
    lighting_color: str
    on_screen_text: str
    narration: str
    sfx_cue: str
    clone_blueprint: Blueprint


class Breakdown(StrictModel):
    schema_version: Literal["video_breakdown.v1"]
    source_meta: SourceMeta | None = None
    global_profile: dict[str, str | list[str]] = Field(min_length=1)
    shots: list[AnalyzedShot] = Field(min_length=1)
