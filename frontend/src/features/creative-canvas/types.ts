import type { VideoJob } from '@/features/video-studio/api'
import type { StudioOriginal } from '@/features/image-studio/workspaceAPI'
import type { CanvasAssemblySpec } from './exportApi'

export interface CanvasViewport {
  readonly x: number
  readonly y: number
  readonly zoom: number
}

export interface CanvasImageLocator {
  readonly route: number
  readonly batchId: string
  readonly itemId: string
  readonly index: number
}

export type CanvasNodeKind = 'image' | 'video' | 'video-draft' | 'note' | 'group'

export type CanvasNodeColor = 'slate' | 'teal' | 'blue' | 'violet' | 'amber' | 'rose'

export type CanvasEdgeRole = 'first_frame' | 'last_frame' | 'reference'

export interface CanvasCharacterRef {
  readonly character_id: string
  readonly handle?: string
  readonly name?: string
  readonly slots?: readonly string[]
  readonly voice_id?: string
  readonly revision?: string
}

export interface CanvasShotFields {
  readonly shot_size?: string
  readonly camera_move?: string
  readonly keyframe_prompt?: string
  readonly speaker?: string
}

export interface CanvasNodeDoc extends CanvasShotFields {
  readonly id: string
  readonly kind: CanvasNodeKind
  readonly x: number
  readonly y: number
  readonly title?: string
  readonly prompt?: string
  readonly image?: CanvasImageLocator
  readonly video_id?: string
  readonly pinned_id?: string
  readonly width?: number
  readonly height?: number
  readonly color?: CanvasNodeColor
  readonly narration?: string
  readonly voiceover_audio_id?: string
  readonly character_ref?: string
  readonly characters?: readonly CanvasCharacterRef[]
}

export interface CanvasEdgeDoc {
  readonly source: string
  readonly target: string
  readonly take_id?: string
  readonly role?: CanvasEdgeRole
}

export interface CanvasDocument {
  readonly viewport: CanvasViewport
  readonly nodes: readonly CanvasNodeDoc[]
  readonly edges: readonly CanvasEdgeDoc[]
  readonly assembly?: CanvasAssemblySpec
  readonly extensions?: { readonly assembly?: CanvasAssemblySpec }
}

export interface CanvasPreviewNode {
  readonly kind: CanvasNodeKind
  readonly x: number
  readonly y: number
}

export interface CanvasPreviewEdge {
  readonly source: number
  readonly target: number
}

export interface CanvasSummary {
  readonly id: string
  readonly title: string
  readonly revision: number
  readonly updated_at: string
  readonly node_count?: number
  readonly edge_count?: number
  readonly preview_nodes?: readonly CanvasPreviewNode[]
  readonly preview_edges?: readonly CanvasPreviewEdge[]
}

export interface CanvasAssetStatus {
  readonly available: boolean
  readonly job?: VideoJob
}

export interface CanvasAttempt {
  readonly node_id: string
  readonly request_id: string
  readonly created_at: string
  readonly unavailable?: boolean
  readonly job?: VideoJob
}

export interface CanvasResolvedMedia {
  readonly image?: CanvasImageLocator
  readonly video_id?: string
  readonly available: boolean
}

export interface CanvasResolvedInput {
  readonly image?: CanvasImageLocator
  readonly video_id?: string
  readonly available: boolean
  readonly last_frame?: CanvasResolvedMedia
  readonly references?: readonly CanvasResolvedMedia[]
}

export interface CreativeCanvas {
  readonly id: string
  readonly title: string
  readonly revision: number
  readonly updated_at: string
  readonly document: CanvasDocument
  readonly assets: Readonly<Record<string, CanvasAssetStatus>>
  readonly attempts: readonly CanvasAttempt[]
  readonly inputs?: Readonly<Record<string, CanvasResolvedInput>>
}

export interface CanvasTake {
  readonly requestId: string
  readonly createdAt: string
  readonly unavailable: boolean
  readonly job?: VideoJob
  readonly isPinned: boolean
  readonly isActive: boolean
  readonly takeNumber: number
}

export type AddToCanvasPayload =
  | {
      readonly kind: 'image'
      readonly original: StudioOriginal
      readonly title?: string
    }
  | {
      readonly kind: 'video'
      readonly videoId: string
      readonly title?: string
    }

export type CanvasDraftContinuationMode =
  | 'none'
  | 'direct-image'
  | 'inherit-input'
  | 'take-tail'
  | 'imported-video-tail'

export interface CanvasDraftHandoff {
  readonly userId: number
  readonly canvasId: string
  readonly nodeId: string
  readonly revision: number
  readonly canvasTitle: string
  readonly draftTitle: string
  readonly prompt: string
  readonly expectsSourceImage: boolean
  readonly expectsTailFrame?: boolean
  readonly continuationMode?: CanvasDraftContinuationMode
  readonly sourceSummary?: string
}
