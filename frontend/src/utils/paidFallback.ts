import { platformUsesGateway } from '@/constants/platformCatalog'

export function isPaidFallback(extra: Record<string, unknown> | null | undefined): boolean {
  return !!extra && Object.prototype.hasOwnProperty.call(extra, 'paid_fallback') && extra.paid_fallback !== false
}

export function supportsPaidFallbackPlatform(platform: string | null | undefined): boolean {
  if (!platform) return false
  return platformUsesGateway(platform, 'openai') || platform.trim().toLowerCase() === 'anthropic'
}
