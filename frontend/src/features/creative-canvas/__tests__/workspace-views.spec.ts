import { flushPromises, shallowMount } from '@vue/test-utils'
import { defineComponent, nextTick, reactive } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import CreativeCanvasView from '@/views/user/CreativeCanvasView.vue'
import BoardTopbar from '../BoardTopbar.vue'
import StoryboardTableView from '../StoryboardTableView.vue'
import type { CreativeCanvas } from '../types'

const api = vi.hoisted(() => ({ get: vi.fn(), list: vi.fn().mockResolvedValue([]) }))
vi.mock('../api', async original => ({ ...await original<typeof import('../api')>(), creativeCanvasApi: api }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ isAuthenticated: true, user: { id: 9 } }) }))
vi.mock('@/api/digitalAsset', () => ({ digitalAssetAPI: { listCharacters: async () => [] } }))
vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => ({}), onBeforeRouteLeave: vi.fn() }))

const id = (n: number) => `a0000000-0000-4000-8000-${String(n).padStart(12, '0')}`
const route = reactive({ query: { board: id(1) } })
const focusNode = vi.fn()
const stage = defineComponent({
  name: 'BoardStage',
  template: '<div class="cc-stage-wrap" />',
  methods: { focusNode },
})
function mountWorkspace() {
  return shallowMount(CreativeCanvasView, {
    global: { stubs: {
      AppLayout: { template: '<main><slot /></main>' },
      BoardStage: stage, StoryboardTableView: false, teleport: true, RouterLink: true,
    } },
  })
}

beforeEach(() => {
  localStorage.setItem('auth_user', JSON.stringify({ id: 9 }))
  localStorage.setItem('auth_token', 'test-session')
  route.query.board = id(1)
  api.get.mockImplementation(async (boardId: string): Promise<CreativeCanvas> => ({
    id: boardId, title: '画布', revision: 1, updated_at: '', assets: {}, attempts: [],
    document: { viewport: { x: 10, y: 20, zoom: 1.2 }, edges: [],
      nodes: [{ id: id(3), kind: 'video-draft', x: 0, y: 0, title: '雨夜' }] },
  }))
})
afterEach(() => {
  localStorage.removeItem('auth_user')
  localStorage.removeItem('auth_token')
  vi.unstubAllGlobals()
  vi.clearAllMocks()
})

describe('创意画布视图', () => {
  it('初次读取不闪空态，失败后允许重试', async () => {
    api.get.mockRejectedValueOnce(new Error('读取失败'))
    const wrapper = mountWorkspace()
    expect(wrapper.getComponent(BoardTopbar).props('loading')).toBe(true)
    expect(wrapper.get('[aria-busy="true"] [role="status"]').text()).toContain('正在加载画布')
    expect(wrapper.find('board-empty-state-stub').exists()).toBe(false)
    await flushPromises()
    expect(wrapper.find('board-empty-state-stub').exists()).toBe(true)
    expect(wrapper.getComponent(BoardTopbar).props('loading')).toBe(false)
    wrapper.unmount()
  })

  it('空画布引导只在画布层显示，专注态切换不卸载舞台', async () => {
    api.get.mockResolvedValueOnce({
      id: id(1), title: '空画布', revision: 1, updated_at: '', assets: {}, attempts: [],
      document: { viewport: { x: 0, y: 0, zoom: 1 }, edges: [], nodes: [] },
    } satisfies CreativeCanvas)
    const wrapper = mountWorkspace()
    await flushPromises()
    const topbar = wrapper.getComponent(BoardTopbar)
    const canvas = wrapper.get('.cc-stage-canvas-layer').element
    expect(wrapper.find('.cc-empty-stage-guide').exists()).toBe(true)
    topbar.vm.$emit('toggleFocus')
    topbar.vm.$emit('update:viewMode', 'table')
    await nextTick()
    expect(wrapper.get('.cc-workspace').classes()).toContain('is-focus-mode')
    expect(wrapper.find('.cc-empty-stage-guide').exists()).toBe(false)
    expect(wrapper.get('.cc-stage-canvas-layer').classes()).toContain('is-stage-hidden')
    topbar.vm.$emit('update:viewMode', 'canvas')
    await nextTick()
    expect(wrapper.get('.cc-stage-canvas-layer').element).toBe(canvas)
    expect(wrapper.find('.cc-empty-stage-guide').exists()).toBe(true)
    wrapper.unmount()
  })

  it('仅首次打开创建分镜表，切换保留两层和滚动，定位回原画布，换板重新从顶部开始', async () => {
    vi.stubGlobal('requestAnimationFrame', (callback: FrameRequestCallback) => callback(0))
    const wrapper = mountWorkspace()
    await flushPromises()
    const toggle = async (mode: 'canvas' | 'table') => {
      wrapper.getComponent(BoardTopbar).vm.$emit('update:viewMode', mode)
      await nextTick()
    }
    const canvas = wrapper.get('.cc-stage-canvas-layer')
    expect(wrapper.findComponent(StoryboardTableView).exists()).toBe(false)
    await toggle('table')
    expect(canvas.attributes('inert')).toBeDefined()
    expect(canvas.attributes('aria-hidden')).toBe('true')
    const sheet = wrapper.get('.story-table')
    sheet.element.scrollTop = 280
    await sheet.get('[data-locate]').trigger('click')
    await flushPromises()
    expect(focusNode).toHaveBeenCalledWith(id(3), true)
    expect(wrapper.get('.cc-stage-canvas-layer').element).toBe(canvas.element)
    expect(canvas.attributes('inert')).toBeUndefined()
    expect(sheet.attributes('inert')).toBeDefined()
    expect(sheet.attributes('aria-hidden')).toBe('true')
    await toggle('table')
    expect(wrapper.get('.story-table').element).toBe(sheet.element)
    expect(sheet.element.scrollTop).toBe(280)
    expect(sheet.attributes('inert')).toBeUndefined()
    route.query.board = id(2)
    await flushPromises()
    expect(wrapper.get('.story-table').element.scrollTop).toBe(0)
    await toggle('canvas')
    route.query.board = id(4)
    await flushPromises()
    expect(wrapper.findComponent(StoryboardTableView).exists()).toBe(false)
    wrapper.unmount()
  })
})
