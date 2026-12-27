#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
if [ "$(uname -sm)" != "Darwin arm64" ]; then
    echo 'full_mlx requires native Apple Silicon macOS.' >&2
    exit 1
fi

# Use an existing approved cache. If it lives on an external volume, mount it
# first; this launcher never downloads model weights or creates a new cache.
export HF_HOME="${HF_HOME:-$HOME/.cache/huggingface}"
export HF_HUB_OFFLINE=1 WORKER_ROLE=full_mlx PYTHONDONTWRITEBYTECODE=1
export WORKER_MLX_MAX_QUEUE="${WORKER_MLX_MAX_QUEUE:-0}"
# Set WORKER_COMFY_HEALTH_URL to the trusted gateway reporting busy,
# in_flight or queue_depth. Leave unset only on a dedicated node.
if [ ! -d "$HF_HOME" ]; then
    echo 'Check HF_HOME and the model volume before starting.' >&2
    exit 1
fi
python="${VIRTUAL_ENV:-.venv}/bin/python"
for tool in ffmpeg ffprobe "$python"; do
    command -v "$tool" >/dev/null || { echo "Missing $tool" >&2; exit 1; }
done
if [ -z "${WORKER_API_KEY_FILE:-}" ] && [ -z "${WORKER_API_KEY:-}" ]; then
    echo 'Provide WORKER_API_KEY_FILE or WORKER_API_KEY before starting.' >&2
    exit 1
fi
exec "$python" -m uvicorn app.main:app --workers 1 --no-access-log \
    --host "${WORKER_HOST:-127.0.0.1}" --port "${WORKER_PORT:-8000}"
