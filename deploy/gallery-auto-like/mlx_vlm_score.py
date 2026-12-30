#!/usr/bin/env python3
"""One-shot local MLX VLM aesthetic scorer subprocess for Apple Silicon (Mac Mini).

Runs in a fresh process per evaluation and exits immediately afterwards so idle
memory usage stays at 0 MB and never competes with ComfyUI upscale or Qwen3Guard.
"""

from __future__ import annotations

import argparse
import os
import sys
import tempfile
from pathlib import Path


def _prepare_image(src_path: str, tmp_dir: str, index: int, max_side: int) -> str:
    from PIL import Image

    with Image.open(src_path) as img:
        rgb = img.convert("RGB")
        w, h = rgb.size
        longest = max(w, h)
        if longest > max_side > 0:
            scale = max_side / float(longest)
            rgb = rgb.resize((max(1, int(round(w * scale))), max(1, int(round(h * scale)))), Image.LANCZOS)
        out_path = os.path.join(tmp_dir, f"img_{index}.jpg")
        rgb.save(out_path, format="JPEG", quality=88)
        return out_path


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="One-shot local mlx-vlm image scorer")
    parser.add_argument("--model", required=True, help="Local path or HF repo id")
    parser.add_argument("--hf-home", default="", help="HF cache root directory")
    parser.add_argument("--hf-endpoint", default="", help="Optional HF mirror endpoint")
    parser.add_argument("--offline", action="store_true", help="Force HF_HUB_OFFLINE=1")
    parser.add_argument("--system-prompt-file", required=True)
    parser.add_argument("--user-text-file", required=True)
    parser.add_argument("--image", action="append", required=True, help="Image file path(s)")
    parser.add_argument("--max-tokens", type=int, default=260)
    parser.add_argument("--max-side", type=int, default=768)
    args = parser.parse_args(argv)

    if args.hf_home:
        os.environ["HF_HOME"] = args.hf_home
    if args.hf_endpoint:
        os.environ["HF_ENDPOINT"] = args.hf_endpoint
    if args.offline:
        os.environ["HF_HUB_OFFLINE"] = "1"
        os.environ["TRANSFORMERS_OFFLINE"] = "1"

    system_prompt = Path(args.system_prompt_file).read_text(encoding="utf-8").strip()
    user_text = Path(args.user_text_file).read_text(encoding="utf-8").strip()

    from mlx_vlm import generate, load
    from mlx_vlm.prompt_utils import apply_chat_template
    from mlx_vlm.utils import load_config

    model, processor = load(args.model)
    config = load_config(args.model)

    with tempfile.TemporaryDirectory(prefix="mlx_vlm_in_") as tmp_dir:
        prepared = [
            _prepare_image(img_path, tmp_dir, idx, args.max_side)
            for idx, img_path in enumerate(args.image)
        ]
        messages = [
            {"role": "system", "content": system_prompt},
            {"role": "user", "content": user_text},
        ]
        formatted = apply_chat_template(
            processor,
            config,
            messages,
            num_images=len(prepared),
        )
        result = generate(
            model,
            processor,
            formatted,
            prepared,
            max_tokens=max(64, int(args.max_tokens)),
            temp=0.25,
            verbose=False,
        )
        text = result.text if hasattr(result, "text") else str(result)
        sys.stdout.write(text.strip() + "\n")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
