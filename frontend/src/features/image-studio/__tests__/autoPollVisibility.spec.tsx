import React from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { act } from 'react'
import { createRoot } from 'react-dom/client'
import type { GalleryFilters, StudioTask } from '../api'
import { useGalleryHistory } from '../useGalleryHistory'

function makeTask(id: string, status: string, itemStatus: string): StudioTask {
  return {
    id: `${id}/image-1`,
    job: {
      id,
      object: 'batch_image.job',
      task_name: 'test',
      status,
      model: 'gpt-image-2.6-sunburst',
      image_size: '1K',
      provider: 'openai_images',
      item_count: 1,
      success_count: status === 'completed' ? 1 : 0,
      fail_count: 0,
      estimated_cost: 0.1,
      hold_amount: 0.1,
      actual_cost: null,
      created_at: 1000,
      submitted_at: 1000,
      settled_at: null,
    },
    item: {
      custom_id: 'image-1',
      status: itemStatus,
      prompt_preview: 'sunset beach',
      mime_type: status === 'completed' ? 'image/png' : null,
      file_extension: status === 'completed' ? 'png' : null,
      image_count: status === 'completed' ? 1 : 0,
    },
  }
}

describe('useGalleryHistory auto-polling resilience and visibility handling', () => {
  let cleanup: (() => void) | undefined

  afterEach(() => {
    cleanup?.()
    cleanup = undefined
    Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'visible' })
    vi.useRealTimers()
  })

  it('pauses polling while hidden, refreshes immediately on visible, backs off on error, and clears error on recovery', async () => {
    vi.useFakeTimers()
    const pendingTask = makeTask('batch-1', 'running', 'running')
    const completedTask = makeTask('batch-1', 'completed', 'succeeded')
    const refreshPending = vi.fn()
      .mockRejectedValueOnce(new Error('network blip'))
      .mockResolvedValueOnce([pendingTask])
      .mockResolvedValueOnce([completedTask])
    const api = {
      tasks: vi.fn(async () => ({ tasks: [pendingTask], itemContinuations: [], nextCursor: null, incomplete: false, deniedBatchIds: new Set<string>() })),
      items: vi.fn(),
      refreshPending,
    }
    const onPollError = vi.fn()
    const onPollSuccess = vi.fn()
    const filters: GalleryFilters = { status: 'current', search: '' }
    const controller = new AbortController()
    let latestStatuses: string[] = []

    function Harness() {
      const history = useGalleryHistory(api, controller.signal, filters, 0, onPollError, onPollSuccess)
      latestStatuses = history.tasks.map(t => t.job.status)
      return null
    }

    const host = document.createElement('div')
    document.body.append(host)
    const root = createRoot(host)
    cleanup = () => {
      controller.abort()
      act(() => root.unmount())
      host.remove()
    }

    await act(async () => { root.render(<Harness />) })
    expect(latestStatuses).toEqual(['running'])

    // First poll at 6s hits transient error -> triggers backoff (12s) rather than hammering every 6s
    await act(async () => { await vi.advanceTimersByTimeAsync(6000) })
    expect(refreshPending).toHaveBeenCalledTimes(1)
    expect(onPollError).toHaveBeenCalledTimes(1)

    await act(async () => { await vi.advanceTimersByTimeAsync(6000) })
    expect(refreshPending).toHaveBeenCalledTimes(1)

    // Backoff expires at 12s -> succeeds and invokes onPollSuccess to clear transient error
    await act(async () => { await vi.advanceTimersByTimeAsync(6000) })
    expect(refreshPending).toHaveBeenCalledTimes(2)
    expect(onPollSuccess).toHaveBeenCalledTimes(1)

    // Hiding the page pauses polling indefinitely
    Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'hidden' })
    document.dispatchEvent(new Event('visibilitychange'))
    await act(async () => { await vi.advanceTimersByTimeAsync(30_000) })
    expect(refreshPending).toHaveBeenCalledTimes(2)

    // Returning to foreground immediately refreshes and settles to completed
    Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'visible' })
    await act(async () => {
      document.dispatchEvent(new Event('visibilitychange'))
      await Promise.resolve()
    })
    expect(refreshPending).toHaveBeenCalledTimes(3)
    expect(latestStatuses).toEqual(['completed'])
    expect(onPollSuccess).toHaveBeenCalledTimes(2)
  })
})
