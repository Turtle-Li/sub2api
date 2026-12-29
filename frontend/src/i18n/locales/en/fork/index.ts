import { forkAllowedOverrides, forkRemovedKeys } from '../../forkManifest'
import membership from './membership'
import rewards from './rewards'
import team from './team'
import playground from './playground'
import gallery from './gallery'
import cli from './cli'
import channelMonitorV3 from './channelMonitorV3'
import modelPlazaMedia from './modelPlazaMedia'
import modelCatalog from './modelCatalog'
import videoBreakdown from './videoBreakdown'
import dispatchMonitor from './admin/dispatchMonitor'
import bundles from './admin/bundles'
import imageModels from './admin/imageModels'
import modelTrace from './admin/modelTrace'
import paidFallback from './admin/paidFallback'
import pricingLookup from './admin/pricingLookup'
import overrideCommon from './overrides/common'
import overrideDashboard from './overrides/dashboard'
import overrideBatchImage from './overrides/batchImage'
import overrideMisc from './overrides/misc'
import overrideAdminAccounts from './overrides/admin/accounts'
import overrideAdminChannels from './overrides/admin/channels'
import overrideAdminOps from './overrides/admin/ops'
import overrideAdminOverview from './overrides/admin/overview'
import overrideAdminResources from './overrides/admin/resources'
import overrideAdminSettings from './overrides/admin/settings'

export const forkPureRootModules = {
  membership: { membership },
  rewards: { rewards },
  team: { team },
  playground: { playground },
  gallery: { gallery },
  cli: { cli },
  channelMonitorV3,
  modelPlazaMedia: { modelPlazaMedia },
  modelCatalog: { modelCatalog },
  videoBreakdown: { videoBreakdown },
} as const

export const forkOverrideRootModules = {
  common: overrideCommon,
  dashboard: overrideDashboard,
  batchImage: overrideBatchImage,
  misc: overrideMisc,
} as const

export const forkPureAdminModules = {
  modelTrace,
  paidFallback,
  pricingLookup,
  imageModels,
  dispatchMonitor,
  bundles,
} as const

export const forkOverrideAdminModules = {
  accounts: overrideAdminAccounts,
  channels: overrideAdminChannels,
  ops: overrideAdminOps,
  overview: overrideAdminOverview,
  resources: overrideAdminResources,
  settings: overrideAdminSettings,
} as const

export const forkAdditive = {
  membership,
  rewards,
  team,
  playground,
  gallery,
  cli,
  ...channelMonitorV3,
  modelPlazaMedia,
  modelCatalog,
  videoBreakdown,
  ...overrideCommon,
  ...overrideDashboard,
  ...overrideBatchImage,
  ...overrideMisc,
  admin: {
    ...modelTrace,
    ...paidFallback,
    ...pricingLookup,
    ...imageModels,
    ...dispatchMonitor,
    ...bundles,
    ...overrideAdminOverview,
    ...overrideAdminChannels,
    ...overrideAdminAccounts,
    ...overrideAdminResources,
    ...overrideAdminOps,
    ...overrideAdminSettings,
  },
}

export { forkAllowedOverrides, forkRemovedKeys }
