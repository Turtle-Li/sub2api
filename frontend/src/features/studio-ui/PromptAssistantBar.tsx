import React, { useEffect, useRef, useState } from 'react'
import {
  dataOrBlobUrlToImageFile,
  describeImageToPrompt,
  extractStudioPromptError,
  formatPromptCost,
  getStudioPromptCapabilities,
  IMAGE_STYLE_HINTS,
  optimizeStudioPrompt,
  type StudioPromptCapabilities,
  type StudioPromptOptimizeMode,
} from '@/api/studioPrompt'
import './promptAssistant.css'

interface Props {
  readonly prompt: string
  readonly onApplyPrompt: (next: string) => void
  readonly referenceImageSrc?: string
  readonly disabled?: boolean
}

const MODES: readonly { id: StudioPromptOptimizeMode; label: string }[] = [
  { id: 'enhance', label: '细节扩写' },
  { id: 'style', label: '风格强化' },
  { id: 'translate_en', label: '转专业英文' },
  { id: 'concise', label: '精简提炼' },
]

export function PromptAssistantBar({ prompt, onApplyPrompt, referenceImageSrc, disabled }: Props) {
  const [caps, setCaps] = useState<StudioPromptCapabilities | null>(null)
  const [panelOpen, setPanelOpen] = useState(false)
  const [mode, setMode] = useState<StudioPromptOptimizeMode>('enhance')
  const [styleHint, setStyleHint] = useState('')
  const [busy, setBusy] = useState<'optimize' | 'describe' | null>(null)
  const [undoPrompt, setUndoPrompt] = useState<string | null>(null)
  const [statusText, setStatusText] = useState('')
  const [tags, setTags] = useState<readonly string[]>([])
  const [errorText, setErrorText] = useState('')
  const abortRef = useRef<AbortController | null>(null)

  useEffect(() => {
    const ctrl = new AbortController()
    void getStudioPromptCapabilities(false, ctrl.signal)
      .then(data => { if (!ctrl.signal.aborted) setCaps(data) })
      .catch(() => { /* keep silent until user clicks */ })
    return () => {
      ctrl.abort()
      abortRef.current?.abort()
    }
  }, [])

  if (caps && !caps.enabled) return null

  const runOptimize = async () => {
    const clean = prompt.trim()
    if (!clean || busy || disabled) return
    abortRef.current?.abort()
    const ctrl = new AbortController()
    abortRef.current = ctrl
    setBusy('optimize')
    setErrorText('')
    setTags([])
    try {
      const res = await optimizeStudioPrompt(
        {
          target: 'image',
          mode,
          prompt: clean,
          style_hint: styleHint || undefined,
          language: mode === 'translate_en' ? 'en' : 'zh',
        },
        ctrl.signal,
      )
      if (ctrl.signal.aborted) return
      setUndoPrompt(prompt)
      onApplyPrompt(res.prompt)
      const costLabel = formatPromptCost(res.cost, res.currency)
      setStatusText(`已由 ${res.model} 润色${costLabel ? ` · 消耗 ${costLabel}` : ''}`)
      setPanelOpen(false)
    } catch (err) {
      if (!ctrl.signal.aborted) {
        setErrorText(extractStudioPromptError(err, '提示词润色失败，请稍后重试'))
      }
    } finally {
      if (!ctrl.signal.aborted) setBusy(null)
    }
  }

  const runDescribeFile = async (file: File) => {
    if (busy || disabled) return
    const maxBytes = caps?.max_image_bytes ?? 8 * 1024 * 1024
    if (file.size > maxBytes) {
      setErrorText(`图片超过 ${(maxBytes / (1024 * 1024)).toFixed(0)} MB 限制，请压缩后再试。`)
      return
    }
    abortRef.current?.abort()
    const ctrl = new AbortController()
    abortRef.current = ctrl
    setBusy('describe')
    setErrorText('')
    setTags([])
    try {
      const res = await describeImageToPrompt(file, { target: 'image', detail: 'detailed', language: 'zh' }, ctrl.signal)
      if (ctrl.signal.aborted) return
      setUndoPrompt(prompt)
      onApplyPrompt(res.prompt)
      setTags(res.tags ?? [])
      const costLabel = formatPromptCost(res.cost, res.currency)
      setStatusText(`识图反推完成（${res.model}）${costLabel ? ` · 消耗 ${costLabel}` : ''}`)
      setPanelOpen(false)
    } catch (err) {
      if (!ctrl.signal.aborted) {
        setErrorText(extractStudioPromptError(err, '识图反推失败，请更换图片或稍后重试'))
      }
    } finally {
      if (!ctrl.signal.aborted) setBusy(null)
    }
  }

  const describeCurrentRef = async () => {
    if (!referenceImageSrc || busy || disabled) return
    try {
      const file = await dataOrBlobUrlToImageFile(referenceImageSrc, 'studio-ref.png')
      await runDescribeFile(file)
    } catch {
      setErrorText('无法读取当前参考图，请重新选择本地图片反推。')
    }
  }

  const restoreUndo = () => {
    if (undoPrompt === null) return
    onApplyPrompt(undoPrompt)
    setUndoPrompt(null)
    setStatusText('')
    setTags([])
  }

  const openDescribePicker = () => {
    if (disabled || busy !== null || typeof document === 'undefined') return
    const input = document.createElement('input')
    input.type = 'file'
    input.accept = 'image/png,image/jpeg,image/webp'
    input.onchange = () => {
      const f = input.files?.[0]
      if (f) void runDescribeFile(f)
    }
    input.click()
  }

  return (
    <div className="sp-wrap">
      <div className="sp-bar">
        <button
          type="button"
          className={`sp-btn${panelOpen ? ' is-active' : ''}`}
          disabled={disabled || busy !== null}
          title="使用内部轻量模型润色画面描述（消耗极微永久余额）"
          onClick={() => { setPanelOpen(v => !v); setErrorText('') }}
        >
          <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <path d="M12 3l1.9 5.3L19.2 10.2l-5.3 1.9L12 17.4l-1.9-5.3-5.3-1.9 5.3-1.9L12 3z" />
          </svg>
          <span>{busy === 'optimize' ? '润色中…' : 'AI 润色'}</span>
        </button>

        <button
          type="button"
          className="sp-btn"
          disabled={disabled || busy !== null}
          title="上传参考图自动反推可复刻的提示词（消耗极微永久余额）"
          aria-label="上传图片反推提示词"
          onClick={openDescribePicker}
        >
          <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <rect x="3" y="4" width="18" height="16" rx="2.5" />
            <circle cx="9" cy="10" r="1.5" />
            <path d="m21 15-4.5-4.5L7 20" />
          </svg>
          <span>{busy === 'describe' ? '识图中…' : '识图反推'}</span>
        </button>

        {referenceImageSrc && (
          <button
            type="button"
            className="sp-btn"
            disabled={disabled || busy !== null}
            onClick={() => void describeCurrentRef()}
          >
            反推当前参考图
          </button>
        )}
      </div>

      {panelOpen && (
        <div className="sp-panel" role="region" aria-label="AI 提示词润色设置">
          <div className="sp-panel-head">
            <strong>润色方向</strong>
            <span className="sp-meta">仅永久余额 · 轻量模型</span>
          </div>
          <div className="sp-chip-row">
            {MODES.map(m => (
              <button
                key={m.id}
                type="button"
                className={`sp-chip${mode === m.id ? ' is-selected' : ''}`}
                disabled={busy !== null}
                onClick={() => setMode(m.id)}
              >
                {m.label}
              </button>
            ))}
          </div>
          <div className="sp-chip-row">
            {IMAGE_STYLE_HINTS.map(hint => (
              <button
                key={hint}
                type="button"
                className={`sp-chip${styleHint === hint ? ' is-selected' : ''}`}
                disabled={busy !== null}
                onClick={() => setStyleHint(prev => (prev === hint ? '' : hint))}
              >
                {hint}
              </button>
            ))}
          </div>
          <div className="sp-panel-foot">
            <span className="sp-meta">{prompt.trim() ? '将基于当前描述生成专业版本，支持一键撤销' : '请先输入简短想法'}</span>
            <button
              type="button"
              className="sp-run-btn"
              disabled={!prompt.trim() || busy !== null}
              onClick={() => void runOptimize()}
            >
              {busy === 'optimize' ? '润色中…' : '立即润色'}
            </button>
          </div>
        </div>
      )}

      {errorText && (
        <div className="sp-feedback is-error" role="alert">{errorText}</div>
      )}

      {!errorText && statusText && (
        <div className="sp-feedback" role="status">
          <span>{statusText}</span>
          {undoPrompt !== null && (
            <button type="button" className="sp-undo-btn" onClick={restoreUndo}>撤销还原</button>
          )}
          {tags.length > 0 && (
            <div className="sp-tags">
              {tags.map(tag => <span key={tag} className="sp-tag">{tag}</span>)}
            </div>
          )}
        </div>
      )}
    </div>
  )
}
