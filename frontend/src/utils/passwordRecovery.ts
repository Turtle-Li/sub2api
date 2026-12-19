export interface WebmailProvider {
  name: string
  nameZh: string
  nameEn: string
  url: string
}

interface WebmailProviderEntry {
  nameZh: string
  nameEn: string
  url: string
}

const QQ_MAIL: WebmailProviderEntry = {
  nameZh: 'QQ 邮箱',
  nameEn: 'QQ Mail',
  url: 'https://mail.qq.com'
}

const FOXMAIL: WebmailProviderEntry = {
  nameZh: 'Foxmail',
  nameEn: 'Foxmail',
  url: 'https://mail.qq.com'
}

const NETEASE_163: WebmailProviderEntry = {
  nameZh: '网易 163 邮箱',
  nameEn: '163 Mail',
  url: 'https://mail.163.com'
}

const NETEASE_126: WebmailProviderEntry = {
  nameZh: '网易 126 邮箱',
  nameEn: '126 Mail',
  url: 'https://mail.126.com'
}

const NETEASE_YEAH: WebmailProviderEntry = {
  nameZh: 'Yeah 邮箱',
  nameEn: 'Yeah Mail',
  url: 'https://mail.yeah.net'
}

const NETEASE_188: WebmailProviderEntry = {
  nameZh: '网易 188 邮箱',
  nameEn: '188 Mail',
  url: 'https://www.188.com'
}

const GMAIL: WebmailProviderEntry = {
  nameZh: 'Gmail',
  nameEn: 'Gmail',
  url: 'https://mail.google.com'
}

const OUTLOOK: WebmailProviderEntry = {
  nameZh: 'Outlook',
  nameEn: 'Outlook',
  url: 'https://outlook.live.com/mail'
}

const ICLOUD: WebmailProviderEntry = {
  nameZh: 'iCloud 邮箱',
  nameEn: 'iCloud Mail',
  url: 'https://www.icloud.com/mail'
}

const ALIYUN: WebmailProviderEntry = {
  nameZh: '阿里邮箱',
  nameEn: 'Alibaba Mail',
  url: 'https://mail.aliyun.com'
}

const SINA: WebmailProviderEntry = {
  nameZh: '新浪邮箱',
  nameEn: 'Sina Mail',
  url: 'https://mail.sina.com.cn'
}

const SOHU: WebmailProviderEntry = {
  nameZh: '搜狐邮箱',
  nameEn: 'Sohu Mail',
  url: 'https://mail.sohu.com'
}

const CHINA_MOBILE_139: WebmailProviderEntry = {
  nameZh: '139 邮箱',
  nameEn: '139 Mail',
  url: 'https://mail.10086.cn'
}

const CHINA_TELECOM_189: WebmailProviderEntry = {
  nameZh: '189 邮箱',
  nameEn: '189 Mail',
  url: 'https://webmail30.189.cn'
}

const CHINA_UNICOM_WO: WebmailProviderEntry = {
  nameZh: '沃邮箱',
  nameEn: 'Wo Mail',
  url: 'https://mail.wo.cn'
}

const TOM_MAIL: WebmailProviderEntry = {
  nameZh: 'TOM 邮箱',
  nameEn: 'TOM Mail',
  url: 'https://mail.tom.com'
}

const MAIL_21CN: WebmailProviderEntry = {
  nameZh: '21CN 邮箱',
  nameEn: '21CN Mail',
  url: 'https://mail.21cn.com'
}

const MAIL_88: WebmailProviderEntry = {
  nameZh: '88 邮箱',
  nameEn: '88 Mail',
  url: 'https://www.88.com'
}

const YAHOO: WebmailProviderEntry = {
  nameZh: 'Yahoo 邮箱',
  nameEn: 'Yahoo Mail',
  url: 'https://mail.yahoo.com'
}

const PROTON: WebmailProviderEntry = {
  nameZh: 'Proton Mail',
  nameEn: 'Proton Mail',
  url: 'https://mail.proton.me'
}

const ZOHO_GLOBAL: WebmailProviderEntry = {
  nameZh: 'Zoho Mail',
  nameEn: 'Zoho Mail',
  url: 'https://mail.zoho.com'
}

const ZOHO_CN: WebmailProviderEntry = {
  nameZh: 'Zoho 邮箱',
  nameEn: 'Zoho Mail',
  url: 'https://mail.zoho.com.cn'
}

const YANDEX: WebmailProviderEntry = {
  nameZh: 'Yandex 邮箱',
  nameEn: 'Yandex Mail',
  url: 'https://mail.yandex.com'
}

const GMX: WebmailProviderEntry = {
  nameZh: 'GMX 邮箱',
  nameEn: 'GMX Mail',
  url: 'https://www.gmx.com'
}

const AOL: WebmailProviderEntry = {
  nameZh: 'AOL 邮箱',
  nameEn: 'AOL Mail',
  url: 'https://mail.aol.com'
}

const FASTMAIL: WebmailProviderEntry = {
  nameZh: 'Fastmail',
  nameEn: 'Fastmail',
  url: 'https://www.fastmail.com'
}

const TUTA: WebmailProviderEntry = {
  nameZh: 'Tuta Mail',
  nameEn: 'Tuta Mail',
  url: 'https://app.tuta.com'
}

const MAIL_COM: WebmailProviderEntry = {
  nameZh: 'mail.com',
  nameEn: 'mail.com',
  url: 'https://www.mail.com'
}

const NAVER: WebmailProviderEntry = {
  nameZh: 'Naver 邮箱',
  nameEn: 'Naver Mail',
  url: 'https://mail.naver.com'
}

const WEBMAIL_PROVIDERS: Record<string, WebmailProviderEntry> = {
  // Tencent
  'qq.com': QQ_MAIL,
  'vip.qq.com': QQ_MAIL,
  'foxmail.com': FOXMAIL,

  // NetEase
  '163.com': NETEASE_163,
  'vip.163.com': NETEASE_163,
  '126.com': NETEASE_126,
  'vip.126.com': NETEASE_126,
  'yeah.net': NETEASE_YEAH,
  '188.com': NETEASE_188,

  // Google
  'gmail.com': GMAIL,
  'googlemail.com': GMAIL,

  // Microsoft
  'outlook.com': OUTLOOK,
  'outlook.cn': OUTLOOK,
  'hotmail.com': OUTLOOK,
  'hotmail.cn': OUTLOOK,
  'live.com': OUTLOOK,
  'live.cn': OUTLOOK,
  'msn.com': OUTLOOK,

  // Apple
  'icloud.com': ICLOUD,
  'me.com': ICLOUD,
  'mac.com': ICLOUD,

  // Alibaba & Domestic Providers
  'aliyun.com': ALIYUN,
  'sina.com': SINA,
  'sina.cn': SINA,
  'vip.sina.com': SINA,
  'sohu.com': SOHU,
  'vip.sohu.com': SOHU,
  '139.com': CHINA_MOBILE_139,
  '189.cn': CHINA_TELECOM_189,
  'wo.cn': CHINA_UNICOM_WO,
  'tom.com': TOM_MAIL,
  '21cn.com': MAIL_21CN,
  '88.com': MAIL_88,

  // International Providers
  'yahoo.com': YAHOO,
  'yahoo.co.jp': YAHOO,
  'yahoo.co.uk': YAHOO,
  'ymail.com': YAHOO,
  'rocketmail.com': YAHOO,
  'proton.me': PROTON,
  'protonmail.com': PROTON,
  'pm.me': PROTON,
  'zoho.com': ZOHO_GLOBAL,
  'zohomail.com': ZOHO_GLOBAL,
  'zohomail.cn': ZOHO_CN,
  'yandex.com': YANDEX,
  'yandex.ru': YANDEX,
  'ya.ru': YANDEX,
  'gmx.com': GMX,
  'gmx.net': GMX,
  'gmx.de': GMX,
  'aol.com': AOL,
  'fastmail.com': FASTMAIL,
  'fastmail.fm': FASTMAIL,
  'tuta.com': TUTA,
  'tutanota.com': TUTA,
  'tuta.io': TUTA,
  'mail.com': MAIL_COM,
  'naver.com': NAVER
}

const EMAIL_PATTERN = /^[^\s@]+@[^\s@]+\.[^\s@]+$/

export function isValidRecoveryEmail(email: string): boolean {
  return EMAIL_PATTERN.test(email.trim())
}

export function resolveWebmailProvider(email: string, locale?: string): WebmailProvider | null {
  const normalized = email.trim().toLowerCase()
  const atIndex = normalized.lastIndexOf('@')
  if (atIndex <= 0 || atIndex === normalized.length - 1) {
    return null
  }
  const domain = normalized.slice(atIndex + 1)
  const entry = WEBMAIL_PROVIDERS[domain]
  if (!entry) {
    return null
  }
  const isEnglish = String(locale || '').toLowerCase().startsWith('en')
  return {
    name: isEnglish ? entry.nameEn : entry.nameZh,
    nameZh: entry.nameZh,
    nameEn: entry.nameEn,
    url: entry.url
  }
}

export type PasswordStrengthLevel = 0 | 1 | 2 | 3 | 4

export interface PasswordStrengthAssessment {
  level: PasswordStrengthLevel
  hasMinLength: boolean
  hasLetterAndDigit: boolean
  hasMixedCaseOrSymbol: boolean
  isLongEnoughForStrong: boolean
}

export function assessPasswordStrength(password: string): PasswordStrengthAssessment {
  const hasMinLength = password.length >= 6
  const hasLetter = /[a-zA-Z]/.test(password)
  const hasDigit = /\d/.test(password)
  const hasLetterAndDigit = hasLetter && hasDigit
  const hasMixedCase = /[a-z]/.test(password) && /[A-Z]/.test(password)
  const hasSymbol = /[^a-zA-Z0-9]/.test(password)
  const hasMixedCaseOrSymbol = hasMixedCase || hasSymbol
  const isLongEnoughForStrong = password.length >= 10

  if (!password) {
    return {
      level: 0,
      hasMinLength: false,
      hasLetterAndDigit: false,
      hasMixedCaseOrSymbol: false,
      isLongEnoughForStrong: false
    }
  }

  let score = 1
  if (hasMinLength && hasLetterAndDigit) score = 2
  if (password.length >= 8 && hasLetterAndDigit && hasMixedCaseOrSymbol) score = 3
  if (isLongEnoughForStrong && hasLetterAndDigit && hasMixedCase && hasSymbol) score = 4
  else if (password.length >= 12 && hasLetterAndDigit) score = Math.max(score, 3)

  if (!hasMinLength) {
    score = 1
  }

  return {
    level: score as PasswordStrengthLevel,
    hasMinLength,
    hasLetterAndDigit,
    hasMixedCaseOrSymbol,
    isLongEnoughForStrong
  }
}
