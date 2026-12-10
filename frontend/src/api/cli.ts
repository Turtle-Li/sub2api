import { apiClient } from './client'

export interface CLIScopeMetadata {
  id: string
  label_zh: string
  label_en: string
  description_zh: string
  description_en: string
  read_only: boolean
}

export interface CLIGrant {
  id: string
  client_id: string
  client_name: string
  device_name: string
  scopes: string[]
  created_at: string
  expires_at: string
  last_used_at: string | null
  revoked_at: string | null
  invalidated: boolean
}

export interface CLIAuthorization {
  response_type: string
  client_id: string
  redirect_uri: string
  scope: string
  state: string
  code_challenge: string
  code_challenge_method: string
  device_name?: string
  resource?: string
}

export interface CLIConsentPreview {
  client_id: string
  client_name: string
  device_name: string
  redirect_uri: string
  resource: string
  requested_scopes: CLIScopeMetadata[]
}

export interface CLIAuthorizationDecision {
  authorization: CLIAuthorization
  approved: boolean
  scopes: string[]
}

export const cliAPI = {
  async listGrants(): Promise<CLIGrant[]> {
    const { data } = await apiClient.get<CLIGrant[]>('/user/cli/grants')
    return data
  },
  async revokeGrant(id: string): Promise<{ revoked: boolean }> {
    const { data } = await apiClient.delete<{ revoked: boolean }>(`/user/cli/grants/${encodeURIComponent(id)}`)
    return data
  },
  async previewAuthorization(authorization: CLIAuthorization): Promise<CLIConsentPreview> {
    const { data } = await apiClient.get<CLIConsentPreview>('/user/cli/authorize', { params: authorization })
    return data
  },
  async authorize(input: CLIAuthorizationDecision): Promise<{ redirect_url: string }> {
    const { data } = await apiClient.post<{ redirect_url: string }>('/user/cli/authorize', input)
    return data
  }
}
