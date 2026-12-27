from .schemas import Breakdown


def inline(text: str) -> str:
    return (
        " ".join(text.split())
        .replace("&", "&amp;")
        .replace("<", "&lt;")
        .replace(">", "&gt;")
        .replace("|", r"\|")
        .replace("[", r"\[")
    ) or "—"


def render(result: Breakdown) -> dict:
    meta = result.source_meta
    video = [
        "# VIDEO · 视频拆解",
        "",
        f"{meta.width}×{meta.height} · {meta.fps:g} fps · {meta.duration_ms / 1000:.3f} s"
        f" · 共 {len(result.shots)} 镜",
        "",
        "## 全片概览",
        "",
    ]
    for k, v in result.global_profile.items():
        rendered = " → ".join(inline(item) for item in v) if isinstance(v, list) else inline(v)
        video.append(f"- **{inline(k)}**：{rendered}")
    video.extend(["", "## [时间线](timeline.md)", ""])
    timeline = ["# 时间线", "", "| 镜头 | 时间（秒） | 主体与动作 | 运镜 | 转出 |", "|---|---|---|---|---|"]
    pages = {}
    for shot in result.shots:
        name = f"shot_{shot.shot_id:02d}.md"
        title = f"镜头 {shot.shot_id:02d}"
        link = f"[{title}]({name})"
        span = f"{shot.start_ms / 1000:.3f}–{shot.end_ms / 1000:.3f}"
        action = inline(shot.subject_action)
        video.append(f"- {link} · {span} · {action}")
        timeline.append(
            f"| {link} | {span} | {action} | {inline(shot.camera_movement)} "
            f"| {inline(shot.transition_out)} |"
        )
        blueprint = shot.clone_blueprint
        pages[name] = "\n".join(
            [
                f"# {title} · {span} s",
                "",
                "[全片](VIDEO.md) · [时间线](timeline.md)",
                "",
                "## 画面与声音",
                "",
                action,
                "",
                f"- 类型：{inline(shot.source_type)}",
                f"- 景别 / 机位 / 运镜：{inline(shot.shot_size)} / {inline(shot.camera_angle)} / {inline(shot.camera_movement)}",
                f"- 入镜 / 出镜：{inline(shot.transition_in)} / {inline(shot.transition_out)}",
                f"- 光色：{inline(shot.lighting_color)}",
                f"- 屏幕文字：{inline(shot.on_screen_text)}",
                f"- 旁白：{inline(shot.narration)}",
                f"- 音效：{inline(shot.sfx_cue)}",
                "",
                "## 复刻蓝图",
                "",
                f"- 可替换：{inline('、'.join(blueprint.replaceable_slots))}",
                f"- 建议视频参考：{'是' if blueprint.video_ref_recommended else '否'}",
                f"- 首帧提示词：{inline(blueprint.first_frame_prompt)}",
                f"- 视频提示词：{inline(blueprint.video_prompt)}",
                "",
            ]
        )
    return {
        "video_md": "\n".join(video) + "\n",
        "timeline_md": "\n".join(timeline) + "\n",
        "shot_markdowns": pages,
    }
