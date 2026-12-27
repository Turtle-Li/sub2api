import React, { useEffect, useMemo, useRef, useState } from 'react'
import { digitalAssetAPI } from '@/api/digitalAsset'
import type { CharacterCardBundle } from '@/types/digitalAsset'
import { characterCoverGradient } from './handoff'
import './characterStudio.css'

interface Props {
  readonly disabled?: boolean
  readonly applying?: boolean
  readonly activeCharacter?: CharacterCardBundle | null
  readonly onSelect: (bundle: CharacterCardBundle) => void
  readonly onClear?: () => void
  readonly onManageCharacters?: () => void
}

function summarizeCapabilities(item: CharacterCardBundle): string {
  const badges: string[] = []
  if (item.reference_images?.length) badges.push(`${item.reference_images.length} 张参考图`)
  if (item.voice?.accessible && item.voice.name) badges.push(`声纹 ${item.voice.name}`)
  if (item.plate_video) badges.push('含底片视频')
  if (badges.length > 0) return badges.join(' · ')
  return item.role_title || item.appearance_prompt || '暂未上传定妆照'
}

export function CharacterMentionPicker({
  disabled = false,
  applying = false,
  activeCharacter = null,
  onSelect,
  onClear,
  onManageCharacters,
}: Props) {
  const rootRef = useRef<HTMLDivElement>(null)
  const searchRef = useRef<HTMLInputElement>(null)
  const [open, setOpen] = useState(false)
  const [loading, setLoading] = useState(false)
  const [loadedOnce, setLoadedOnce] = useState(false)
  const [error, setError] = useState('')
  const [query, setQuery] = useState('')
  const [list, setList] = useState<CharacterCardBundle[]>([])
  const [thumbs, setThumbs] = useState<Record<string, string>>({})
  const thumbURLsRef = useRef<Record<string, string>>({})

  const loadCharacters = async (force = false) => {
    if (loading || (loadedOnce && !force)) return
    setLoading(true)
    setError('')
    try {
      const items = await digitalAssetAPI.listCharacters({ limit: 60 })
      setList(items)
      setLoadedOnce(true)
      for (const item of items.slice(0, 12)) {
        const media = item.cover_media || item.reference_images?.[0]
        if (!media || thumbURLsRef.current[item.asset.id]) continue
        digitalAssetAPI
          .fetchAuthorizedBlobUrl(media.content_path)
          .then(url => {
            if (!url) return
            thumbURLsRef.current[item.asset.id] = url
            setThumbs(prev => ({ ...prev, [item.asset.id]: url }))
          })
          .catch(() => {})
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : '加载角色卡失败')
    } finally {
      setLoading(false)
    }
  }

  useEffect(() => {
    if (!open) return
    const onDocDown = (event: MouseEvent) => {
      if (rootRef.current && !rootRef.current.contains(event.target as Node)) {
        setOpen(false)
      }
    }
    const onKey = (event: KeyboardEvent) => {
      if (event.key === 'Escape') setOpen(false)
    }
    document.addEventListener('mousedown', onDocDown)
    window.addEventListener('keydown', onKey)
    return () => {
      document.removeEventListener('mousedown', onDocDown)
      window.removeEventListener('keydown', onKey)
    }
  }, [open])

  useEffect(() => {
    return () => {
      for (const url of Object.values(thumbURLsRef.current)) {
        URL.revokeObjectURL(url)
      }
    }
  }, [])

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase().replace(/^@+/, '')
    if (!q) return list
    return list.filter(item =>
      [item.asset.name, item.handle, item.role_title || '', ...(item.style_tags || [])]
        .join(' ')
        .toLowerCase()
        .includes(q)
    )
  }, [list, query])

  const handleToggle = () => {
    if (disabled) return
    const next = !open
    setOpen(next)
    if (next) {
      void loadCharacters(false)
      setTimeout(() => searchRef.current?.focus(), 0)
    }
  }

  return (
    <div ref={rootRef} className="cc-mention-wrap" data-testid="image-character-mention-picker">
      <button
        type="button"
        className="cc-mention-trigger"
        disabled={disabled}
        aria-expanded={open}
        onClick={handleToggle}
      >
        <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" aria-hidden="true">
          <circle cx="12" cy="8" r="4" />
          <path d="M5 20a7 7 0 0 1 14 0" strokeLinecap="round" />
        </svg>
        <span>@ 召唤角色</span>
      </button>

      {activeCharacter && (
        <span className="cc-mention-active-chip">
          <span>{activeCharacter.mention_token || `@${activeCharacter.handle || activeCharacter.asset.name}`}</span>
          {onClear && (
            <button type="button" aria-label="清除已选角色" onClick={onClear}>
              ×
            </button>
          )}
        </span>
      )}

      {applying && <span style={{ fontSize: 11, color: '#0d9488' }}>正在载入角色参考图…</span>}

      {open && (
        <div className="cc-mention-popover" role="dialog" aria-label="选择 IP 角色卡">
          <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
            <input
              ref={searchRef}
              type="search"
              className="cc-input"
              style={{ height: 32, padding: '4px 10px', fontSize: 12 }}
              placeholder="搜索角色名 / @短名…"
              value={query}
              onChange={e => setQuery(e.target.value)}
            />
            <button
              type="button"
              className="cc-slot-action"
              style={{ height: 30, flexShrink: 0 }}
              disabled={loading}
              onClick={() => void loadCharacters(true)}
            >
              刷新
            </button>
          </div>

          {loading && list.length === 0 ? (
            <div style={{ padding: '20px 0', textAlign: 'center', fontSize: 12, color: '#94a3b8' }}>
              正在读取角色卡…
            </div>
          ) : error ? (
            <div style={{ padding: '8px 10px', borderRadius: 10, fontSize: 12, color: '#e11d48', background: 'rgba(244,63,94,0.08)' }}>
              {error}
            </div>
          ) : filtered.length === 0 ? (
            <div style={{ padding: '16px 8px', textAlign: 'center' }}>
              <div style={{ fontSize: 12, fontWeight: 600 }}>
                {list.length === 0 ? '暂无可用 IP 角色卡' : '未找到匹配的角色卡'}
              </div>
              <div style={{ marginTop: 4, fontSize: 11, color: '#94a3b8' }}>
                前往「个人数字资产」建卡后，即可在此一键带入外观词与参考图。
              </div>
              {onManageCharacters && (
                <button
                  type="button"
                  className="cc-primary-btn"
                  style={{ height: 28, marginTop: 10, fontSize: 11.5 }}
                  onClick={() => {
                    setOpen(false)
                    onManageCharacters()
                  }}
                >
                  去管理角色卡 →
                </button>
              )}
            </div>
          ) : (
            <div className="cc-mention-list" role="listbox" aria-label="可用角色卡">
              {filtered.map(item => {
                const thumb = thumbs[item.asset.id]
                return (
                  <button
                    key={item.asset.id}
                    type="button"
                    role="option"
                    className="cc-mention-item"
                    onClick={() => {
                      setOpen(false)
                      onSelect(item)
                    }}
                  >
                    <span
                      className="cc-mention-avatar"
                      style={!thumb ? { background: characterCoverGradient(item.asset.id + item.asset.name) } : undefined}
                    >
                      {thumb ? (
                        <img src={thumb} alt={item.asset.name} />
                      ) : (
                        <span>{Array.from(item.asset.name || 'IP').slice(0, 2).join('')}</span>
                      )}
                    </span>
                    <span className="cc-mention-meta">
                      <span className="cc-mention-name">
                        <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                          {item.asset.name}
                        </span>
                        <span className="cc-mention-handle">{item.mention_token || `@${item.handle}`}</span>
                      </span>
                      <span className="cc-mention-sub">{summarizeCapabilities(item)}</span>
                    </span>
                  </button>
                )
              })}
            </div>
          )}

          <div
            style={{
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'space-between',
              borderTop: '1px solid rgba(148,163,184,0.2)',
              paddingTop: 8,
              fontSize: 11,
              color: '#94a3b8',
            }}
          >
            <span>点击自动注入外观词与参考图</span>
            {onManageCharacters && (
              <button
                type="button"
                style={{ border: 0, background: 'transparent', color: '#0d9488', fontWeight: 650, cursor: 'pointer' }}
                onClick={() => {
                  setOpen(false)
                  onManageCharacters()
                }}
              >
                角色库 →
              </button>
            )}
          </div>
        </div>
      )}
    </div>
  )
}
