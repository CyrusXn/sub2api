import adminAccessKeys from './adminAccessKeys'
import mcp from './mcp'
import landing from './landing'
import common from './common'
import dashboard from './dashboard'
import channelMonitorV2 from './channelMonitorV2'
import batchImage from './batchImage'
import workspace from './workspace'
import modelQuality from './modelQuality'
import admin from './admin'
import misc from './misc'
import support from './support'

export default {
  adminAccessKeys,
  mcp,
  support,
  ...landing,
  ...common,
  ...dashboard,
  ...channelMonitorV2,
  ...batchImage,
  ...workspace,
  ...modelQuality,
  admin,
  ...misc,
}
