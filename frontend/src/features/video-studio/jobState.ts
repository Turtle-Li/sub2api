import type { VideoJob } from './api'

const STATUS_RANK: Readonly<Record<VideoJob['status'], number>> = {
  submitting: 1,
  uncertain: 2,
  queued: 3,
  running: 4,
  completed: 5,
  failed: 5,
  expired: 6,
}

export function isConfirmedVideoJobStatus(status: VideoJob['status']): boolean {
  return status === 'queued' || status === 'running' || status === 'completed' || status === 'failed' || status === 'expired'
}

export function selectMonotonicStatus(
  existing: VideoJob['status'] | undefined,
  incoming: VideoJob['status'],
): VideoJob['status'] {
  if (!existing) return incoming
  return STATUS_RANK[incoming] >= STATUS_RANK[existing] ? incoming : existing
}

function hasSettledCharge(job: VideoJob): boolean {
  return typeof job.charged_amount === 'number' && Number.isFinite(job.charged_amount) &&
    typeof job.charged_currency === 'string' && job.charged_currency.trim() !== ''
}

function hasMeasuredDuration(job: VideoJob): boolean {
  return typeof job.actual_duration_ms === 'number' && Number.isFinite(job.actual_duration_ms) && job.actual_duration_ms > 0
}

export function mergeVideoJob(
  existing: VideoJob | undefined,
  incoming: VideoJob,
  options: { existingLocal?: boolean; preferExistingOnTie?: boolean } = {},
): VideoJob {
  if (!existing || existing.id !== incoming.id) return incoming
  if (options.existingLocal) {
    return {
      ...incoming,
      parameters: incoming.parameters ?? existing.parameters,
    }
  }

  const prevRank = STATUS_RANK[existing.status]
  const nextRank = STATUS_RANK[incoming.status]

  if (nextRank < prevRank) {
    return {
      ...existing,
      size: existing.size || incoming.size,
      seconds: existing.seconds || incoming.seconds,
      expires_at: existing.expires_at ?? incoming.expires_at,
      parameters: existing.parameters ?? incoming.parameters,
      actual_duration_ms: hasMeasuredDuration(existing) ? existing.actual_duration_ms : incoming.actual_duration_ms,
      ...(hasSettledCharge(existing)
        ? {}
        : hasSettledCharge(incoming)
          ? { charged_amount: incoming.charged_amount, charged_currency: incoming.charged_currency }
          : {}),
    }
  }

  if (nextRank > prevRank) {
    return {
      ...incoming,
      size: incoming.size || existing.size,
      seconds: incoming.seconds || existing.seconds,
      parameters: incoming.parameters ?? existing.parameters,
      actual_duration_ms: hasMeasuredDuration(incoming) ? incoming.actual_duration_ms : existing.actual_duration_ms,
      ...(hasSettledCharge(incoming)
        ? {}
        : hasSettledCharge(existing)
          ? { charged_amount: existing.charged_amount, charged_currency: existing.charged_currency }
          : {}),
    }
  }

  if (options.preferExistingOnTie) {
    return {
      ...incoming,
      ...existing,
      size: existing.size || incoming.size,
      seconds: existing.seconds || incoming.seconds,
      expires_at: existing.expires_at ?? incoming.expires_at,
      detail: existing.detail ?? incoming.detail,
      phase: existing.phase || incoming.phase,
      message: existing.message ?? incoming.message,
      generation_status: existing.generation_status ?? incoming.generation_status,
      billing_status: existing.billing_status ?? incoming.billing_status,
      charged: existing.charged ?? incoming.charged,
      retry_policy: existing.retry_policy ?? incoming.retry_policy,
      resubmit_allowed: existing.resubmit_allowed ?? incoming.resubmit_allowed,
      billing_review: existing.billing_review ?? incoming.billing_review,
      has_poster: existing.has_poster ?? incoming.has_poster,
      poster_expires_at: existing.poster_expires_at ?? incoming.poster_expires_at,
      parameters: existing.parameters ?? incoming.parameters,
      actual_duration_ms: hasMeasuredDuration(existing) ? existing.actual_duration_ms : incoming.actual_duration_ms,
      ...(hasSettledCharge(existing)
        ? { charged_amount: existing.charged_amount, charged_currency: existing.charged_currency }
        : hasSettledCharge(incoming)
          ? { charged_amount: incoming.charged_amount, charged_currency: incoming.charged_currency }
          : {}),
    }
  }

  return {
    ...incoming,
    size: incoming.size || existing.size,
    seconds: incoming.seconds || existing.seconds,
    detail: incoming.detail ?? existing.detail,
    phase: incoming.phase ?? existing.phase,
    message: incoming.message ?? (incoming.phase === 'delivery_delayed' ? existing.message : undefined),
    parameters: incoming.parameters ?? existing.parameters,
    actual_duration_ms: hasMeasuredDuration(incoming) ? incoming.actual_duration_ms : existing.actual_duration_ms,
    ...(hasSettledCharge(incoming)
      ? {}
      : hasSettledCharge(existing)
        ? { charged_amount: existing.charged_amount, charged_currency: existing.charged_currency }
        : {}),
  }
}
