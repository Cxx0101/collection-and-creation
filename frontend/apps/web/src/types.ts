export type User = {
  id: number
  phone: string
  nickname: string
  avatarUrl?: string
  role: 'admin' | 'user'
  status: string
  credits: number
  frozenCredits: number
  totalRecharged: number
  totalConsumed: number
  createdAt?: string
  lastLoginAt?: string
}

export type PublicConfig = {
  registration: { enabled: boolean; smsRequired: boolean; giftCredits: number; contactAdmin: string }
  site: { name: string; logoUrl?: string; faviconUrl?: string }
  packages: CreditPackage[]
  models: ModelOption[]
  inspirationUpload?: InspirationUploadPolicy
  collection: { creditsPerPage: number; enabled: boolean; platformPricing?: Record<string, number> }
  payments: {
    alipayEnabled: boolean
    wechatEnabled: boolean
    alipayDirectEnabled?: boolean
    wechatDirectEnabled?: boolean
    fyepayEnabled?: boolean
    mockMode: boolean
    provider?: 'direct' | 'fyepay' | string
  }
}

export type InspirationUploadPolicy = {
  enabled: boolean
  title: string
  content: string
  version: string
  categories?: string[]
  maxImages: number
  maxImageMB: number
  maxVideoMB: number
}

export type CreditPackage = {
  id: number
  name: string
  badgeText: string
  description: string
  priceCents: number
  credits: number
  bonusCredits: number
  sortOrder: number
  enabled: boolean
}

export type ModelOption = {
  id: number | string
  providerId?: number
  provider: string
  providerName: string
  modelId: string
  displayName: string
  capability: 'image' | 'video' | 'understanding'
  unit: string
  credits: number
  credits480p?: number
  credits720p?: number
  credits1080p?: number
  supportsVideoRef?: boolean
  maxRefImages?: number
  value: string
  source?: 'platform' | 'custom'
}

export type ModelCatalog = { platform: ModelOption[]; custom: ModelOption[] }

export type Asset = {
  id: number
  jobId: number
  name: string
  kind: 'image' | 'video' | 'markdown' | string
  source: string
  size: string
  url: string
  objectKey?: string
  seed: number
  createdAt: string
}

export type ProductImage = { id?: number; name: string; url?: string; seed: number; sortOrder?: number }
export type Product = {
  id: number
  name: string
  description: string
  seed: number
  images: ProductImage[]
}

export type CollectionItem = {
  id: number
  batchId: number
  platform: 'douyin' | 'xiaohongshu' | 'tiktok' | string
  externalId: string
  title: string
  description?: string
  author: string
  heat: number
  metrics?: string
  contentType?: 'video' | 'image' | string
  duration?: number
  url: string
  coverUrl: string
  seed: number
  saved: boolean
  createdAt: string
}

export type CollectionBatch = {
  id: number
  platform: string
  keyword: string
  pages: number
  pagesFetched: number
  creditsCharged: number
  status: string
  itemCount: number
  mode: string
  contentType?: string
  publishedDays?: number
  errorMessage?: string
  updatedAt?: string
  createdAt: string
}

export type Skill = {
  id: number
  name: string
  description: string
  content: string
  builtin: boolean
}

export type Workflow = {
  id: number
  name: string
  schedule: string
  enabled: boolean
  configured: boolean
  config?: WorkflowConfig
  scheduleConfig?: WorkflowSchedule
  nextRunAt?: string
  estimatedCredits: number
  latestRun?: WorkflowRun
}

export type WorkflowConfig = {
  collection?: {
    platform: string
    keyword: string
    pages: number
    limit: number
    contentType: string
    days: number
  }
  generation?: WorkflowGeneration
}

export type WorkflowSchedule = { time?: string; weekday?: number; dateTime?: string; intervalMinutes?: number }
export type WorkflowTool = 'image' | 'video' | 'product' | 'article' | 'image_variation' | 'scene_variation' | 'pose_variation'
  | 'print_extract' | 'virtual_try_on' | 'apparel_set' | 'product_retouch' | 'clone_photo' | 'clone_video'
export type WorkflowGeneration = {
  tool?: WorkflowTool
  modelId: string
  prompt: string
  count: number
  duration?: number
  referenceIds?: number[]
  ratio?: string
  resolution?: string
  printBackground?: string
  sourceUrl?: string
  productId?: number
  targetPlatform?: string
}

export type WorkflowRun = {
  id: number
  workflowId: number
  trigger: 'manual' | 'schedule'
  status: 'queued' | 'running' | 'succeeded' | 'failed'
  stage: 'collect' | 'analyze' | 'generate'
  tool?: WorkflowTool
  studioJobId?: number
  createdAt: string
  completedAt?: string
  collectionId?: number
  collectionCount: number
  assetCount: number
  creditsUsed: number
  errorMessage?: string
}

export type CloneDraft = {
  id: number
  title: string
  sourceUrl: string
  platform: string
  status: string
  seed: number
  createdAt: string
}

export type UserProvider = {
  id: number
  provider: string
  displayName: string
  baseUrl: string
  models: string
  capability: string
  modelConfigs: UserProviderModel[]
  enabled: boolean
  hasApiKey: boolean
  hasSecretKey: boolean
}

export type UserProviderModel = {
  modelId: string
  displayName: string
  capability: string
}

export type RemoteModelOption = {
  id: string
  displayName?: string
  ownedBy?: string
  capability?: string
}

export type WechatAccount = {
  id: number
  accountName: string
  appId: string
  enabled: boolean
  hasSecret: boolean
}

export type PaymentOrder = {
  id: number
  orderNo: string
  packageName: string
  amountCents: number
  credits: number
  bonusCredits: number
  channel: 'alipay' | 'wechat'
  gateway?: 'direct' | 'fyepay' | 'mock' | string
  status: string
  payUrl?: string
  payMode?: 'qrcode' | 'redirect' | string
  qrCodeUrl?: string
  externalTradeNo?: string
  createdAt: string
  paidAt?: string
}

export type CreditTransaction = {
  id: number
  kind: string
  bizType: string
  bizId: string
  deltaAvailable: number
  deltaFrozen: number
  deltaConsumed: number
  balanceAfter: number
  note: string
  createdAt: string
}

export type StudioJob = {
  id: number
  tool: string
  toolName: string
  modelSource: string
  modelId: string
  userProviderId?: number
  modelLabel: string
  prompt: string
  params: string
  status: string
  creditsCharged: number
  creditsSettled?: boolean
  resultCount: number
  remoteTaskId?: string
  errorMessage?: string
  startedAt?: string
  completedAt?: string
  createdAt: string
}

export type StudioTool = {
  id: string
  group: 'base' | 'pod' | 'retouch'
  name: string
  tag: string
  desc: string
}

export type UploadSlot = { id: string; name: string; seed: number; url?: string; kind?: string }

export type StudioRouteState = {
  tool?: string
  prompt?: string
  references?: Asset[]
  videoMode?: 'omni_reference' | 'first_last_frame'
  modelValue?: string
}
