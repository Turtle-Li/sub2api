// Adapted from 88lin TaskGrid.tsx 5523a592, MIT; see UPSTREAM.md.
import React, { useLayoutEffect, useRef, useState, type MutableRefObject } from 'react'
import type { StudioTask } from '../../api'
import type { ThumbnailLoader } from '../../thumbnailLoader'
import TaskCard from './TaskCard'

interface Props {
  readonly tasks: readonly StudioTask[]
  readonly previews: ThumbnailLoader
  readonly open: (task: StudioTask) => void
  readonly edit: (task: StudioTask) => void
  readonly layoutKey?: string | number | boolean
  readonly flipRectsRef?: MutableRefObject<Map<string, DOMRect> | null>
}

function resolveColumns(width: number): number {
  if (window.matchMedia?.('(max-width: 760px)').matches) return 2
  return width > 0 ? Math.max(2, Math.floor((width + 16) / 236)) : 3
}

export default function TaskGrid({ tasks, previews, open, edit, layoutKey, flipRectsRef }: Props) {
  const grid = useRef<HTMLDivElement>(null)
  const [columns, setColumns] = useState(3)
  const flipCleanup = useRef<(() => void) | null>(null)

  useLayoutEffect(() => {
    const element = grid.current
    if (!element) return
    const measure = () => setColumns(resolveColumns(element.clientWidth))
    measure()
    const observer = typeof ResizeObserver !== 'undefined' ? new ResizeObserver(measure) : undefined
    observer?.observe(element)
    window.addEventListener('resize', measure)
    return () => { observer?.disconnect(); window.removeEventListener('resize', measure) }
  }, [])

  // Synchronously commit target columns before paint when layoutKey (e.g. rail collapse) changes.
  useLayoutEffect(() => {
    const element = grid.current
    if (!element) return
    const next = resolveColumns(element.clientWidth)
    if (next !== columns) setColumns(next)
  }, [layoutKey])

  // Run 60fps GPU FLIP glide once the target column layout is committed (zero flash, zero jitter).
  useLayoutEffect(() => {
    const snapshot = flipRectsRef?.current
    const element = grid.current
    if (!snapshot || !element) return
    const targetCols = resolveColumns(element.clientWidth)
    if (targetCols !== columns) return
    flipRectsRef.current = null
    if (window.matchMedia?.('(prefers-reduced-motion: reduce)').matches) return

    flipCleanup.current?.()
    const cards = Array.from(element.querySelectorAll<HTMLElement>('[data-task-id]'))
    const animated: HTMLElement[] = []
    for (const card of cards) {
      const id = card.getAttribute('data-task-id')
      if (!id) continue
      const prev = snapshot.get(id)
      if (!prev || prev.width <= 0 || prev.height <= 0) continue
      const next = card.getBoundingClientRect()
      if (next.width <= 0 || next.height <= 0) continue
      const dx = prev.left - next.left
      const dy = prev.top - next.top
      const sx = prev.width / next.width
      const sy = prev.height / next.height
      if (Math.abs(dx) < 0.5 && Math.abs(dy) < 0.5 && Math.abs(sx - 1) < 0.005 && Math.abs(sy - 1) < 0.005) continue
      card.style.transition = 'none'
      card.style.transformOrigin = 'top left'
      card.style.willChange = 'transform'
      card.style.transform = `translate3d(${dx}px, ${dy}px, 0) scale(${sx}, ${sy})`
      animated.push(card)
    }
    if (!animated.length) return
    void element.offsetHeight

    let timer: ReturnType<typeof setTimeout> | undefined
    const clearStyles = () => {
      if (timer !== undefined) { clearTimeout(timer); timer = undefined }
      for (const card of animated) {
        card.style.transition = ''
        card.style.transform = ''
        card.style.transformOrigin = ''
        card.style.willChange = ''
      }
      flipCleanup.current = null
    }
    const frame = requestAnimationFrame(() => {
      for (const card of animated) {
        card.style.transition = 'transform 380ms cubic-bezier(0.22, 1, 0.36, 1)'
        card.style.transform = ''
      }
      timer = setTimeout(clearStyles, 420)
    })
    flipCleanup.current = () => {
      cancelAnimationFrame(frame)
      clearStyles()
    }
    return () => { flipCleanup.current?.() }
  }, [columns, layoutKey, flipRectsRef])

  const buckets = Array.from({ length: columns }, (): StudioTask[] => [])
  tasks.forEach((task, index) => buckets[index % columns]?.push(task))

  return (
    <div ref={grid} data-task-grid-root className="studio-source-grid" role="list" style={{ gridTemplateColumns: 'repeat(' + columns + ', minmax(0, 1fr))' }}>
      {buckets.map((bucket, index) => (
        <div key={index} className="studio-gallery-column" role="presentation">
          {bucket.map(task => (
            <div key={task.id} className="task-card-wrapper" data-task-id={task.id} role="listitem">
              <TaskCard record={task} previews={previews} onOpen={() => open(task)} onEditOutputs={() => edit(task)} />
            </div>
          ))}
        </div>
      ))}
    </div>
  )
}
