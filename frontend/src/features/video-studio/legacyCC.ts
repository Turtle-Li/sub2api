// Only for catalogues predating provider/capability metadata.
export const CC_VIDEO_MODEL_IDS = [
  'seedance-2.5',
  'seedance-2.5-portrait',
  'seedance-2.5-flash',
  'seedance-2.0',
  'seedance-2.0-fast',
  'seedance-2.0-mini',
  'kling-4.5',
  'kling-4.5-ref',
] as const

export function isCCVideoId(id: string): boolean {
  return (CC_VIDEO_MODEL_IDS as readonly string[]).includes(id)
}
