import { apiClient } from '../client'

export type SupportGapType = 'unanswered_gap' | 'low_confidence' | 'thumbs_down' | 'manual'
export type SupportGapStatus = 'pending' | 'approved' | 'resolved' | 'ignored'

export interface SupportKBGapCitation {
  title: string
  section?: string
  url: string
}

export interface SupportKBGapItem {
  id: number
  kb_id: string
  gap_type: SupportGapType
  status: SupportGapStatus
  normalized_hash: string
  user_query: string
  assistant_reply: string
  feedback_reason: string
  retrieval_source: string
  top_score: number
  citations: SupportKBGapCitation[]
  hit_count: number
  suggested_doc_path: string
  suggested_patch: string
  admin_note: string
  reviewed_by?: number
  reviewed_at?: string
  created_at: string
  updated_at: string
}

export interface SupportKBGapCounts {
  pending: number
  approved: number
  resolved: number
  ignored: number
  total: number
}

export interface SupportKBGapListResponse {
  items: SupportKBGapItem[]
  total: number
  page: number
  page_size: number
  counts: SupportKBGapCounts
}

export interface SupportKBGapListParams {
  kb_id?: string
  status?: string
  gap_type?: string
  search?: string
  page?: number
  page_size?: number
}

export interface SupportKBGapReviewPayload {
  status?: SupportGapStatus
  suggested_doc_path?: string
  suggested_patch?: string
  admin_note?: string
}

export interface SupportKBGapCreatePayload {
  kb_id?: string
  gap_type?: SupportGapType
  user_query: string
  feedback_reason?: string
  assistant_reply?: string
}

export const adminSupportKBGapsAPI = {
  async list(params: SupportKBGapListParams = {}): Promise<SupportKBGapListResponse> {
    const { data } = await apiClient.get<SupportKBGapListResponse>('/admin/support-kb/gaps', { params })
    return data
  },

  async create(payload: SupportKBGapCreatePayload): Promise<{ item: SupportKBGapItem; created: boolean }> {
    const { data } = await apiClient.post<{ item: SupportKBGapItem; created: boolean }>('/admin/support-kb/gaps', payload)
    return data
  },

  async review(id: number, payload: SupportKBGapReviewPayload): Promise<SupportKBGapItem> {
    const { data } = await apiClient.patch<SupportKBGapItem>(`/admin/support-kb/gaps/${id}`, payload)
    return data
  },

  async remove(id: number): Promise<void> {
    await apiClient.delete(`/admin/support-kb/gaps/${id}`)
  },
}
