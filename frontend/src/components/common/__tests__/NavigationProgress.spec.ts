import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import { _resetNavigationLoadingInstance, useNavigationLoadingState } from '@/composables/useNavigationLoading'
import NavigationProgress from '../NavigationProgress.vue'

const mountProgress = () => mount(NavigationProgress, { attachTo: document.body, global: { stubs: { transition: true } } })

enableAutoUnmount(afterEach)

describe('NavigationProgress', () => {
  beforeEach(() => { vi.useFakeTimers() })
  afterEach(() => {
    _resetNavigationLoadingInstance()
    vi.useRealTimers()
  })

  it('keeps its loading semantics and animation while hidden initially', () => {
    const wrapper = mountProgress()
    const bar = wrapper.get('[role="progressbar"]')
    expect(bar.isVisible()).toBe(false)
    expect(bar.attributes('aria-label')).toBe('Loading')
    expect(bar.attributes('aria-valuemin')).toBe('0')
    expect(bar.attributes('aria-valuemax')).toBe('100')
    expect(bar.find('.navigation-progress-bar').exists()).toBe(true)
  })

  it('shows only after 120ms total and hides on completion', async () => {
    const navigation = useNavigationLoadingState()
    navigation.startNavigation()
    const bar = mountProgress().get('.navigation-progress')
    await vi.advanceTimersByTimeAsync(119)
    expect(bar.isVisible()).toBe(false)
    await vi.advanceTimersByTimeAsync(1)
    await nextTick()
    expect(navigation.isLoading.value).toBe(true)
    expect(bar.isVisible()).toBe(true)
    navigation.endNavigation()
    await nextTick()
    expect(bar.isVisible()).toBe(false)
  })

  it('does not flash for fast or cancelled navigations', async () => {
    const navigation = useNavigationLoadingState()
    const bar = mountProgress().get('.navigation-progress')
    navigation.startNavigation()
    await vi.advanceTimersByTimeAsync(80)
    navigation.cancelNavigation()
    navigation.startNavigation()
    await vi.advanceTimersByTimeAsync(80)
    expect(bar.isVisible()).toBe(false)
    navigation.endNavigation()
    await vi.advanceTimersByTimeAsync(120)
    expect(bar.isVisible()).toBe(false)
  })
})
