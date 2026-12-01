import type { MembershipLevel } from '@/types/membership'

/**
 * Original enamel badges (tier-0 … tier-6). Geometry is verbatim from the approved
 * artwork `artifacts/会员体系-本地验收/历史版-会员徽章原图.svg` (64×64 viewBox);
 * per owner direction tier-4 (diamond) was recoloured bluer and tier-6 (king)
 * black-gold (obsidian body, gold rim and trim — must not read as Lv.2 gold);
 * only fill/stroke colours differ from the archive.
 * Static, trusted markup: never interpolate user input into it.
 */
export const badgeMarkup: Record<MembershipLevel, string> = {
  0: '<circle cx="32" cy="32" r="25" fill="#e6ece9" stroke="#456158" stroke-width="3"/><circle cx="32" cy="32" r="19" fill="#557369"/><path d="M21 34l11-14 11 14-11 9z" fill="#f1f6ef"/><path d="M21 34l11-4 11 4-11 9z" fill="#b5cec2"/>',
  1: '<path d="M32 4l22 10-2 22c-2 10-10 17-20 23-10-6-18-13-20-23l-2-22z" fill="#dce5ee" stroke="#465b72" stroke-width="3"/><path d="M32 11l16 7-2 17c-1 7-7 13-14 18-7-5-13-11-14-18l-2-17z" fill="#72879b"/><path d="M32 11l16 7-2 17-14 18z" fill="#536b82"/><path d="M21 34l11-13 11 13-4 4-7-8-7 8z" fill="#f6fbff"/>',
  2: '<path d="M22 5h20l16 17v20L42 58H22L6 42V22z" fill="#f5d490" stroke="#92591d" stroke-width="3"/><path d="M24 11h16l12 13v16L40 52H24L12 40V24z" fill="#af6c23"/><path d="M40 11l12 13v16L40 52H24z" fill="#92551b"/><path d="M20 29l12-10 12 10-3 4-9-7-9 7zm0 10l12-9 12 9-3 4-9-6-9 6z" fill="#fff1bf"/>',
  3: '<path d="M32 3l21 12 5 19-26 26L6 34l5-19z" fill="#d5f0e8" stroke="#307267" stroke-width="3"/><path d="M32 10l16 9 4 14-20 20-20-20 4-14z" fill="#46998b"/><path d="M32 10l16 9 4 14-20 20z" fill="#2e706a"/><path d="M32 17l4 10 12 4-12 4-4 11-4-11-12-4 12-4z" fill="#effffa"/>',
  4: '<path d="M15 12h34l12 16-29 30L3 28z" fill="#a9c4ff" stroke="#2348a8" stroke-width="3" stroke-linejoin="round"/><path d="M15 14l6 13H6z" fill="#e1eaff"/><path d="M15 14h33L32 26z" fill="#eef3ff"/><path d="M21 27l11-13 11 13z" fill="#bcd0ff"/><path d="M6 29h15l11 26z" fill="#4a78e6"/><path d="M21 29h22L32 55z" fill="#7aa0f7"/><path d="M43 29h15L32 55z" fill="#2a55c4"/><path d="M5 28h54M16 13l5 15 11 27 11-27 5-15M21 28l11-15 11 15" fill="none" stroke="#2a4ea6" stroke-width="1.5"/>',
  5: '<path d="M32 3l8 12 15-1-2 15 7 10-14 5-4 13-10-6-12 6-3-13-13-5 7-11-2-14 15 1z" fill="#d5c4ee" stroke="#654e84" stroke-width="3" stroke-linejoin="round"/><path d="M32 10l7 13 14 5-11 9-2 13-8-7-10 7-1-13-10-9 14-5z" fill="#796098"/><path d="M32 13l5 13 13 4-13 4-5 13-5-13-12-4 12-4z" fill="#fbf4ff"/><path d="M32 13v17l-5-4zm0 17v17l5-13z" fill="#ceb8e5"/>',
  6: '<path d="M5 17l15 8L32 6l12 19 15-8-6 31-21 11-21-11z" fill="#16130f" stroke="#d4af5a" stroke-width="3" stroke-linejoin="round"/><path d="M11 24l11 7 10-16 10 16 11-7-4 19H15z" fill="#2b261e"/><path d="M32 16l10 15 11-7-4 19H32z" fill="#1d1a14"/><path d="M32 23l5 9-5 8-5-8z" fill="#f2d27c"/><path d="M15 46h34l-17 9z" fill="#d4af5a"/><path d="M18 46h28" stroke="#fff1c4" stroke-width="2"/>',
}

/**
 * Tier palette sampled from each badge's own enamel:
 * ink = outline (text on light), core = main enamel, light = rim, glow = halo,
 * night = text on dark surfaces.
 */
export interface TierPalette { ink: string; core: string; light: string; glow: string; night: string }
export const tierPalette: Record<MembershipLevel, TierPalette> = {
  0: { ink: '#456158', core: '#557369', light: '#e6ece9', glow: '#8fb3a5', night: '#b5cec2' },
  1: { ink: '#465b72', core: '#72879b', light: '#dce5ee', glow: '#9db6cf', night: '#cfdceb' },
  2: { ink: '#92591d', core: '#af6c23', light: '#f5d490', glow: '#f0b44e', night: '#f5d490' },
  3: { ink: '#307267', core: '#46998b', light: '#d5f0e8', glow: '#5fd0b8', night: '#9fe6d4' },
  4: { ink: '#2348a8', core: '#4a78e6', light: '#e1eaff', glow: '#86a8ff', night: '#bccfff' },
  5: { ink: '#654e84', core: '#796098', light: '#e4d8f5', glow: '#b48cf0', night: '#d5c4ee' },
  6: { ink: '#17140f', core: '#2b261e', light: '#e8e3d8', glow: '#c9a24a', night: '#e3c479' },
}

/** CSS custom properties consumed by tier-tinted surfaces. */
export function tierVars(level: MembershipLevel, prefix = 'tier') {
  const p = tierPalette[level]
  return { [`--${prefix}-ink`]: p.ink, [`--${prefix}-core`]: p.core, [`--${prefix}-light`]: p.light, [`--${prefix}-glow`]: p.glow, [`--${prefix}-night`]: p.night }
}
