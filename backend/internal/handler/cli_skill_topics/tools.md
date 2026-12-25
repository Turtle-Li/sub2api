# 免费媒体工具箱（CLI 2.2.11 起）

先登录，再查 `ttapi tools quota --json`。`enabled` 和 `available` 均为 true 时可请求。只上传有权处理的本地素材；文件会传到服务端处理。没有报价或付费回退，不消耗余额、积分或团队钱包。

面板、CLI 和 API Key 按用户共享次数。默认图片工具合计 20 次/日、语音转写 10 次/日，每分钟共 6 次；北京时间 00:00 重置。实际以 `image`、`stt` 下的 `remaining`、`limit`、`max_bytes` 和顶层 `reset_at` 为准。排队满或限流时暂停，不要循环重试。传输失败或服务端 5xx 会退还日次数，分钟限制不退。

```sh
ttapi tools quota --json
ttapi tools remove-bg --image photo.jpg --out cutout.png --json
ttapi tools inpaint --image photo.png --mask mask.png --out repaired.png --json
ttapi tools face-restore --image portrait.webp --weight 0.75 --out restored.png --json
ttapi tools transcribe --file speech.m4a --engine whisper --lang zh --words=true --srt speech.srt --out speech.txt --json
ttapi tools transcribe --file clip.mp4 --engine sensevoice --lang auto --json
```

图片与蒙版支持 PNG/JPEG/WebP，默认每个文件不超过 16 MiB。修复权重 0–1。图片用 `--out` 写 PNG；`--json` 输出模型、耗时和剩余次数，不包含图片本体。转写支持 MP3/WAV/M4A/MP4/OGG/FLAC/WEBM，默认不超过 25 MiB。默认 `whisper`、自动识别语言；可指定 `zh`、`en`、`ja` 等。`--words=true` 请求逐词时间；`--out` 写纯文本，`--srt` 写字幕，使用不同的输出路径。

## OpenAI 兼容转写

用 API Key（不是 CLI 登录令牌）向站点的 `POST /v1/audio/transcriptions` 发送 multipart 表单。不要在对话、日志或脚本中写入真实密钥。

```sh
curl -sS --fail-with-body "$TTAPI_BASE_URL/v1/audio/transcriptions" \
  -H "Authorization: Bearer $TTAPI_API_KEY" \
  -F file=@speech.wav -F model=whisper-turbo-free -F language=zh -F response_format=srt
```

`model` 省略时用 `whisper-turbo-free`，也支持 `sensevoice-free`，其他名称返回 400。`response_format` 支持 `json`（默认，仅 `text`）、`text`、`srt` 和 `verbose_json`（含时长和分段）。
