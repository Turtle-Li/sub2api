import { apiClient } from './client'
import type { CreateOrderResult, PaymentOrder } from '@/types/payment'
import type {
  Team,
  TeamAdminAllowedGroupInput,
  TeamAdminSubscriptionGrantRequest,
  TeamAdminSubscriptionRevokeRequest,
  TeamAdminSubscriptionRevokeResponse,
  TeamAdminWalletAdjustRequest,
  TeamAuditEntry,
  TeamAvailableGroup,
  TeamCreateRequest,
  TeamInvitation,
  TeamInvitationCreateRequest,
  TeamInvitationCreated,
  TeamInvitePreview,
  TeamItemsResponse,
  TeamKey,
  TeamKeyCreateRequest,
  TeamKeyPatchRequest,
  TeamKeySecretResult,
  TeamLedgerEntry,
  TeamMember,
  TeamMemberPatchRequest,
  TeamOkResponse,
  TeamPatchRequest,
  TeamProject,
  TeamProjectPatchRequest,
  TeamRechargeCreateRequest,
  TeamRedeemCode,
  TeamRedeemCodeCreateRequest,
  TeamRedeemCodeListParams,
  TeamRedeemCodeListResponse,
  TeamRedeemCodePatchRequest,
  TeamRedeemCodePreview,
  TeamRedeemCreateTeamRequest,
  TeamRedeemCreateTeamResponse,
  TeamReportBreakdownItem,
  TeamReportDimension,
  TeamReportMetrics,
  TeamReportTrendItem,
  TeamSeatAssignRequest,
  TeamStatus,
  TeamSubscriptionLedgerResponse,
  TeamSubscriptionPolicyPatchRequest,
  TeamSubscriptionPolicyPatchResponse,
  TeamSubscriptionRedeemRequest,
  TeamSubscriptionRedeemResponse,
  TeamSubscriptionSeat,
  TeamSubscriptionView,
  TeamTransferInRequest,
  TeamVoiceCapacityRequest,
  TeamVoiceQuotaRequest,
  TeamVoiceWorkspaceView,
  UserCustomVoiceRecord,
  UserVoicePoolSummary,
  TeamWallet,
} from '@/types/team'

export interface CursorPageParams {
  after?: number
  limit?: number
}

export interface OffsetPageParams {
  offset?: number
  limit?: number
}

export interface TeamReportRangeParams {
  start_at: string
  end_at: string
}

function cleanParams(params?: object): Record<string, unknown> | undefined {
  if (!params) return undefined
  const out: Record<string, unknown> = {}
  for (const [k, v] of Object.entries(params as Record<string, unknown>)) {
    if (v !== undefined && v !== null && v !== '') {
      out[k] = v
    }
  }
  return Object.keys(out).length > 0 ? out : undefined
}

function readBlobText(blob: Blob): Promise<string> {
  if (typeof blob.text === 'function') {
    return blob.text()
  }
  return new Promise<string>((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => resolve(typeof reader.result === 'string' ? reader.result : '')
    reader.onerror = () => reject(reader.error || new Error('Failed to read blob'))
    reader.readAsText(blob)
  })
}

async function parseBlobError(err: unknown): Promise<never> {
  if (err && typeof err === 'object') {
    const anyErr = err as { response?: { data?: unknown; status?: number }; data?: unknown; message?: string }
    const blobCandidate = anyErr.response?.data ?? anyErr.data
    if (typeof Blob !== 'undefined' && blobCandidate instanceof Blob) {
      try {
        const text = await readBlobText(blobCandidate)
        const parsed = JSON.parse(text) as { message?: string; reason?: string; code?: number }
        throw {
          status: anyErr.response?.status,
          code: parsed.code,
          reason: parsed.reason,
          message: parsed.message || anyErr.message || 'Export failed',
        }
      } catch (inner) {
        if (inner && typeof inner === 'object' && ('reason' in inner || 'message' in inner) && !(inner instanceof SyntaxError)) {
          throw inner
        }
      }
    }
  }
  throw err
}

function teamGet<T>(url: string, signal?: AbortSignal) {
  return signal ? apiClient.get<T>(url, { signal }) : apiClient.get<T>(url)
}

export const teamAPI = {
  // ===== Workspaces =====
  async listTeams(params?: CursorPageParams, signal?: AbortSignal): Promise<Team[]> {
    const { data } = await apiClient.get<TeamItemsResponse<Team>>('/teams', { params: cleanParams(params), signal })
    return data.items || []
  },

  async createTeam(payload: TeamCreateRequest): Promise<Team> {
    const { data } = await apiClient.post<Team>('/teams', payload)
    return data
  },

  async getTeam(teamId: number, signal?: AbortSignal): Promise<Team> {
    const { data } = await teamGet<Team>(`/teams/${teamId}`, signal)
    return data
  },

  async updateTeam(teamId: number, payload: TeamPatchRequest): Promise<Team> {
    const { data } = await apiClient.patch<Team>(`/teams/${teamId}`, payload)
    return data
  },

  async transferOwner(teamId: number, userId: number): Promise<TeamOkResponse> {
    const { data } = await apiClient.post<TeamOkResponse>(`/teams/${teamId}/transfer-owner`, { user_id: userId })
    return data
  },

  async archiveTeam(teamId: number): Promise<TeamOkResponse> {
    const { data } = await apiClient.post<TeamOkResponse>(`/teams/${teamId}/archive`)
    return data
  },

  async deleteTeam(teamId: number): Promise<TeamOkResponse> {
    const { data } = await apiClient.delete<TeamOkResponse>(`/teams/${teamId}`)
    return data
  },

  async listAvailableGroups(teamId: number, signal?: AbortSignal): Promise<TeamAvailableGroup[]> {
    const { data } = await teamGet<TeamItemsResponse<TeamAvailableGroup>>(`/teams/${teamId}/groups`, signal)
    return data.items || []
  },

  // ===== Invitations =====
  async previewInvitation(token: string): Promise<TeamInvitePreview> {
    const { data } = await apiClient.post<TeamInvitePreview>('/teams/invitations/preview', { token })
    return data
  },

  async acceptInvitation(token: string): Promise<Team> {
    const { data } = await apiClient.post<Team>('/teams/invitations/accept', { token })
    return data
  },

  async listInvitations(teamId: number, params?: CursorPageParams): Promise<TeamInvitation[]> {
    const { data } = await apiClient.get<TeamItemsResponse<TeamInvitation>>(`/teams/${teamId}/invitations`, {
      params: cleanParams(params),
    })
    return data.items || []
  },

  async createInvitation(teamId: number, payload: TeamInvitationCreateRequest): Promise<TeamInvitationCreated> {
    const { data } = await apiClient.post<TeamInvitationCreated>(`/teams/${teamId}/invitations`, payload)
    return data
  },

  async revokeInvitation(teamId: number, invitationId: number): Promise<TeamOkResponse> {
    const { data } = await apiClient.delete<TeamOkResponse>(`/teams/${teamId}/invitations/${invitationId}`)
    return data
  },

  // ===== Members =====
  async listMembers(teamId: number, params?: CursorPageParams, signal?: AbortSignal): Promise<TeamMember[]> {
    const { data } = await apiClient.get<TeamItemsResponse<TeamMember>>(`/teams/${teamId}/members`, {
      params: cleanParams(params),
      signal,
    })
    return data.items || []
  },

  async updateMember(teamId: number, userId: number, payload: TeamMemberPatchRequest): Promise<TeamOkResponse> {
    const { data } = await apiClient.patch<TeamOkResponse>(`/teams/${teamId}/members/${userId}`, payload)
    return data
  },

  async freezeMember(teamId: number, userId: number): Promise<TeamOkResponse> {
    const { data } = await apiClient.post<TeamOkResponse>(`/teams/${teamId}/members/${userId}/freeze`)
    return data
  },

  async unfreezeMember(teamId: number, userId: number): Promise<TeamOkResponse> {
    const { data } = await apiClient.post<TeamOkResponse>(`/teams/${teamId}/members/${userId}/unfreeze`)
    return data
  },

  async removeMember(teamId: number, userId: number): Promise<TeamOkResponse> {
    const { data } = await apiClient.delete<TeamOkResponse>(`/teams/${teamId}/members/${userId}`)
    return data
  },

  // ===== Wallet & Billing =====
  async getWallet(teamId: number, signal?: AbortSignal): Promise<TeamWallet> {
    const { data } = await teamGet<TeamWallet>(`/teams/${teamId}/wallet`, signal)
    return data
  },

  async listWalletLedger(teamId: number, params?: OffsetPageParams): Promise<TeamLedgerEntry[]> {
    const { data } = await apiClient.get<TeamItemsResponse<TeamLedgerEntry>>(`/teams/${teamId}/wallet/ledger`, {
      params: cleanParams(params),
    })
    return data.items || []
  },

  async transferIn(teamId: number, payload: TeamTransferInRequest, idempotencyKey: string): Promise<TeamLedgerEntry> {
    const { data } = await apiClient.post<TeamLedgerEntry>(`/teams/${teamId}/wallet/transfer-in`, payload, {
      headers: { 'Idempotency-Key': idempotencyKey },
      skipAuthReplay: true,
    })
    return data
  },

  async createRechargeOrder(teamId: number, payload: TeamRechargeCreateRequest): Promise<CreateOrderResult> {
    const { data } = await apiClient.post<CreateOrderResult>(`/teams/${teamId}/wallet/recharge-orders`, payload, {
      skipAuthReplay: true,
    })
    return data
  },

  async listRechargeOrders(teamId: number, params?: CursorPageParams): Promise<PaymentOrder[]> {
    const { data } = await apiClient.get<TeamItemsResponse<PaymentOrder>>(`/teams/${teamId}/wallet/recharge-orders`, {
      params: cleanParams(params),
    })
    return data.items || []
  },

  // ===== Team API Keys =====
  async listKeys(teamId: number, params?: CursorPageParams): Promise<TeamKey[]> {
    const { data } = await apiClient.get<TeamItemsResponse<TeamKey>>(`/teams/${teamId}/api-keys`, {
      params: cleanParams(params),
    })
    return data.items || []
  },

  async getKey(teamId: number, keyId: number): Promise<TeamKey> {
    const { data } = await apiClient.get<TeamKey>(`/teams/${teamId}/api-keys/${keyId}`)
    return data
  },

  async createKey(teamId: number, payload: TeamKeyCreateRequest): Promise<TeamKeySecretResult> {
    const { data } = await apiClient.post<TeamKeySecretResult>(`/teams/${teamId}/api-keys`, payload, {
      skipAuthReplay: true,
    })
    return data
  },

  async updateKey(teamId: number, keyId: number, payload: TeamKeyPatchRequest): Promise<TeamKey> {
    const { data } = await apiClient.patch<{ api_key: TeamKey }>(`/teams/${teamId}/api-keys/${keyId}`, payload)
    return data.api_key
  },

  async rotateKey(teamId: number, keyId: number): Promise<TeamKeySecretResult> {
    const { data } = await apiClient.post<TeamKeySecretResult>(`/teams/${teamId}/api-keys/${keyId}/rotate`, undefined, {
      skipAuthReplay: true,
    })
    return data
  },

  async revokeKey(teamId: number, keyId: number): Promise<TeamKey> {
    const { data } = await apiClient.delete<{ api_key: TeamKey }>(`/teams/${teamId}/api-keys/${keyId}`)
    return data.api_key
  },

  // ===== Projects =====
  async listProjects(teamId: number, params?: CursorPageParams, signal?: AbortSignal): Promise<TeamProject[]> {
    const { data } = await apiClient.get<TeamItemsResponse<TeamProject>>(`/teams/${teamId}/projects`, {
      params: cleanParams(params),
      signal,
    })
    return data.items || []
  },

  async createProject(teamId: number, payload: TeamProjectPatchRequest & { code: string; name: string }): Promise<TeamProject> {
    const { data } = await apiClient.post<TeamProject>(`/teams/${teamId}/projects`, payload)
    return data
  },

  async updateProject(teamId: number, projectId: number, payload: TeamProjectPatchRequest): Promise<TeamProject> {
    const { data } = await apiClient.patch<TeamProject>(`/teams/${teamId}/projects/${projectId}`, payload)
    return data
  },

  async archiveProject(teamId: number, projectId: number): Promise<TeamProject> {
    const { data } = await apiClient.delete<TeamProject>(`/teams/${teamId}/projects/${projectId}`)
    return data
  },

  // ===== Audit & Reports =====
  async getMyPreferences(teamId: number): Promise<{ team_id: number; user_id: number; cli_personal_fallback: boolean }> {
    const { data } = await apiClient.get<{ team_id: number; user_id: number; cli_personal_fallback: boolean }>(
      `/teams/${teamId}/my-preferences`
    )
    return data
  },

  async updateMyPreferences(
    teamId: number,
    payload: { cli_personal_fallback: boolean }
  ): Promise<{ team_id: number; user_id: number; cli_personal_fallback: boolean }> {
    const { data } = await apiClient.patch<{ team_id: number; user_id: number; cli_personal_fallback: boolean }>(
      `/teams/${teamId}/my-preferences`,
      payload
    )
    return data
  },

  async getTeamVoices(teamId: number): Promise<TeamVoiceWorkspaceView> {
    const { data } = await apiClient.get<TeamVoiceWorkspaceView>(`/teams/${teamId}/voices`)
    return {
      summary: data.summary,
      voices: data.voices || [],
      requests: data.requests || [],
      capacity_requests: data.capacity_requests || [],
    }
  },

  async createVoiceCapacityRequest(
    teamId: number,
    payload: { requested_limit: number; reason: string }
  ): Promise<TeamVoiceCapacityRequest> {
    const { data } = await apiClient.post<TeamVoiceCapacityRequest>(
      `/teams/${teamId}/voice-capacity-requests`,
      payload
    )
    return data
  },

  async cancelVoiceCapacityRequest(
    teamId: number,
    requestId: number
  ): Promise<TeamVoiceCapacityRequest> {
    const { data } = await apiClient.post<TeamVoiceCapacityRequest>(
      `/teams/${teamId}/voice-capacity-requests/${requestId}/cancel`
    )
    return data
  },

  async getUserVoiceSummary(): Promise<UserVoicePoolSummary> {
    const { data } = await apiClient.get<UserVoicePoolSummary>('/user/custom-voices/summary')
    return data
  },

  async listUserCustomVoices(): Promise<UserCustomVoiceRecord[]> {
    const { data } = await apiClient.get<TeamItemsResponse<UserCustomVoiceRecord>>('/user/custom-voices')
    return data.items || []
  },

  async updateUserCustomVoice(
    voiceId: string,
    payload: { name?: string; description?: string }
  ): Promise<UserCustomVoiceRecord> {
    const { data } = await apiClient.patch<UserCustomVoiceRecord>(
      `/user/custom-voices/${encodeURIComponent(voiceId)}`,
      payload
    )
    return data
  },

  async deleteUserCustomVoice(voiceId: string): Promise<{ id: string; deleted: boolean }> {
    const { data } = await apiClient.delete<{ id: string; deleted: boolean }>(
      `/user/custom-voices/${encodeURIComponent(voiceId)}`
    )
    return data
  },

  async createVoiceQuotaRequest(
    teamId: number,
    payload: { requested_count: number; purpose: string }
  ): Promise<TeamVoiceQuotaRequest> {
    const { data } = await apiClient.post<TeamVoiceQuotaRequest>(
      `/teams/${teamId}/voice-quota-requests`,
      payload
    )
    return data
  },

  async reviewVoiceQuotaRequest(
    teamId: number,
    requestId: number,
    payload: { action: 'approve' | 'reject'; approved_count?: number; review_note?: string }
  ): Promise<TeamVoiceQuotaRequest> {
    const { data } = await apiClient.post<TeamVoiceQuotaRequest>(
      `/teams/${teamId}/voice-quota-requests/${requestId}/review`,
      payload
    )
    return data
  },

  async revokeVoiceQuotaRequest(
    teamId: number,
    requestId: number,
    review_note?: string
  ): Promise<TeamVoiceQuotaRequest> {
    const { data } = await apiClient.post<TeamVoiceQuotaRequest>(
      `/teams/${teamId}/voice-quota-requests/${requestId}/revoke`,
      review_note ? { review_note } : {}
    )
    return data
  },

  async deleteTeamVoice(
    teamId: number,
    voiceId: string
  ): Promise<{ id: string; deleted: boolean; upstream_erased: boolean; status: string }> {
    const { data } = await apiClient.delete<{
      id: string
      deleted: boolean
      upstream_erased: boolean
      status: string
    }>(`/teams/${teamId}/voices/${encodeURIComponent(voiceId)}`)
    return data
  },

  async retryTeamVoiceUpstreamDelete(
    teamId: number,
    voiceId: string
  ): Promise<{ id: string; deleted: boolean; upstream_erased: boolean; status: string }> {
    const { data } = await apiClient.post<{
      id: string
      deleted: boolean
      upstream_erased: boolean
      status: string
    }>(`/teams/${teamId}/voices/${encodeURIComponent(voiceId)}/retry-upstream-delete`)
    return data
  },

  async listAuditLogs(teamId: number, params?: CursorPageParams): Promise<TeamAuditEntry[]> {
    const { data } = await apiClient.get<TeamItemsResponse<TeamAuditEntry>>(`/teams/${teamId}/audit-logs`, {
      params: cleanParams(params),
    })
    return data.items || []
  },

  async getReportOverview(teamId: number, range: TeamReportRangeParams): Promise<TeamReportMetrics> {
    const { data } = await apiClient.get<TeamReportMetrics>(`/teams/${teamId}/reports/overview`, { params: range })
    return data
  },

  async getReportBreakdown(
    teamId: number,
    range: TeamReportRangeParams & { dimension: TeamReportDimension }
  ): Promise<TeamReportBreakdownItem[]> {
    const { data } = await apiClient.get<TeamItemsResponse<TeamReportBreakdownItem>>(`/teams/${teamId}/reports/breakdown`, {
      params: range,
    })
    return data.items || []
  },

  async getReportTrend(teamId: number, range: TeamReportRangeParams): Promise<TeamReportTrendItem[]> {
    const { data } = await apiClient.get<TeamItemsResponse<TeamReportTrendItem>>(`/teams/${teamId}/reports/trend`, {
      params: range,
    })
    return data.items || []
  },

  async exportReportCsv(teamId: number, range: TeamReportRangeParams): Promise<{ blob: Blob; filename: string }> {
    try {
      const response = await apiClient.get<Blob>(`/teams/${teamId}/reports/export`, {
        params: range,
        responseType: 'blob',
        timeout: 60000,
      })
      const disposition = String(response.headers?.['content-disposition'] || '')
      const match = disposition.match(/filename\*?=(?:UTF-8'')?"?([^";]+)"?/i)
      const filename = match?.[1] ? decodeURIComponent(match[1]) : `team-${teamId}-usage.csv`
      return { blob: response.data, filename }
    } catch (err) {
      return parseBlobError(err)
    }
  },

  // ===== Seat Subscriptions & Enterprise Redeem Codes =====
  async previewRedeemCode(code: string, teamId?: number): Promise<TeamRedeemCodePreview> {
    const payload: { code: string; team_id?: number } = { code: code.trim() }
    if (teamId !== undefined && teamId > 0) {
      payload.team_id = teamId
    }
    const { data } = await apiClient.post<TeamRedeemCodePreview>('/teams/redeem/preview', payload, {
      skipAuthReplay: true,
    })
    return data
  },

  async redeemCreateTeam(payload: TeamRedeemCreateTeamRequest): Promise<TeamRedeemCreateTeamResponse> {
    const { data } = await apiClient.post<TeamRedeemCreateTeamResponse>('/teams/redeem/create-team', payload, {
      skipAuthReplay: true,
    })
    return data
  },

  async redeemTeamCode(teamId: number, payload: TeamSubscriptionRedeemRequest): Promise<TeamSubscriptionRedeemResponse> {
    const { data } = await apiClient.post<TeamSubscriptionRedeemResponse>(
      `/teams/${teamId}/subscription/redeem`,
      payload,
      { skipAuthReplay: true }
    )
    return data
  },

  async getSubscription(teamId: number, signal?: AbortSignal): Promise<TeamSubscriptionView> {
    const { data } = await teamGet<TeamSubscriptionView>(`/teams/${teamId}/subscription`, signal)
    return data
  },

  async updateSubscriptionPolicy(
    teamId: number,
    payload: TeamSubscriptionPolicyPatchRequest
  ): Promise<TeamSubscriptionPolicyPatchResponse> {
    const { data } = await apiClient.patch<TeamSubscriptionPolicyPatchResponse>(
      `/teams/${teamId}/subscription/policy`,
      payload,
      { skipAuthReplay: true }
    )
    return data
  },

  async assignSeat(teamId: number, seatId: number, payload: TeamSeatAssignRequest): Promise<TeamSubscriptionSeat> {
    const { data } = await apiClient.post<{ seat: TeamSubscriptionSeat }>(
      `/teams/${teamId}/subscription/seats/${seatId}/assign`,
      payload,
      { skipAuthReplay: true }
    )
    return data.seat
  },

  async listSubscriptionLedger(teamId: number, params?: CursorPageParams): Promise<TeamSubscriptionLedgerResponse> {
    const { data } = await apiClient.get<TeamSubscriptionLedgerResponse>(`/teams/${teamId}/subscription/ledger`, {
      params: cleanParams(params),
    })
    return { items: data.items || [], next_after: data.next_after ?? null }
  },
}

export const adminTeamAPI = {
  async listTeams(params?: CursorPageParams): Promise<Team[]> {
    const { data } = await apiClient.get<TeamItemsResponse<Team>>('/admin/teams', { params: cleanParams(params) })
    return data.items || []
  },

  async getTeam(teamId: number): Promise<Team> {
    const { data } = await apiClient.get<Team>(`/admin/teams/${teamId}`)
    return data
  },

  async updateStatus(teamId: number, status: TeamStatus): Promise<TeamOkResponse> {
    const { data } = await apiClient.patch<TeamOkResponse>(`/admin/teams/${teamId}/status`, { status })
    return data
  },

  async deleteTeam(teamId: number): Promise<TeamOkResponse> {
    const { data } = await apiClient.delete<TeamOkResponse>(`/admin/teams/${teamId}`)
    return data
  },

  async getWallet(teamId: number): Promise<TeamWallet> {
    const { data } = await apiClient.get<TeamWallet>(`/admin/teams/${teamId}/wallet`)
    return data
  },

  async listWalletLedger(teamId: number, params?: OffsetPageParams): Promise<TeamLedgerEntry[]> {
    const { data } = await apiClient.get<TeamItemsResponse<TeamLedgerEntry>>(`/admin/teams/${teamId}/wallet/ledger`, {
      params: cleanParams(params),
    })
    return data.items || []
  },

  async adjustWallet(teamId: number, payload: TeamAdminWalletAdjustRequest): Promise<TeamLedgerEntry> {
    const { data } = await apiClient.post<TeamLedgerEntry>(`/admin/teams/${teamId}/wallet/adjust`, payload, {
      skipAuthReplay: true,
    })
    return data
  },

  async updateAllowedGroups(
    teamId: number,
    groups: TeamAdminAllowedGroupInput[],
    options?: { group_rate_factor?: number; clear_group_rate_factor?: boolean }
  ): Promise<TeamOkResponse> {
    const body: Record<string, unknown> = { groups }
    if (options?.clear_group_rate_factor) {
      body.clear_group_rate_factor = true
    } else if (typeof options?.group_rate_factor === 'number') {
      body.group_rate_factor = options.group_rate_factor
    }
    const { data } = await apiClient.put<TeamOkResponse>(`/admin/teams/${teamId}/allowed-groups`, body)
    return data
  },

  async updateBillingMode(
    teamId: number,
    payload: { billing_mode: 'balance' | 'seat_subscription'; reason?: string }
  ): Promise<Team> {
    const { data } = await apiClient.patch<Team>(`/admin/teams/${teamId}/billing-mode`, payload, {
      skipAuthReplay: true,
    })
    return data
  },

  async updateQuotas(
    teamId: number,
    payload: {
      concurrency?: number
      rpm_limit?: number
      max_members?: number
      max_api_keys?: number
      max_custom_voices?: number
      storage_quota_mb?: number
    }
  ): Promise<Team> {
    const { data } = await apiClient.patch<Team>(`/admin/teams/${teamId}/quotas`, payload, {
      skipAuthReplay: true,
    })
    return data
  },

  async listVoiceCapacityRequests(status?: 'pending' | 'all' | string): Promise<TeamVoiceCapacityRequest[]> {
    const { data } = await apiClient.get<TeamItemsResponse<TeamVoiceCapacityRequest>>(
      '/admin/teams/voice-capacity-requests',
      { params: cleanParams({ status }) }
    )
    return data.items || []
  },

  async reviewVoiceCapacityRequest(
    requestId: number,
    payload: { action: 'approve' | 'reject'; approved_limit?: number; review_note?: string }
  ): Promise<TeamVoiceCapacityRequest> {
    const { data } = await apiClient.post<TeamVoiceCapacityRequest>(
      `/admin/teams/voice-capacity-requests/${requestId}/review`,
      payload,
      { skipAuthReplay: true }
    )
    return data
  },

  // ===== Admin Seat Subscriptions & Enterprise Redeem Codes =====
  async listRedeemCodes(params?: TeamRedeemCodeListParams): Promise<TeamRedeemCodeListResponse> {
    const { data } = await apiClient.get<TeamRedeemCodeListResponse>('/admin/team-redeem-codes', {
      params: cleanParams(params),
    })
    return {
      items: data.items || [],
      total: data.total || 0,
      page: data.page || 1,
      page_size: data.page_size || 20,
      pages: data.pages || 0,
    }
  },

  async createRedeemCodes(payload: TeamRedeemCodeCreateRequest): Promise<TeamRedeemCode[]> {
    const { data } = await apiClient.post<TeamItemsResponse<TeamRedeemCode>>('/admin/team-redeem-codes', payload, {
      skipAuthReplay: true,
    })
    return data.items || []
  },

  async updateRedeemCode(id: number, payload: TeamRedeemCodePatchRequest): Promise<TeamRedeemCode> {
    const { data } = await apiClient.patch<{ item: TeamRedeemCode }>(`/admin/team-redeem-codes/${id}`, payload, {
      skipAuthReplay: true,
    })
    return data.item
  },

  async deleteRedeemCode(id: number): Promise<{ deleted: boolean }> {
    const { data } = await apiClient.delete<{ deleted: boolean }>(`/admin/team-redeem-codes/${id}`, {
      skipAuthReplay: true,
    })
    return data
  },

  async getTeamSubscription(teamId: number): Promise<TeamSubscriptionView> {
    const { data } = await apiClient.get<TeamSubscriptionView>(`/admin/teams/${teamId}/subscription`)
    return data
  },

  async grantTeamSubscription(
    teamId: number,
    payload: TeamAdminSubscriptionGrantRequest
  ): Promise<TeamSubscriptionRedeemResponse> {
    const { data } = await apiClient.post<TeamSubscriptionRedeemResponse>(
      `/admin/teams/${teamId}/subscription/grant`,
      payload,
      { skipAuthReplay: true }
    )
    return data
  },

  async revokeTeamSubscriptionCycle(
    teamId: number,
    cycleId: number,
    payload: TeamAdminSubscriptionRevokeRequest
  ): Promise<TeamAdminSubscriptionRevokeResponse> {
    const { data } = await apiClient.post<TeamAdminSubscriptionRevokeResponse>(
      `/admin/teams/${teamId}/subscription/cycles/${cycleId}/revoke`,
      payload,
      { skipAuthReplay: true }
    )
    return data
  },
}

export default teamAPI
