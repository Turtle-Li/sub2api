import { apiClient, boundedBlobConfig } from './client'

export type Visibility = 'private' | 'unlisted' | 'public'
export interface CollectionItem { item_id: string; note: string; title?: string }
export interface CollectionDraft { title: string; description: string; visibility: Visibility }
export interface LibraryCollection extends CollectionDraft {
  id: number
  share_code: string
  items?: CollectionItem[]
}
export type SkillSource = 'github' | 'original'
export type SkillStatus = 'pending_review' | 'approved' | 'rejected'
export interface CommunityFile { id: number; rel_path: string; content_type: string; size: number }
export interface CommunitySkill {
  public_id: string
  user_id?: number
  source_type: SkillSource
  title: string
  description: string
  canonical_repo: string
  canonical_skill_key: string
  install_cmd: string
  skill_markdown?: string
  total_attachment_bytes: number
  files?: CommunityFile[]
  status: SkillStatus
  review_note?: string
  preview_token?: string
  revision: number
}
export interface SkillPage {
  items: CommunitySkill[]
  has_more: boolean
  github_used: number
  original_used: number
}
export interface SkillDraft {
  source_type: SkillSource
  title: string
  description: string
  repo?: string
  skill_key?: string
  skill_markdown?: string
  files?: { rel_path: string; content: string }[]
}
export interface DuplicateCheck {
  duplicate: boolean
  canonical_repo: string
  canonical_skill_key: string
  install_cmd: string
  source?: 'official' | 'official_excluded' | 'community'
  existing_id?: string
  message?: string
}

const favorites = '/library/favorites'
const collections = '/library/collections'
const skills = '/library/community-skills'
const admin = '/admin' + skills
const enc = encodeURIComponent
const data = <T>(response: { data: T }) => response.data

export const libraryCommunityApi = {
  favorites: (sessionUserId: number) =>
    apiClient.get<{ item_ids: string[] }>(favorites, { sessionUserId }).then(data),
  favorite: (id: string, add: boolean, sessionUserId: number) => {
    const url = favorites + '/' + enc(id)
    return add ? apiClient.put<boolean>(url, {}, { sessionUserId }).then(data)
      : apiClient.delete<boolean>(url, { sessionUserId }).then(data)
  },
  importFavorites: (item_ids: string[], sessionUserId: number) =>
    apiClient.post<boolean>(favorites + '/import', { item_ids }, { sessionUserId }).then(data),
  collections: () => apiClient.get<LibraryCollection[]>(collections).then(data),
  collection: (id: number) => apiClient.get<LibraryCollection>(collections + '/' + id).then(data),
  createCollection: (draft: CollectionDraft) => apiClient.post<LibraryCollection>(collections, draft).then(data),
  updateCollection: (id: number, draft: Partial<CollectionDraft>) =>
    apiClient.patch<LibraryCollection>(collections + '/' + id, draft).then(data),
  deleteCollection: (id: number) => apiClient.delete<boolean>(collections + '/' + id).then(data),
  putItem: (id: number, item: CollectionItem) =>
    apiClient.put<boolean>(`${collections}/${id}/items/${enc(item.item_id)}`, { note: item.note }).then(data),
  removeItem: (id: number, item: string) =>
    apiClient.delete<boolean>(`${collections}/${id}/items/${enc(item)}`).then(data),
  reorder: (id: number, item_ids: string[]) =>
    apiClient.put<boolean>(`${collections}/${id}/items/reorder`, { item_ids }).then(data),
  share: (code: string) => apiClient.get<LibraryCollection>(collections + '/share/' + enc(code)).then(data),
  clone: (code: string) => apiClient.post<LibraryCollection>(collections + '/share/' + enc(code) + '/clone').then(data),
  approved: (page = 1) => apiClient.get<SkillPage>(skills, { params: { page } }).then(data),
  mine: (page = 1) => apiClient.get<SkillPage>(skills + '/mine', { params: { page } }).then(data),
  check: (repo: string, skill_key: string, exclude_id?: string) =>
    apiClient.post<DuplicateCheck>(skills + '/check-duplicate', { repo, skill_key, exclude_id }).then(data),
  skill: (id: string) => apiClient.get<CommunitySkill>(skills + '/' + enc(id)).then(data),
  submit: (draft: SkillDraft) => apiClient.post<CommunitySkill>(skills, draft).then(data),
  edit: (id: string, draft: Partial<SkillDraft>) =>
    apiClient.patch<CommunitySkill>(skills + '/' + enc(id), draft).then(data),
  deleteSkill: (id: string) => apiClient.delete<boolean>(skills + '/' + enc(id)).then(data),
  upload: (id: string, file: File) => {
    const form = new FormData()
    form.append('file', file)
    return apiClient.post<boolean>(skills + '/' + enc(id) + '/files', form, {
      headers: { 'Content-Type': 'multipart/form-data' }
    }).then(data)
  },
  deleteFile: (id: string, fileId: number) =>
    apiClient.delete<boolean>(`${skills}/${enc(id)}/files/${fileId}`).then(data),
  file: (id: string, fileId: number, token?: string) => {
    const path = token ? '/preview/' + enc(token) : '/' + enc(id)
    return apiClient.get<Blob>(skills + path + '/files/' + fileId, boundedBlobConfig(5 << 20)).then(data)
  },
  preview: (token: string) => apiClient.get<CommunitySkill>(skills + '/preview/' + enc(token)).then(data),
  adminList: (status: SkillStatus, page = 1) =>
    apiClient.get<SkillPage>(admin, { params: { status, page } }).then(data),
  adminSkill: (id: string) => apiClient.get<CommunitySkill>(admin + '/' + enc(id)).then(data),
  moderate: (id: string, decision: 'approve' | 'reject', review_note: string, revision: number) =>
    apiClient.post<boolean>(`${admin}/${enc(id)}/${decision}`, { review_note, revision }).then(data),
}

export const communityBadge = (source: SkillSource) =>
  source === 'github' ? '社区推荐 · GitHub · 非官方实测' : '用户原创 · TTAPI 托管'

export const communityStatus = { pending_review: '待审核', approved: '已通过', rejected: '已驳回' }

export function compareLocation(items: CollectionItem[]) {
  const ids = items.map(item => item.item_id).filter(id => id.startsWith('skill:'))
  return ids.length ? { path: '/library/skills', query: { pick: ids.join(',') } } : null
}

export function libraryItemLocation(id: string) {
  if (id.startsWith('cskill:')) return { path: '/library/skills', query: { community: id } }
  const tabs: Record<string, string> = { skill: 'skills', guide: 'playbooks', dir: 'directions', aso: 'aso', ad: 'ads' }
  return { path: '/library/' + tabs[id.split(':')[0]], query: { item: id } }
}

export function communityError(error: unknown) {
  return (error as { message?: string })?.message || '操作失败，请稍后重试'
}

export async function copyInstallCommand(command: string) {
  if (!window.confirm('这是第三方 GitHub 项目，未经 TTAPI 官方实测。安装可能执行不受信任的代码。请先核查仓库及权限，确认复制安装命令吗？')) return false
  await navigator.clipboard.writeText(command)
  return true
}

export async function downloadCommunityFile(id: string, file: CommunityFile, token?: string) {
  const blob = await libraryCommunityApi.file(id, file.id, token)
  const url = URL.createObjectURL(blob)
  const anchor = document.createElement('a')
  anchor.href = url
  anchor.download = file.rel_path.split('/').pop() || 'attachment'
  anchor.click()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}
