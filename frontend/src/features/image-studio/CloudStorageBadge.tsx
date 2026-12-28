import React, { useCallback, useEffect, useRef, useState } from 'react'
import { studioSessionGeneration } from '@/features/studio-ui/sessionCache'
import {
  readCachedCloudUsage,
  writeCachedCloudUsage,
  formatStorageBytes,
  formatStorageQuotaMB,
  mediaCloudAPI,
  mediaCloudUsagePercent,
  type UserMediaCloudUsage,
} from '@/api/mediaCloud'

export interface CloudStorageBadgeProps {
  userId?: number
  refreshKey?: number
  onOpenMembership?: () => void
}

export function CloudStorageBadge(props: CloudStorageBadgeProps) {
  return <SessionBadge key={props.userId} {...props} />
}

function SessionBadge({ userId, refreshKey, onOpenMembership }: CloudStorageBadgeProps) {
  const wrapRef = useRef<HTMLDivElement | null>(null)
  const seqRef = useRef(0)
  const prevRefreshRef = useRef(refreshKey)
  const [usage, setUsage] = useState<UserMediaCloudUsage | null>(() => readCachedCloudUsage(userId))
  const [loading, setLoading] = useState(true)
  const [open, setOpen] = useState(false)

  const load = useCallback(async () => {
    const token = ++seqRef.current
    const session = studioSessionGeneration()
    setLoading(true)
    try {
      const data = await mediaCloudAPI.usage(userId)
      if (token === seqRef.current && session === studioSessionGeneration()) {
        writeCachedCloudUsage(userId, data)
        setUsage(data)
      }
    } catch {
      if (token === seqRef.current && session === studioSessionGeneration()) {
        writeCachedCloudUsage(userId, null)
        setUsage(null)
        setOpen(false)
      }
    } finally {
      if (token === seqRef.current) {
        setLoading(false)
      }
    }
  }, [userId])

  useEffect(() => {
    prevRefreshRef.current = refreshKey
    void load()
    return () => {
      seqRef.current += 1
    }
  }, [load])

  useEffect(() => {
    if (refreshKey !== undefined && refreshKey !== prevRefreshRef.current) {
      prevRefreshRef.current = refreshKey
      void load()
    }
  }, [refreshKey, load])

  useEffect(() => {
    if (!open) return
    const handlePointerDown = (event: MouseEvent) => {
      if (wrapRef.current && !wrapRef.current.contains(event.target as Node)) {
        setOpen(false)
      }
    }
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') setOpen(false)
    }
    document.addEventListener('mousedown', handlePointerDown)
    document.addEventListener('keydown', handleKeyDown)
    return () => {
      document.removeEventListener('mousedown', handlePointerDown)
      document.removeEventListener('keydown', handleKeyDown)
    }
  }, [open])

  if (!usage) return loading ? <span className="wb-skel wb-skel-pill" aria-hidden="true" /> : null

  const usedLabel = formatStorageBytes(usage.used_bytes)
  const quotaLabel = formatStorageQuotaMB(usage.quota_mb)
  const percent = mediaCloudUsagePercent(usage)
  const levelClass = percent >= 95 ? ' is-high' : percent >= 80 ? ' is-warn' : ''

  return (
    <div ref={wrapRef} className="studio-cloud-wrap">
      <button
        type="button"
        className={`studio-cloud-pill${levelClass}`}
        aria-expanded={open}
        aria-haspopup="dialog"
        title={`个人云盘已用 ${usedLabel} / ${quotaLabel}（最长保留 ${usage.retention_days} 天）`}
        onClick={() => {
          const next = !open
          setOpen(next)
          if (next && !loading) void load()
        }}
      >
        <svg className="studio-cloud-icon" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
          <path d="M17.5 19H9a7 7 0 1 1 6.71-9h1.79a4.5 4.5 0 1 1 0 9Z" />
        </svg>
        <span className="studio-cloud-text">{usedLabel} / {quotaLabel}</span>
        <span className="studio-cloud-meter" aria-hidden="true"><i style={{ width: `${percent}%` }} /></span>
      </button>

      {open && (
        <div className="studio-cloud-popover" role="dialog" aria-label="个人云盘空间详情">
          <div className="studio-cloud-pop-head">
            <strong>个人云盘</strong>
            <span className="studio-cloud-pop-badge">保留 {usage.retention_days} 天</span>
          </div>
          <div className="studio-cloud-bar" role="progressbar" aria-valuenow={percent} aria-valuemin={0} aria-valuemax={100} aria-label="个人云盘使用率">
            <span className={levelClass.trim()} style={{ width: `${percent}%` }} />
          </div>
          <div className="studio-cloud-summary">
            <span>已用 <strong>{usedLabel}</strong> / {quotaLabel}</span>
            <span>{percent}%</span>
          </div>
          <dl className="studio-cloud-breakdown">
            <div>
              <dt>图片作品</dt>
              <dd>{usage.image_count} 组 · {formatStorageBytes(usage.image_bytes)}</dd>
            </div>
            <div>
              <dt>视频成片</dt>
              <dd>{usage.video_count} 条 · {formatStorageBytes(usage.video_bytes)}</dd>
            </div>
          </dl>
          <p className="studio-cloud-note">超过保留天数或达到容量上限后，系统将自动从最早的作品开始清理，不会阻断新作品生成。</p>
          <div className="studio-cloud-pop-foot">
            {onOpenMembership ? (
              <button
                type="button"
                className="studio-cloud-upgrade"
                onClick={() => {
                  setOpen(false)
                  onOpenMembership()
                }}
              >
                升级会员扩容 →
              </button>
            ) : (
              <a href="/membership" className="studio-cloud-upgrade">升级会员扩容 →</a>
            )}
            <button type="button" className="studio-cloud-refresh" disabled={loading} onClick={() => void load()}>
              {loading ? '刷新中…' : '刷新'}
            </button>
          </div>
        </div>
      )}
    </div>
  )
}
