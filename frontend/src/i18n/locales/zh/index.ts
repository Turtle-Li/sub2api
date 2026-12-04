import adminAccessKeys from './adminAccessKeys'
import mcp from './mcp'
import landing from './landing'
import common from './common'
import dashboard from './dashboard'
import channelMonitorV2 from './channelMonitorV2'
import batchImage from './batchImage'
import admin from './admin'
import misc from './misc'
import { mergeForkLocale } from '../forkMerge'
import { forkAdditive, forkAllowedOverrides, forkRemovedKeys } from './fork'

export const upstreamLocale = {
  adminAccessKeys,
  mcp,
  ...landing,
  ...common,
  ...dashboard,
  ...channelMonitorV2,
  ...batchImage,
  admin,
  ...misc,
}

export default mergeForkLocale(upstreamLocale, forkAdditive, forkAllowedOverrides, forkRemovedKeys)
