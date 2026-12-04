import adminAccessKeys from './adminAccessKeys'
import mcp from './mcp'
import membership from './membership'
import rewards from './rewards'
import team from './team'
import playground from './playground'
import landing from './landing'
import common from './common'
import dashboard from './dashboard'
import channelMonitorV3 from './channelMonitorV3'
import channelMonitorV2 from './channelMonitorV2'
import batchImage from './batchImage'
import admin from './admin'
import misc from './misc'

export default {
  adminAccessKeys,
  mcp,
  membership,
  rewards,
  team,
  playground,
  ...landing,
  ...common,
  ...dashboard,
  ...channelMonitorV2,
  ...channelMonitorV3,
  ...batchImage,
  admin,
  ...misc,
}
