import overview from './overview'
import channels from './channels'
import accounts from './accounts'
import resources from './resources'
import ops from './ops'
import settings from './settings'
import audit from './audit'
import promptAudit from './promptAudit'
import plugins from './plugins'
import modelTrace from './modelTrace'
import paidFallback from './paidFallback'
import pricingLookup from './pricingLookup'
import imageModels from './imageModels'
import dispatchMonitor from './dispatchMonitor'

export default {
  ...overview,
  ...channels,
  ...accounts,
  ...resources,
  ...ops,
  ...settings,
  ...audit,
  ...promptAudit,
  ...plugins,
  ...modelTrace,
  ...paidFallback,
  ...pricingLookup,
  ...imageModels,
  ...dispatchMonitor,
}
