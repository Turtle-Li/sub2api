import { describe, expect, it } from 'vitest'

import enAdminAccounts from '../locales/en/admin/accounts'
import enAdminAudit from '../locales/en/admin/audit'
import enAdminChannels from '../locales/en/admin/channels'
import enAdminOps from '../locales/en/admin/ops'
import enAdminOverview from '../locales/en/admin/overview'
import enAdminPlugins from '../locales/en/admin/plugins'
import enAdminPromptAudit from '../locales/en/admin/promptAudit'
import enAdminResources from '../locales/en/admin/resources'
import enAdminSettings from '../locales/en/admin/settings'
import enBatchImage from '../locales/en/batchImage'
import enChannelMonitorV2 from '../locales/en/channelMonitorV2'
import enCommon from '../locales/en/common'
import enDashboard from '../locales/en/dashboard'
import {
  forkOverrideAdminModules as enForkOverrideAdminModules,
  forkOverrideRootModules as enForkOverrideRootModules,
  forkPureAdminModules as enForkPureAdminModules,
  forkPureRootModules as enForkPureRootModules
} from '../locales/en/fork'
import enLanding from '../locales/en/landing'
import enMisc from '../locales/en/misc'
import zhAdminAccounts from '../locales/zh/admin/accounts'
import zhAdminAudit from '../locales/zh/admin/audit'
import zhAdminChannels from '../locales/zh/admin/channels'
import zhAdminOps from '../locales/zh/admin/ops'
import zhAdminOverview from '../locales/zh/admin/overview'
import zhAdminPlugins from '../locales/zh/admin/plugins'
import zhAdminPromptAudit from '../locales/zh/admin/promptAudit'
import zhAdminResources from '../locales/zh/admin/resources'
import zhAdminSettings from '../locales/zh/admin/settings'
import zhBatchImage from '../locales/zh/batchImage'
import zhChannelMonitorV2 from '../locales/zh/channelMonitorV2'
import zhCommon from '../locales/zh/common'
import zhDashboard from '../locales/zh/dashboard'
import {
  forkOverrideAdminModules as zhForkOverrideAdminModules,
  forkOverrideRootModules as zhForkOverrideRootModules,
  forkPureAdminModules as zhForkPureAdminModules,
  forkPureRootModules as zhForkPureRootModules
} from '../locales/zh/fork'
import zhLanding from '../locales/zh/landing'
import zhMisc from '../locales/zh/misc'

// locales/{zh,en}/index.ts 与 admin/index.ts 及 fork/index.ts 使用对象展开聚合各域模块，
// 展开模块之间若出现同名顶层键会静默覆盖。本测试将该风险固化为显式失败。
type Modules = Record<string, Record<string, unknown>>

function collisions(modules: Modules): string[] {
  const seen = new Map<string, string>()
  const out: string[] = []
  for (const [name, mod] of Object.entries(modules)) {
    for (const key of Object.keys(mod)) {
      const prev = seen.get(key)
      if (prev) {
        out.push(`"${key}" in both ${prev} and ${name}`)
      } else {
        seen.set(key, name)
      }
    }
  }
  return out
}

const roots: Record<string, Modules> = {
  zh: {
    landing: zhLanding,
    common: zhCommon,
    dashboard: zhDashboard,
    channelMonitorV2: zhChannelMonitorV2,
    batchImage: zhBatchImage,
    misc: zhMisc
  },
  en: {
    landing: enLanding,
    common: enCommon,
    dashboard: enDashboard,
    channelMonitorV2: enChannelMonitorV2,
    batchImage: enBatchImage,
    misc: enMisc
  }
}

const admins: Record<string, Modules> = {
  zh: {
    overview: zhAdminOverview,
    channels: zhAdminChannels,
    accounts: zhAdminAccounts,
    resources: zhAdminResources,
    ops: zhAdminOps,
    settings: zhAdminSettings,
    audit: zhAdminAudit,
    promptAudit: zhAdminPromptAudit,
    plugins: zhAdminPlugins
  },
  en: {
    overview: enAdminOverview,
    channels: enAdminChannels,
    accounts: enAdminAccounts,
    resources: enAdminResources,
    ops: enAdminOps,
    settings: enAdminSettings,
    audit: enAdminAudit,
    promptAudit: enAdminPromptAudit,
    plugins: enAdminPlugins
  }
}

const forkRoots: Record<string, Modules> = {
  zh: {
    ...zhForkPureRootModules,
    ...Object.fromEntries(
      Object.entries(zhForkOverrideRootModules).map(([name, mod]) => [`override/${name}`, mod])
    )
  },
  en: {
    ...enForkPureRootModules,
    ...Object.fromEntries(
      Object.entries(enForkOverrideRootModules).map(([name, mod]) => [`override/${name}`, mod])
    )
  }
}

const forkAdmins: Record<string, Modules> = {
  zh: {
    ...zhForkPureAdminModules,
    ...Object.fromEntries(
      Object.entries(zhForkOverrideAdminModules).map(([name, mod]) => [`override/admin/${name}`, mod])
    )
  },
  en: {
    ...enForkPureAdminModules,
    ...Object.fromEntries(
      Object.entries(enForkOverrideAdminModules).map(([name, mod]) => [`override/admin/${name}`, mod])
    )
  }
}

const pureForkRoots: Record<string, Modules> = {
  zh: { ...zhForkPureRootModules },
  en: { ...enForkPureRootModules }
}

const pureForkAdmins: Record<string, Modules> = {
  zh: { ...zhForkPureAdminModules },
  en: { ...enForkPureAdminModules }
}

describe.each(Object.keys(roots))('locale %s spread assembly', (locale) => {
  it('root modules have no overlapping top-level keys', () => {
    expect(collisions(roots[locale])).toEqual([])
  })

  it('root modules do not shadow the explicit "admin" namespace', () => {
    for (const [name, mod] of Object.entries(roots[locale])) {
      expect(Object.keys(mod), `module ${name} must not define "admin"`).not.toContain('admin')
    }
  })

  it('admin modules have no overlapping top-level keys', () => {
    expect(collisions(admins[locale])).toEqual([])
  })

  it('fork root modules and overrides have no overlapping top-level keys', () => {
    expect(collisions(forkRoots[locale])).toEqual([])
  })

  it('fork root modules and overrides do not shadow the explicit "admin" namespace', () => {
    for (const [name, mod] of Object.entries(forkRoots[locale])) {
      expect(Object.keys(mod), `fork module ${name} must not define "admin"`).not.toContain('admin')
    }
  })

  it('fork admin modules and overrides have no overlapping top-level keys', () => {
    expect(collisions(forkAdmins[locale])).toEqual([])
  })

  it('pure fork modules do not collide with upstream top-level keys', () => {
    expect(
      collisions({
        ...roots[locale],
        ...Object.fromEntries(
          Object.entries(pureForkRoots[locale]).map(([name, mod]) => [`fork/${name}`, mod])
        )
      })
    ).toEqual([])
    expect(
      collisions({
        ...admins[locale],
        ...Object.fromEntries(
          Object.entries(pureForkAdmins[locale]).map(([name, mod]) => [`fork/admin/${name}`, mod])
        )
      })
    ).toEqual([])
  })
})
