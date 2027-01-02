import { useCallback, useEffect, useRef, useState } from 'react'
import type { BatchImageJob } from '@/api/batchImage'
import { imageGallerySnapshot, studioSessionGeneration } from '@/features/studio-ui/sessionCache'
import { galleryPageSize, taskPending, type GalleryFilters, type ItemContinuation, type StudioTask } from './api'
import type { workspaceAPI } from './workspaceAPI'

type HistoryAPI = Pick<ReturnType<typeof workspaceAPI>, 'tasks' | 'items' | 'refreshPending'>
type Phase = 'reading' | 'appending' | 'idle'
type Failure = 'read' | 'append'

interface GalleryHistory {
  filters: GalleryFilters
  tasks: StudioTask[]
  readonly visibleLimit: number
  continuations: ItemContinuation[]
  cursor: string | null
  pages: number
  phase: Phase
  failure: Failure | null
}

const filterSignature = (filters: GalleryFilters) => JSON.stringify([filters.status, filters.search, filters.root ?? ''])

const emptyHistory = (filters: GalleryFilters): GalleryHistory => ({
  filters, tasks: [], visibleLimit: galleryPageSize, continuations: [], cursor: null, pages: 1, phase: 'reading', failure: null,
})

const initialHistory = (filters: GalleryFilters, userId?: number): GalleryHistory => {
  const cached = imageGallerySnapshot.read(userId)
  if (cached && cached.filterKey === filterSignature(filters) && cached.tasks.length > 0) {
    return {
      filters,
      tasks: cached.tasks,
      visibleLimit: Math.max(galleryPageSize, cached.tasks.length),
      continuations: cached.continuations,
      cursor: cached.cursor,
      pages: Math.max(1, cached.pages),
      phase: 'reading',
      failure: null,
    }
  }
  return emptyHistory(filters)
}

function visibleTasks({ tasks, visibleLimit }: GalleryHistory) {
  return tasks.length > visibleLimit ? tasks.slice(0, visibleLimit) : tasks
}

function galleryPageKey(history: GalleryHistory) {
  const next = history.continuations[0]
  const boundary = next ? [next.job.id, next.cursor] : history.cursor
  if (!boundary && history.tasks.length <= history.visibleLimit) return null
  return JSON.stringify([history.visibleLimit, boundary])
}

function appendTasks(current: StudioTask[], incoming: StudioTask[]) {
  const known = new Set(current.map(task => task.id))
  const added = [...incoming].sort((a, b) => b.job.created_at - a.job.created_at).filter(task => {
    if (known.has(task.id)) return false
    known.add(task.id)
    return true
  })
  return added.length ? [...current, ...added] : current
}

function reconcileTasks(current: StudioTask[], incoming: StudioTask[]) {
  const byId = new Map(incoming.map(task => [task.id, task]))
  let newest = -Infinity
  const retained = current.flatMap(task => {
    newest = Math.max(newest, task.job.created_at)
    const latest = byId.get(task.id)
    byId.delete(task.id)
    return latest ? [latest] : []
  })
  const added = appendTasks([], [...byId.values()])
  return [...added.filter(task => task.job.created_at >= newest), ...retained, ...added.filter(task => task.job.created_at < newest)]
}

function mergeContinuations(current: ItemContinuation[], incoming: ItemContinuation[]) {
  return [...new Map([...current, ...incoming].map(item => [item.job.id, item])).values()]
}

function withoutDenied(history: GalleryHistory, denied: ReadonlySet<string>) {
  if (!denied.size) return history
  return { ...history, tasks: history.tasks.filter(task => !denied.has(task.job.id)), continuations: history.continuations.filter(item => !denied.has(item.job.id)) }
}

export function useGalleryHistory(
  api: HistoryAPI,
  signal: AbortSignal,
  filters: GalleryFilters,
  refresh: number,
  onPollError: (error: unknown) => void,
  onPollSuccess?: () => void,
  userId?: number,
) {
  const sessionRef = useRef(studioSessionGeneration())
  const [state, setState] = useState(() => initialHistory(filters, userId))
  const latest = useRef(state)
  const request = useRef<symbol | null>(null)
  const revision = useRef(0)
  const publish = useCallback((next: GalleryHistory) => {
    latest.current = next
    setState(next)
    if (userId && sessionRef.current === studioSessionGeneration() && !next.failure && next.phase === 'idle') {
      imageGallerySnapshot.write(userId, {
        filterKey: filterSignature(next.filters),
        tasks: next.tasks,
        continuations: next.continuations,
        cursor: next.cursor,
        pages: next.pages,
      })
    }
  }, [userId])

  useEffect(() => {
    const start = latest.current.filters === filters ? latest.current : emptyHistory(filters)
    const ticket = Symbol()
    const version = ++revision.current
    const currentRequest = () => request.current === ticket && !signal.aborted
    const canCommit = () => currentRequest() && revision.current === version
    request.current = ticket
    publish({ ...start, phase: 'reading', failure: null })

    // Fast scopes still paint together. On a long tail show one provisional, authorized page only.
    let timer: ReturnType<typeof setTimeout> | undefined
    let provisional = false
    const arrived: StudioTask[] = []
    const stageScope = (rows: StudioTask[]) => {
      if (start.tasks.length || provisional || !canCommit()) return
      arrived.push(...rows)
      if (timer === undefined) timer = setTimeout(() => {
        if (!canCommit() || !arrived.length) return
        provisional = true
        publish({ ...latest.current, tasks: appendTasks([], arrived).slice(0, galleryPageSize) })
      }, 250)
    }

    async function read() {
      let tasks: StudioTask[] = []
      let continuations: ItemContinuation[] = []
      let pages = 0
      const denied = new Set<string>()
      const patchLoadedTasks = () => {
        const current = withoutDenied(latest.current, denied)
        const updated = new Map(tasks.map(task => [task.id, task]))
        return { ...current, tasks: current.tasks.map(task => updated.get(task.id) ?? task) }
      }
      try {
        let cursor = ''
        do {
          const next = await api.tasks(cursor, filters, !cursor && !start.tasks.length ? stageScope : undefined)
          if (!canCommit()) return
          next.deniedBatchIds.forEach(id => denied.add(id))
          tasks = appendTasks(tasks, next.tasks)
          continuations = mergeContinuations(continuations, next.itemContinuations)
          if (next.nextCursor === cursor || next.incomplete) {
            const current = patchLoadedTasks()
            if (!start.tasks.length && tasks.length && next.nextCursor && next.nextCursor !== cursor) {
              publish({ ...current, tasks: appendTasks(current.tasks, tasks.filter(task => !denied.has(task.job.id))), continuations: continuations.filter(item => !denied.has(item.job.id)), cursor: next.nextCursor, pages: pages + 1, failure: 'append' })
            } else publish({ ...current, failure: 'read' })
            return
          }
          cursor = next.nextCursor || ''
          pages++
        } while (cursor && pages < start.pages)

        const current = withoutDenied(latest.current, denied)
        publish({ ...current, tasks: reconcileTasks(provisional ? [] : current.tasks, tasks.filter(task => !denied.has(task.job.id))), continuations: continuations.filter(item => !denied.has(item.job.id)), cursor: cursor || null, pages })
      } catch {
        if (canCommit()) publish({ ...patchLoadedTasks(), failure: 'read' })
      } finally {
        clearTimeout(timer)
        if (currentRequest()) {
          request.current = null
          publish({ ...latest.current, phase: 'idle' })
        }
      }
    }

    void read()
    return () => { clearTimeout(timer); request.current = null; revision.current++ }
  }, [api, filters, publish, refresh, signal])

  const history = state.filters === filters ? state : emptyHistory(filters)
  const pageKey = galleryPageKey(history)
  const appendPage = useCallback(async (retry: boolean) => {
    const start = latest.current
    const continuation = start.continuations[0]
    if (request.current || signal.aborted || start.filters !== filters || start.phase !== 'idle' || !pageKey || pageKey !== galleryPageKey(start)) return
    if (start.failure && !(retry && start.failure === 'append')) return

    const visibleLimit = visibleTasks(start).length + galleryPageSize
    if (!start.failure && (start.tasks.length >= visibleLimit || (!start.cursor && !continuation))) {
      publish({ ...start, visibleLimit })
      return
    }

    const ticket = Symbol()
    const version = revision.current
    const currentRequest = () => request.current === ticket && !signal.aborted
    const canCommit = () => currentRequest() && revision.current === version
    request.current = ticket
    publish({ ...start, phase: 'appending', failure: null })
    try {
      if (continuation) {
        const page = await api.items(continuation.job, continuation.cursor)
        if (!canCommit()) return
        const current = latest.current
        if (page.next?.cursor === continuation.cursor) {
          publish({ ...current, failure: 'append' })
          return
        }
        const job = current.tasks.find(task => task.job.id === continuation.job.id)?.job ?? continuation.job
        const continuations = current.continuations.flatMap(item => item.job.id === job.id ? page.next ? [{ ...page.next, job }] : [] : [item])
        publish({ ...current, tasks: appendTasks(current.tasks, page.tasks.map(task => ({ ...task, job }))), visibleLimit, continuations })
      } else if (start.cursor) {
        const page = await api.tasks(start.cursor, filters)
        if (!canCommit()) return
        const current = withoutDenied(latest.current, page.deniedBatchIds)
        if (page.nextCursor === start.cursor) {
          publish({ ...current, failure: 'append' })
          return
        }
        publish({
          ...current,
          tasks: appendTasks(current.tasks, page.tasks),
          visibleLimit,
          continuations: mergeContinuations(current.continuations, page.itemContinuations),
          cursor: page.nextCursor,
          pages: current.pages + 1,
          failure: page.incomplete ? 'append' : null,
        })
      }
    } catch {
      if (canCommit()) publish({ ...latest.current, failure: 'append' })
    } finally {
      if (currentRequest()) {
        request.current = null
        publish({ ...latest.current, phase: 'idle' })
      }
    }
  }, [api, filters, pageKey, publish, signal])
  const loadMore = useCallback(() => void appendPage(false), [appendPage])
  const retryMore = useCallback(() => void appendPage(true), [appendPage])

  const tasks = visibleTasks(history)
  const hasPending = tasks.some(taskPending)
  useEffect(() => {
    if (!hasPending) return
    const BASE_POLL_MS = 6000
    const MAX_BACKOFF_MS = 30000
    let active = true
    let inFlight = false
    let consecutiveErrors = 0
    let timer: ReturnType<typeof setTimeout> | undefined

    function scheduleNext() {
      clearTimeout(timer)
      timer = undefined
      if (!active || signal.aborted || document.visibilityState !== 'visible') return
      const delay = consecutiveErrors > 0
        ? Math.min(BASE_POLL_MS * 2 ** consecutiveErrors, MAX_BACKOFF_MS)
        : BASE_POLL_MS
      timer = setTimeout(() => void poll(), delay)
    }

    async function poll() {
      if (!active || signal.aborted || inFlight || document.visibilityState !== 'visible') return
      const scopeFilters = latest.current.filters
      const pendingTargets = visibleTasks(latest.current)
      if (!pendingTargets.some(taskPending)) return
      inFlight = true
      try {
        const updates = await api.refreshPending(pendingTargets)
        if (active && !signal.aborted && latest.current.filters === scopeFilters && latest.current.phase !== 'reading') {
          consecutiveErrors = 0
          const byId = new Map(updates.map(task => [task.id, task]))
          publish({ ...latest.current, tasks: latest.current.tasks.map(task => byId.get(task.id) ?? task) })
          onPollSuccess?.()
        }
      } catch (error) {
        if (active && !signal.aborted && latest.current.filters === scopeFilters) {
          consecutiveErrors = Math.min(consecutiveErrors + 1, 3)
          onPollError(error)
        }
      } finally {
        inFlight = false
        scheduleNext()
      }
    }

    function handleVisibility() {
      if (!active || signal.aborted) return
      if (document.visibilityState !== 'visible') {
        clearTimeout(timer)
        timer = undefined
      } else {
        consecutiveErrors = 0
        clearTimeout(timer)
        timer = undefined
        void poll()
      }
    }

    document.addEventListener('visibilitychange', handleVisibility)
    scheduleNext()
    return () => {
      active = false
      clearTimeout(timer)
      document.removeEventListener('visibilitychange', handleVisibility)
    }
  }, [api, hasPending, onPollError, onPollSuccess, publish, signal])

  const updateJob = (job: BatchImageJob) => {
    revision.current++
    publish({
      ...latest.current,
      tasks: latest.current.tasks.map(task => task.job.id === job.id ? { ...task, job } : task),
      continuations: latest.current.continuations.map(item => item.job.id === job.id ? { ...item, job } : item),
    })
  }

  return { tasks, phase: history.phase, failure: history.failure, pageKey, loadMore, retryMore, updateJob }
}
