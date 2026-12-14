import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Link, useLocation, useNavigate } from 'react-router-dom'
import { ApiError, api, del, post, put } from '../api'
import { useApp } from '../AppContext'
import { Artwork } from '../Artwork'
import { ConfirmModal, EmptyState, Modal } from '../components'
import { UploadIcon } from '../icons'
import { Select } from '../Select'
import type { Asset, CloneDraft, CollectionItem, ModelCatalog, ModelOption, Product, StudioJob } from '../types'
import { PLATFORM_LABELS, parseJobParams, type CloneMode } from './CloneHistory'

const MAX_PRODUCT_IMAGES = 8
const MAX_PRODUCT_IMAGE_BYTES = 20 * 1024 * 1024
const PRODUCT_IMAGE_ACCEPT = '.jpg,.jpeg,.png,.webp,.gif'

type Scene = {
  index: number
  time: string
  start?: number
  end?: number
  title: string
  description: string
  prompt: string
  camera?: string
  layout?: string
  shootingSetup?: string
  lighting?: string
  textLayout?: string
  aiKeywords?: string
  production?: string
  onscreenText?: string
  sourceFrameKey?: string
  sourceFrameUrl?: string
}

type AnalyzeResult = {
  version?: number
  jobId?: number
  sourceTitle?: string
  targetPlatform?: string
  photoStrategy?: {
    hook: string
    storyStructure: string
    emotion: string
    visualMechanism: string
    cover: { headline: string; subhead?: string; layout: string }
    pendingItems?: string[]
  }
  title: string
  platform: string
  mode: CloneMode
  summary?: string
  scenes: Scene[]
  copywriting: string[]
  captionTitle?: string
  captionBody?: string
  modelNote: string
  analyzedWithVideo?: boolean
  sourceVideoKey?: string
  sourceDuration?: number
  sampledFrameCount?: number
  sourceImageKeys?: string[]
  sourceImageUrls?: string[]
  sourceImageCount?: number
  productRefCount?: number
  titleVariants?: string[]
  tags?: string[]
  keywords?: string[]
  interaction?: string
}

type AnalyzeJobParams = {
  sourceUrl?: string
  platform?: string
  mode?: CloneMode
  title?: string
  summary?: string
  referenceText?: string
  targetBrief?: string
  product?: string
  productId?: number
  assetId?: number
  photoAssetIds?: number[]
  targetPlatform?: string
  imageCount?: number
  result?: AnalyzeResult
}

type AnalyzeJobDetail = {
  job: StudioJob
  params: AnalyzeJobParams | null
}

type AnalyzeJobResponse = {
  job: StudioJob
  user: { credits: number }
  creditsCharged: number
}

type CloneWorkbenchSnapshot = {
  version: 1
  mode: CloneMode
  step: number
  sourceUrl: string
  sourceTitleHint: string
  referenceText: string
  targetBrief: string
  photoAssetIds: number[]
  sourceAsset: Pick<Asset, 'id' | 'name'> | null
  productId: number | null
  modelValue: string
  preserveSourceAudio: boolean
  generateAudio: boolean
  videoDuration: number
  videoRatio: string
  videoResolution: string
  photoPlatform: string
  photoCount: number
  scenes: Scene[]
  analysis: AnalyzeResult | null
  draftTitle: string
  pendingAnalysis: boolean
  analyzeJobId: number | null
}

const CLONE_WORKBENCH_KEY_PREFIX = '{{SECRET_6dfeyf69}}'

function cloneWorkbenchKey(userId?: number) {
  return `${CLONE_WORKBENCH_KEY_PREFIX}.${userId ?? 'anon'}`
}

function readCloneWorkbench(userId?: number): CloneWorkbenchSnapshot | null {
  try {
    const raw = sessionStorage.getItem(cloneWorkbenchKey(userId))
    if (!raw) return null
    const parsed = JSON.parse(raw) as Partial<CloneWorkbenchSnapshot>
    if (parsed.version !== 1) return null
    const mode: CloneMode = parsed.mode === 'photo' ? 'photo' : 'video'
    const scenes = Array.isArray(parsed.scenes) ? parsed.scenes : []
    const analysis = parsed.analysis && Array.isArray(parsed.analysis.scenes) ? parsed.analysis : null
    const requestedStep = parsed.step === 3 || parsed.step === 2 ? parsed.step : 1
    const step = requestedStep === 3 && (!analysis || !scenes.length) ? 2 : requestedStep
    return {
      version: 1,
      mode,
      step,
      sourceUrl: typeof parsed.sourceUrl === 'string' ? parsed.sourceUrl : '',
      sourceTitleHint: typeof parsed.sourceTitleHint === 'string' ? parsed.sourceTitleHint : '',
      referenceText: typeof parsed.referenceText === 'string' ? parsed.referenceText : '',
      targetBrief: typeof parsed.targetBrief === 'string' ? parsed.targetBrief : '',
      photoAssetIds: Array.isArray(parsed.photoAssetIds) ? parsed.photoAssetIds.filter((id) => Number.isInteger(id) && id > 0).slice(0, 4) : [],
      sourceAsset: parsed.sourceAsset && typeof parsed.sourceAsset.id === 'number' ? parsed.sourceAsset : null,
      productId: typeof parsed.productId === 'number' ? parsed.productId : null,
      modelValue: typeof parsed.modelValue === 'string' ? parsed.modelValue : '',
      preserveSourceAudio: parsed.preserveSourceAudio === true,
      generateAudio: parsed.generateAudio === true,
      videoDuration: typeof parsed.videoDuration === 'number' ? parsed.videoDuration : 10,
      videoRatio: typeof parsed.videoRatio === 'string' ? parsed.videoRatio : '9:16',
      videoResolution: typeof parsed.videoResolution === 'string' ? parsed.videoResolution : '720p',
      photoPlatform: typeof parsed.photoPlatform === 'string' ? parsed.photoPlatform : 'xiaohongshu',
      photoCount: typeof parsed.photoCount === 'number' ? parsed.photoCount : 0,
      scenes,
      analysis,
      draftTitle: typeof parsed.draftTitle === 'string' ? parsed.draftTitle : '',
      pendingAnalysis: Boolean(parsed.pendingAnalysis),
      analyzeJobId: typeof parsed.analyzeJobId === 'number' ? parsed.analyzeJobId : null,
    }
  } catch {
    return null
  }
}

function guessPlatform(url: string) {
  const value = url.toLowerCase()
  if (value.includes('xiaohongshu') || value.includes('xhslink')) return 'xiaohongshu'
  if (value.includes('tiktok')) return 'tiktok'
  return 'douyin'
}

function extractHttpUrl(value: string) {
  const match = value.match(/https?:\/\/[^\s]+/i)
  if (!match) return ''
  return match[0].replace(/["'“”‘’)\]}】>,，。；;！!？?]+$/, '')
}

function normalizeSourceUrl(value: string) {
  return value.trim().split('?')[0].split('#')[0].replace(/\/+$/, '').toLowerCase()
}

function findCollectionSource(items: CollectionItem[], sourceUrl: string) {
  const target = normalizeSourceUrl(sourceUrl)
  if (!target) return null
  return (
    items.find((item) => {
      if (item.externalId && sourceUrl.includes(item.externalId)) return true
      const itemUrl = normalizeSourceUrl(item.url || '')
      return Boolean(itemUrl && (itemUrl === target || itemUrl.includes(target) || target.includes(itemUrl)))
    }) || null
  )
}

function jobStatusLabel(status: string) {
  return (
    {
      running: '运行中',
      queued: '排队中',
      waiting_for_user: '待确认',
      succeeded: '已成功',
      failed: '已失败',
      cancelled: '已取消',
    }[status] || status
  )
}

function jobBadgeClass(status: string) {
  return status === 'succeeded' ? 'badge-success' : status === 'failed' ? 'badge-danger' : 'badge-warning'
}

function modelLabel(model: ModelOption) {
  if (model.source === 'custom') return `自有接口 · ${model.displayName}（0 积分）`
  return `${model.providerName} ${model.displayName}（${model.credits} 积分/${model.unit}）`
}

export default function ClonePage() {
  const { key, state } = useLocation()
  const incoming = state as { analyzeJobId?: number; sourceUrl?: string; reuseRecord?: boolean } | null
  return <CloneWorkbench key={incoming?.analyzeJobId || (incoming?.sourceUrl && !incoming.reuseRecord) ? key : 'workbench'} />
}

function CloneWorkbench() {
  const { toast, refreshUser, user } = useApp()
  const location = useLocation()
  const navigate = useNavigate()
  const incoming = (location.state || {}) as {
    sourceUrl?: string
    sourceTitle?: string
    sourcePlatform?: string
    mode?: CloneMode
    analyzeJobId?: number
    reuseRecord?: boolean
    productId?: number | null
  }

  const saved = useMemo(() => {
    const restored = readCloneWorkbench(user?.id)
    if (!restored) return null
    if (incoming.analyzeJobId || incoming.reuseRecord) return null
    if (incoming.sourceUrl && restored.sourceUrl !== incoming.sourceUrl) return null
    return restored
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  const initialAnalyzeJobId = incoming.analyzeJobId ?? saved?.analyzeJobId ?? null
  const initialAnalyzing = Boolean(incoming.analyzeJobId || (saved?.pendingAnalysis && saved?.analyzeJobId))
  const [mode, setMode] = useState<CloneMode>(saved?.mode ?? (incoming.mode === 'photo' ? 'photo' : 'video'))
  const [step, setStep] = useState(incoming.analyzeJobId || incoming.reuseRecord ? 2 : (saved?.step ?? 1))
  const [sourceUrl, setSourceUrl] = useState(saved?.sourceUrl || incoming.sourceUrl || '')
  const [sourceTitleHint, setSourceTitleHint] = useState(saved?.sourceTitleHint || incoming.sourceTitle || '')
  const [referenceText, setReferenceText] = useState(saved?.referenceText ?? '')
  const [targetBrief, setTargetBrief] = useState(saved?.targetBrief ?? '')
  const [photoAssetIds, setPhotoAssetIds] = useState<number[]>(saved?.photoAssetIds ?? [])
  const [photoAssets, setPhotoAssets] = useState<Asset[]>([])
  const [photoAssetsOpen, setPhotoAssetsOpen] = useState(false)
  const [photoAssetsLoading, setPhotoAssetsLoading] = useState(false)
  const [sourceAsset, setSourceAsset] = useState<Pick<Asset, 'id' | 'name'> | null>(saved?.sourceAsset ?? null)
  const [uploadingSource, setUploadingSource] = useState(false)
  const [products, setProducts] = useState<Product[]>([])
  const [collectionItems, setCollectionItems] = useState<CollectionItem[]>([])
  const [productId, setProductId] = useState<number | null>(incoming.reuseRecord ? incoming.productId ?? null : saved?.productId ?? null)
  const [catalog, setCatalog] = useState<ModelCatalog>({ platform: [], custom: [] })
  const [modelValue, setModelValue] = useState(saved?.modelValue || '')
  const [drafts, setDrafts] = useState<CloneDraft[]>([])
  const [analyzeCloneJobs, setAnalyzeCloneJobs] = useState<StudioJob[]>([])
  const [jobsLoading, setJobsLoading] = useState(false)
  const [draftsOpen, setDraftsOpen] = useState(false)
  const [scenes, setScenes] = useState<Scene[]>(saved?.scenes ?? [])
  const [analysis, setAnalysis] = useState<AnalyzeResult | null>(saved?.analysis ?? null)
  const [analyzing, setAnalyzing] = useState(initialAnalyzing)
  const [pendingAnalysis, setPendingAnalysis] = useState(initialAnalyzing)
  const [analyzeJobId, setAnalyzeJobId] = useState<number | null>(initialAnalyzeJobId)
  const [ready, setReady] = useState(false)
  const resumeAnalysis = useRef(Boolean(saved?.pendingAnalysis && !saved?.analyzeJobId))
  const keepUnboundProduct = useRef(Boolean(incoming.analyzeJobId || incoming.reuseRecord) || Boolean(saved && saved.productId === null))
  const [rendering, setRendering] = useState(false)
  const [renderJobs, setRenderJobs] = useState<StudioJob[]>([])
  const [preserveSourceAudio, setPreserveSourceAudio] = useState(saved?.preserveSourceAudio ?? false)
  const [generateAudio, setGenerateAudio] = useState(saved?.generateAudio ?? false)
  const [videoDuration, setVideoDuration] = useState(saved?.videoDuration ?? 10)
  const [videoRatio, setVideoRatio] = useState(saved?.videoRatio ?? '9:16')
  const [videoResolution, setVideoResolution] = useState(saved?.videoResolution ?? '720p')
  const [photoPlatform, setPhotoPlatform] = useState(saved?.photoPlatform ?? 'xiaohongshu')
  const [photoCount, setPhotoCount] = useState(saved?.photoCount ?? 0)
  const [previewOpen, setPreviewOpen] = useState(false)
  const [deleteDraft, setDeleteDraft] = useState<CloneDraft | null>(null)
  const [renameTarget, setRenameTarget] = useState<CloneDraft | null>(null)
  const [renameTitle, setRenameTitle] = useState('')
  const [confirmDraftLoad, setConfirmDraftLoad] = useState<CloneDraft | null>(null)
  const [draftTitle, setDraftTitle] = useState(saved?.draftTitle || '')
  const [productOpen, setProductOpen] = useState(false)
  const [savingProduct, setSavingProduct] = useState(false)
  const [productForm, setProductForm] = useState({ name: '', description: '', seed: 0 })
  const [productImages, setProductImages] = useState<Asset[]>([])
  const [uploadingProductImages, setUploadingProductImages] = useState(false)
  const productBusy = savingProduct || uploadingProductImages

  const selectedProduct =
    productId === null ? null : products.find((product) => product.id === productId) || products[0] || null
  const effectiveSourceUrl = extractHttpUrl(sourceUrl)
  const hasSource = !!effectiveSourceUrl || (mode === 'video'
    ? !!sourceAsset
    : !!referenceText.trim() || !!selectedProduct || photoAssetIds.length > 0)
  const canRender = analysis?.version === 2 && !!analysis.jobId && analysis.mode === mode && scenes.length > 0
  const submittedRenderJob = useMemo(() => renderJobs.find((job) => {
    if (job.tool !== `clone_${mode}` || !analysis?.jobId) return false
    if (!['queued', 'running', 'waiting_for_user', 'succeeded'].includes(job.status)) return false
    return parseJobParams(job.params).analysisJobId === analysis.jobId
  }), [analysis?.jobId, mode, renderJobs])
  const capability = mode === 'video' ? 'video' : 'image'
  const candidates = useMemo(
    () => [...catalog.platform, ...catalog.custom].filter((model) => model.capability === capability &&
      (capability !== 'video' || ['ark', 'volcengine', 'volc', 'doubao', 'seedream'].includes(model.provider.toLowerCase()))),
    [catalog, capability],
  )
  const selectedModel = candidates.find((model) => model.value === modelValue) || candidates[0]
  const videoMaxDuration = selectedModel?.modelId.toLowerCase().includes('seedance-2-5') ? 30 : 15
  const effectiveVideoDuration = Math.min(videoDuration, videoMaxDuration)
  const videoResolutions = /seedance-2-0-(fast|mini)/i.test(selectedModel?.modelId || '') ? ['480p', '720p'] : ['480p', '720p', '1080p']
  const effectiveVideoResolution = videoResolutions.includes(videoResolution) ? videoResolution : '720p'
  const videoCredits = (effectiveVideoResolution === '480p' ? selectedModel?.credits480p :
    effectiveVideoResolution === '1080p' ? selectedModel?.credits1080p : selectedModel?.credits720p) || selectedModel?.credits || 0

  const load = useCallback(async () => {
    try {
      const [productList, catalogData, draftList, itemList, jobList] = await Promise.all([
        api<Product[]>('/products'),
        api<ModelCatalog>('/models/catalog'),
        api<CloneDraft[]>('/clone/drafts'),
        api<CollectionItem[]>('/collection/items').catch(() => [] as CollectionItem[]),
        api<StudioJob[]>('/studio/jobs').catch(() => [] as StudioJob[]),
      ])
      setProducts(productList)
      setCatalog(catalogData)
      setDrafts(draftList)
      setCollectionItems(itemList)
      setAnalyzeCloneJobs(jobList.filter((job) => job.tool === 'clone_analyze'))
      setRenderJobs(jobList.filter((job) => job.tool === 'clone_photo' || job.tool === 'clone_video'))
      setProductId((current) => {
        if (productList.some((row) => row.id === current)) return current
        return keepUnboundProduct.current ? null : productList[0]?.id ?? null
      })
    } catch (error) {
      toast(error instanceof Error ? error.message : '复刻数据加载失败', 'error')
    } finally {
      setReady(true)
    }
  }, [toast])

  useEffect(() => {
    const refreshModels = () => {
      void api<ModelCatalog>('/models/catalog').then(setCatalog).catch(() => {})
    }
    window.addEventListener('sparkstudio:models-updated', refreshModels)
    return () => window.removeEventListener('sparkstudio:models-updated', refreshModels)
  }, [])

  useEffect(() => {
    if (incoming.reuseRecord) {
      navigate(location.pathname, { replace: true, state: { sourcePlatform: incoming.sourcePlatform } })
    }
  }, [incoming.reuseRecord, incoming.sourcePlatform, location.pathname, navigate])

  useEffect(() => {
    void load()
    // Load each module only once on entry. Selection is preserved locally.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  useEffect(() => {
    if (!ready) return
    if (!candidates.length) {
      setModelValue('')
      return
    }
    if (!candidates.some((model) => model.value === modelValue)) {
      setModelValue(candidates[0].value)
    }
  }, [candidates, modelValue, ready])

  useEffect(() => {
    if (!analyzing) return
    const guard = (event: BeforeUnloadEvent) => {
      event.preventDefault()
      event.returnValue = ''
    }
    window.addEventListener('beforeunload', guard)
    return () => window.removeEventListener('beforeunload', guard)
  }, [analyzing])

  useEffect(() => {
    const timer = window.setTimeout(() => {
      const snapshot: CloneWorkbenchSnapshot = {
        version: 1,
        mode,
        step,
        sourceUrl,
        sourceTitleHint,
        referenceText,
        targetBrief,
        photoAssetIds,
        sourceAsset,
        productId,
        modelValue,
        preserveSourceAudio,
        generateAudio,
        videoDuration,
        videoRatio,
        videoResolution,
        photoPlatform,
        photoCount,
        scenes,
        analysis,
        draftTitle,
        pendingAnalysis,
        analyzeJobId,
      }
      try {
        sessionStorage.setItem(cloneWorkbenchKey(user?.id), JSON.stringify(snapshot))
      } catch {
        // Session storage can be unavailable in private mode; parsing still works without restore.
      }
    }, 400)
    return () => window.clearTimeout(timer)
  }, [
    analysis,
    analyzeJobId,
    draftTitle,
    generateAudio,
    mode,
    modelValue,
    pendingAnalysis,
    photoAssetIds,
    photoCount,
    photoPlatform,
    preserveSourceAudio,
    productId,
    referenceText,
    scenes,
    sourceAsset,
    sourceTitleHint,
    sourceUrl,
    step,
    targetBrief,
    user?.id,
    videoDuration,
    videoRatio,
    videoResolution,
  ])

  const sourceTitle = sourceTitleHint || (mode === 'video' && sourceAsset?.name) ||
    (effectiveSourceUrl ? '已粘贴的原帖链接' : referenceText.trim() ? '手动提供的文案' : '未提供原帖')
  const platform = incoming.sourcePlatform || guessPlatform(effectiveSourceUrl)
  const sourceCoverUrl = useMemo(
    () => findCollectionSource(collectionItems, effectiveSourceUrl)?.coverUrl || '',
    [collectionItems, effectiveSourceUrl],
  )
  const photoPreviewItems = useMemo(() => {
    const items: { key: string; url: string; label: string; sublabel: string; seed: number }[] = []
    const seen = new Set<string>()
    for (const [index, imageUrl] of (analysis?.sourceImageUrls || []).entries()) {
      if (!imageUrl || seen.has(imageUrl) || items.length >= 3) continue
      seen.add(imageUrl)
      items.push({
        key: `source-${index}`,
        url: imageUrl,
        label: index === 0 ? '原帖封面' : `原帖参考 ${index + 1}`,
        sublabel: PLATFORM_LABELS[platform] || '原内容',
        seed: index,
      })
    }
    if (!items.length && sourceCoverUrl && !seen.has(sourceCoverUrl)) {
      items.push({
        key: 'source-cover',
        url: sourceCoverUrl,
        label: '原帖封面',
        sublabel: PLATFORM_LABELS[platform] || '原内容',
        seed: analysis?.scenes[0]?.index || 0,
      })
    }
    for (const [index, image] of (selectedProduct?.images || []).entries()) {
      if (!image.url || seen.has(image.url)) continue
      seen.add(image.url)
      items.push({
        key: `product-${image.id ?? index}`,
        url: image.url,
        label: index === 0 ? '商品主图' : `商品参考 ${index + 1}`,
        sublabel: selectedProduct?.name || '商品素材',
        seed: image.seed,
      })
    }
    return items.slice(0, 6)
  }, [analysis?.scenes, analysis?.sourceImageUrls, platform, selectedProduct, sourceCoverUrl])
  const openSourceLink = () => {
    if (!extractHttpUrl(effectiveSourceUrl)) {
      toast('请先粘贴有效的原链接', 'error')
      return
    }
    window.open(effectiveSourceUrl, '_blank', 'noopener,noreferrer')
  }

  const uploadProductImages = async (files: File[]) => {
    if (productBusy || !files.length) return
    if (productImages.length + files.length > MAX_PRODUCT_IMAGES) {
      toast(`最多添加 ${MAX_PRODUCT_IMAGES} 张商品参考图，本次还可选择 ${MAX_PRODUCT_IMAGES - productImages.length} 张`, 'error')
      return
    }
    const oversized = files.find((file) => file.size > MAX_PRODUCT_IMAGE_BYTES)
    if (oversized) {
      toast(`「${oversized.name}」超过 20 MB，请压缩后再上传`, 'error')
      return
    }
    const unsupported = files.find((file) => !/\.(jpe?g|png|webp|gif)$/i.test(file.name))
    if (unsupported) {
      toast(`「${unsupported.name}」格式不支持，请选择 JPG、PNG、WebP 或 GIF`, 'error')
      return
    }
    setUploadingProductImages(true)
    try {
      for (const file of files) {
        const form = new FormData()
        form.append('file', file)
        const image = await api<Asset>('/assets/upload', { method: 'POST', body: form })
        setProductImages((current) => [...current, image])
      }
    } catch (error) {
      toast(error instanceof Error ? error.message : '商品参考图上传失败', 'error')
    } finally {
      setUploadingProductImages(false)
    }
  }

  const createProduct = async () => {
    if (productBusy) return
    if (!productForm.name.trim()) {
      toast('请输入商品名称', 'error')
      return
    }
    setSavingProduct(true)
    try {
      const row = await post<Product>('/products', {
        name: productForm.name.trim(),
        description: productForm.description.trim(),
        seed: productForm.seed,
        images: productImages.map(({ name, url, seed }) => ({ name, url, seed })),
      })
      setProducts((current) => [row, ...current])
      setProductId(row.id)
      setAnalysis(null)
      setProductOpen(false)
      setProductForm({ name: '', description: '', seed: 0 })
      setProductImages([])
      toast('商品已创建并选中', 'success')
    } catch (error) {
      toast(error instanceof Error ? error.message : '商品创建失败', 'error')
    } finally {
      setSavingProduct(false)
    }
  }

  const hydrateAnalyzeRequest = useCallback((params: AnalyzeJobParams | null) => {
    if (!params) return
    if (typeof params.sourceUrl === 'string' && params.sourceUrl.trim()) setSourceUrl(params.sourceUrl)
    if (params.mode === 'video' || params.mode === 'photo') setMode(params.mode)
    if (typeof params.productId === 'number') setProductId(params.productId > 0 ? params.productId : null)
    if (params.mode === 'photo') {
      setReferenceText(params.referenceText ?? params.summary ?? '')
      setTargetBrief(params.targetBrief ?? '')
      setPhotoAssetIds(params.photoAssetIds ?? [])
      setPhotoPlatform(params.targetPlatform || 'xiaohongshu')
      setPhotoCount(params.imageCount || 0)
    } else if (params.mode === 'video') {
      setSourceAsset(params.assetId ? { id: params.assetId, name: params.title || '已上传原视频' } : null)
    }
    if (typeof params.title === 'string' && params.title.trim()) setSourceTitleHint(params.title)
  }, [])

  const applyAnalyzeResult = useCallback(
    (data: AnalyzeResult, jobId: number, productName?: string) => {
      const resultMode: CloneMode = data.mode === 'photo' ? 'photo' : 'video'
      setMode(resultMode)
      setScenes(data.scenes)
      setAnalysis({ ...data, mode: resultMode, jobId })
      setDraftTitle(`${productName || selectedProduct?.name || data.title || sourceTitle} · ${resultMode === 'video' ? '视频' : '图文'}复刻`)
      setStep(3)
      setPendingAnalysis(false)
      setAnalyzing(false)
      setAnalyzeJobId(null)
    },
    [selectedProduct?.name, sourceTitle],
  )

  const uploadOriginalVideo = async (file: File) => {
    if (file.size > 200 * 1024 * 1024) {
      toast('单个原视频不能超过 200 MB', 'error')
      return
    }
    const form = new FormData()
    form.append('file', file)
    setUploadingSource(true)
    try {
      const asset = await api<Asset>('/assets/upload', { method: 'POST', body: form })
      setSourceAsset({ id: asset.id, name: asset.name })
      setSourceTitleHint('')
      setAnalysis(null)
    } catch (reason) {
      toast(reason instanceof Error ? reason.message : '原视频上传失败', 'error')
    } finally {
      setUploadingSource(false)
    }
  }

  const analyze = async () => {
    if (!hasSource) {
      toast(mode === 'video' ? '请粘贴公开作品链接或上传原视频' : '请粘贴原帖链接或提供参考文案、商品素材', 'error')
      return
    }
    if (analyzing) return
    setAnalyzing(true)
    setPendingAnalysis(true)
    try {
      const data = await post<AnalyzeJobResponse>('/clone/analyze', {
        sourceUrl: effectiveSourceUrl,
        platform,
        mode,
        title: sourceTitleHint || (mode === 'video' ? sourceAsset?.name : '') || '',
        referenceText: mode === 'photo' ? referenceText.trim() : undefined,
        targetBrief: mode === 'photo' ? targetBrief.trim() : undefined,
        photoAssetIds: mode === 'photo' ? photoAssetIds : undefined,
        targetPlatform: mode === 'photo' ? photoPlatform : undefined,
        imageCount: mode === 'photo' ? photoCount : undefined,
        assetId: mode === 'video' ? sourceAsset?.id : undefined,
        product: selectedProduct?.name || '',
        productId: selectedProduct?.id || 0,
      })
      setAnalyzeJobId(data.job.id)
      await refreshUser()
      toast(`解析任务 #${data.job.id} 已加入异步任务，完成后会自动进入脚本页`, 'success')
    } catch (error) {
      setAnalyzing(false)
      setPendingAnalysis(false)
      setAnalyzeJobId(null)
      toast(error instanceof Error ? error.message : '解析任务提交失败', 'error')
    }
  }

  const openPhotoAssets = async () => {
    setPhotoAssetsOpen(true)
    setPhotoAssetsLoading(true)
    try {
      const assets = await api<Asset[]>('/assets?kind=image')
      setPhotoAssets((assets ?? []).filter((asset) => asset.objectKey))
    } catch (reason) {
      toast(reason instanceof Error ? reason.message : '读取图片素材失败', 'error')
    } finally {
      setPhotoAssetsLoading(false)
    }
  }

  useEffect(() => {
    if (!ready || analyzeJobId || !resumeAnalysis.current || analyzing || !hasSource) return
    resumeAnalysis.current = false
    toast('检测到上次解析被刷新中断，正在重新提交…')
    void analyze()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [analyzeJobId, analyzing, hasSource, ready])

  const applyAnalyzeResultRef = useRef(applyAnalyzeResult)
  const hydrateAnalyzeRequestRef = useRef(hydrateAnalyzeRequest)
  applyAnalyzeResultRef.current = applyAnalyzeResult
  hydrateAnalyzeRequestRef.current = hydrateAnalyzeRequest

  useEffect(() => {
    if (!analyzeJobId) return
    let cancelled = false
    let hydrated = false
    let failures = 0
    let timer = 0
    let controller: AbortController | null = null
    setAnalyzing(true)
    setPendingAnalysis(true)
    const tick = async () => {
      if (cancelled) return
      if (document.visibilityState !== 'visible') {
        timer = window.setTimeout(() => void tick(), 2000)
        return
      }
      controller?.abort()
      controller = new AbortController()
      try {
        const data = await api<AnalyzeJobDetail>(`/studio/jobs/${analyzeJobId}`, { signal: controller.signal })
        if (cancelled || controller.signal.aborted) return
        failures = 0
        const params = data.params
        if (!hydrated) {
          hydrated = true
          hydrateAnalyzeRequestRef.current(params)
        }
        if (data.job.status === 'succeeded') {
          const result = params?.result
          if (result && Array.isArray(result.scenes) && result.scenes.length) {
            applyAnalyzeResultRef.current(result, analyzeJobId, params?.product)
            await refreshUser()
            toast('原爆款结构解析完成，请确认分镜与文案', 'success')
          } else {
            setAnalyzing(false)
            setPendingAnalysis(false)
            setAnalyzeJobId(null)
            toast('解析任务已完成，但没有返回可用结果，请重新解析', 'error')
          }
          return
        }
        if (data.job.status === 'failed' || data.job.status === 'cancelled') {
          setAnalyzing(false)
          setPendingAnalysis(false)
          setAnalyzeJobId(null)
          setStep(2)
          await refreshUser()
          toast(data.job.errorMessage || '解析任务失败，请重试', 'error')
          return
        }
        timer = window.setTimeout(() => void tick(), 2000)
      } catch (error) {
        if (cancelled || controller.signal.aborted) return
        if (error instanceof ApiError && (error.status === 404 || error.status === 401)) {
          setAnalyzing(false)
          setPendingAnalysis(false)
          setAnalyzeJobId(null)
          setStep(2)
          if (error.status === 404) toast('解析任务不存在或已被删除，请重新解析', 'error')
          return
        }
        failures += 1
        if (failures >= 10) {
          setAnalyzing(false)
          setPendingAnalysis(false)
          toast('解析状态查询多次失败，请检查网络后刷新重试', 'error')
          return
        }
        const delay = Math.min(15_000, 3000 * Math.pow(1.5, failures - 1))
        timer = window.setTimeout(() => void tick(), delay)
      }
    }
    void tick()
    return () => {
      cancelled = true
      controller?.abort()
      window.clearTimeout(timer)
    }
  }, [analyzeJobId, refreshUser, toast])

  const draftBusyRef = useRef(false)
  const saveDraft = async () => {
    if (draftBusyRef.current) return
    draftBusyRef.current = true
    try {
      const row = await post<CloneDraft>('/clone/drafts', {
        title: draftTitle || `${selectedProduct?.name || sourceTitle} · 复刻草稿`,
        sourceUrl: effectiveSourceUrl,
        platform,
        status: 'draft',
        seed: (scenes.length || 1) % 6,
      })
      setDrafts((current) => [row, ...current])
      toast('已保存至复刻草稿箱', 'success')
    } catch (error) {
      toast(error instanceof Error ? error.message : '草稿保存失败', 'error')
    } finally {
      draftBusyRef.current = false
    }
  }

  const removeDraft = async (draft: CloneDraft) => {
    if (draftBusyRef.current) return
    draftBusyRef.current = true
    try {
      await del(`/clone/drafts/${draft.id}`)
      setDrafts((current) => current.filter((row) => row.id !== draft.id))
      toast('草稿已删除')
    } catch (error) {
      toast(error instanceof Error ? error.message : '草稿删除失败', 'error')
    } finally {
      draftBusyRef.current = false
      setDeleteDraft(null)
    }
  }

  const loadDraft = (draft: CloneDraft, force = false) => {
    if (!force && scenes.length && !analysis) {
      setConfirmDraftLoad(draft)
      return
    }
    setConfirmDraftLoad(null)
    setSourceUrl(draft.sourceUrl || '')
    setSourceTitleHint('')
    setDraftTitle(draft.title)
    setMode(draft.platform === 'xiaohongshu' ? 'photo' : mode)
    setDraftsOpen(false)
    setStep(2)
    toast('草稿已载入，请确认模型后继续解析')
  }

  const openAnalysisAndDrafts = async () => {
    setDraftsOpen(true)
    setJobsLoading(true)
    try {
      const [draftList, jobList] = await Promise.all([api<CloneDraft[]>('/clone/drafts'), api<StudioJob[]>('/studio/jobs')])
      setDrafts(draftList)
      setAnalyzeCloneJobs(jobList.filter((job) => job.tool === 'clone_analyze'))
      setRenderJobs(jobList.filter((job) => job.tool === 'clone_photo' || job.tool === 'clone_video'))
    } catch (error) {
      toast(error instanceof Error ? error.message : '复刻记录加载失败', 'error')
    } finally {
      setJobsLoading(false)
    }
  }

  const viewAnalyzeJob = (job: StudioJob) => {
    setDraftsOpen(false)
    setAnalyzeJobId(job.id)
    setStep(2)
    setAnalyzing(true)
    setPendingAnalysis(true)
  }

  const loadJobSource = (job: StudioJob) => {
    const params = parseJobParams(job.params)
    const url = typeof params.sourceUrl === 'string' ? params.sourceUrl : ''
    if (!url) {
      toast('这条记录没有保存原链接', 'error')
      return
    }
    setSourceUrl(url)
    setSourceTitleHint(typeof params.title === 'string' ? params.title : '')
    setMode(params.mode === 'photo' ? 'photo' : 'video')
    if (typeof params.productId === 'number') setProductId(params.productId > 0 ? params.productId : null)
    setStep(2)
    setDraftsOpen(false)
    document.getElementById('view-clone')?.scrollIntoView({ block: 'start' })
    toast('已载入复刻记录，可继续解析或生成', 'success')
  }

  const renameDraft = (draft: CloneDraft) => {
    setRenameTarget(draft)
    setRenameTitle(draft.title)
  }

  const submitRenameDraft = async () => {
    if (!renameTarget || draftBusyRef.current) return
    const title = renameTitle.trim()
    if (!title) {
      toast('草稿标题不能为空', 'error')
      return
    }
    draftBusyRef.current = true
    try {
      const row = await put<CloneDraft>(`/clone/drafts/${renameTarget.id}`, {
        title,
        sourceUrl: renameTarget.sourceUrl,
        platform: renameTarget.platform,
        status: renameTarget.status,
        seed: renameTarget.seed,
      })
      setDrafts((current) => current.map((item) => (item.id === row.id ? row : item)))
      setRenameTarget(null)
      toast('草稿标题已更新', 'success')
    } catch (error) {
      toast(error instanceof Error ? error.message : '草稿更新失败', 'error')
    } finally {
      draftBusyRef.current = false
    }
  }

  const render = async () => {
    if (submittedRenderJob) {
      toast(`复刻任务 #${submittedRenderJob.id} 已提交，无需重复提交`, 'error')
      return
    }
    if (!canRender) {
      toast('请先重新解析原素材，确认新版复刻方案', 'error')
      return
    }
    if (!selectedModel) {
      toast('后台尚未配置可用的生成模型，请联系管理员', 'error')
      return
    }
    setRendering(true)
    try {
      const data = await post<{ job: StudioJob; duplicate?: boolean; message?: string }>('/clone/render', {
        title: draftTitle || `${selectedProduct?.name || sourceTitle} · 复刻成片`,
        platform,
        mode,
        modelSource: selectedModel.source === 'custom' ? 'custom' : 'platform',
        modelId: selectedModel.source === 'custom' ? selectedModel.value : selectedModel.modelId,
        modelLabel: selectedModel.displayName,
        prompt: analysis?.summary || '',
        duration: mode === 'video' ? effectiveVideoDuration : undefined,
        count: mode === 'video' ? 1 : Math.max(1, scenes.length || 4),
        params: {
          analysisJobId: analysis?.jobId,
          sourceUrl: effectiveSourceUrl,
          sourceTitle: sourceTitleHint,
          productId: selectedProduct?.id,
          scenes,
          preserveSourceAudio: mode === 'video' ? preserveSourceAudio : false,
          generateAudio: mode === 'video' ? generateAudio : false,
          ratio: mode === 'video' ? videoRatio : undefined,
          resolution: mode === 'video' ? effectiveVideoResolution : undefined,
        },
      })
      setRenderJobs((current) => [data.job, ...current.filter((job) => job.id !== data.job.id)])
      if (!data.duplicate) await refreshUser()
      toast(
        data.message || `复刻任务 #${data.job.id} 已提交，完成后可在复刻记录查看最终结果`,
        data.duplicate ? 'error' : 'success',
      )
      setPreviewOpen(false)
    } catch (error) {
      toast(error instanceof Error ? error.message : '提交复刻失败', 'error')
    } finally {
      setRendering(false)
    }
  }


  return (
    <section id="view-clone" className="view-section active" aria-label="爆款复刻工作台">
      <div className="page-head">
        <div>
          <h1 className="page-title">爆款复刻工作台</h1>
          <p className="page-sub">
            对照原素材确认镜头或逐页方案，完成后在复刻记录查看成品。
          </p>
        </div>
        <div className="page-actions">
          <div className="tabs-bar">
            <button type="button" className={`tab-btn ${mode === 'video' ? 'active' : ''}`} onClick={() => setMode('video')}>
              视频复刻
            </button>
            <button type="button" className={`tab-btn ${mode === 'photo' ? 'active' : ''}`} onClick={() => setMode('photo')}>
              图文复刻
            </button>
          </div>
          <Link to={`/clone/history/${mode}`} className="btn btn-outline btn-sm">
            {mode === 'photo' ? '图文复刻记录' : '视频复刻记录'}
          </Link>
          <button type="button" className="btn btn-outline btn-sm" onClick={() => void openAnalysisAndDrafts()}>
            解析与草稿（{analyzeCloneJobs.length + drafts.length}）
          </button>
        </div>
      </div>

      <div className="stepper">
        {[
          ['粘贴原爆款链接', '粘贴抖音 / 小红书 / TikTok 分享链接'],
          ['选商品与生成模型', mode === 'video' ? '选择目标商品与生成视频模型' : '设置参考素材、发布平台与页数'],
          [mode === 'video' ? '确认分镜并生成' : '确认视觉方案并生成', mode === 'video' ? '保留原片镜头顺序与时间轴' : '逐页出图，再按成图写标题和正文'],
        ].map(([title, hint], index) => {
          const number = index + 1
          return (
            <button key={title} type="button" className={`step-card ${step === number ? 'active' : ''}`} onClick={() => setStep(number)}>
              <span className="step-num">{number}</span>
              <div>
                <div style={{ fontWeight: 600 }}>{title}</div>
                <div className="help-text">{hint}</div>
              </div>
            </button>
          )
        })}
      </div>

      <div className="card" style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
        {step === 1 ? (
          <div className="field">
            <span className="field-label">直接粘贴爆款分享链接</span>
            <div style={{ display: 'flex', gap: 10, flexWrap: 'wrap' }}>
              <input
                className="input"
                style={{ flex: 1, minWidth: 260 }}
                value={sourceUrl}
                onChange={(event) => {
                  setSourceUrl(event.target.value)
                  setSourceTitleHint('')
                  setAnalysis(null)
                }}
                placeholder="粘贴抖音 / 小红书 / TikTok 分享链接或分享口令，系统自动提取链接"
              />
              <button type="button" className="btn btn-outline" onClick={openSourceLink} disabled={!extractHttpUrl(effectiveSourceUrl)}>
                打开原链接 ↗
              </button>
              <button type="button" className="btn btn-primary" onClick={() => setStep(2)} disabled={uploadingSource || (mode === 'video' && !hasSource)}>
                下一步
              </button>
            </div>
            <span className="help-text">支持直接粘贴包含链接的分享口令，解析时会自动提取其中的原链接。</span>
            {mode === 'video' ? (
              <div className="field">
                <span className="field-label">上传原视频<span className="collection-field-note">链接不可用时使用</span></span>
                <label
                  className={`asset-upload-dropzone clone-video-upload${sourceAsset ? ' has-file' : ''}${uploadingSource ? ' is-uploading' : ''}`}
                  htmlFor="clone-source-video"
                  aria-disabled={uploadingSource || analyzing}
                  onDragOver={(event) => {
                    if (!uploadingSource && !analyzing) event.preventDefault()
                  }}
                  onDrop={(event) => {
                    if (uploadingSource || analyzing) return
                    event.preventDefault()
                    const file = event.dataTransfer.files?.[0]
                    if (file) void uploadOriginalVideo(file)
                  }}
                >
                  <input
                    id="clone-source-video"
                    className="asset-upload-input"
                    type="file"
                    accept=".mp4,.mov,.webm,video/mp4,video/quicktime,video/webm"
                    disabled={uploadingSource || analyzing}
                    onClick={(event) => {
                      event.currentTarget.value = ''
                    }}
                    onChange={(event) => {
                      const file = event.currentTarget.files?.[0]
                      if (file) void uploadOriginalVideo(file)
                    }}
                  />
                  <span className="asset-upload-icon" aria-hidden="true">
                    <UploadIcon size={19} />
                  </span>
                  <span className="asset-upload-copy">
                    <strong title={sourceAsset?.name}>
                      {uploadingSource ? '正在上传原视频…' : sourceAsset?.name || '选择或拖入本地视频'}
                    </strong>
                    <small>
                      {uploadingSource
                        ? '上传完成后会自动关联到本轮复刻'
                        : sourceAsset
                          ? '已关联到本轮复刻，可重新选择替换'
                          : '支持 MP4 / MOV / WebM，单个文件不超过 200 MB'}
                    </small>
                  </span>
                  <span className="asset-upload-action">
                    {uploadingSource ? '上传中' : sourceAsset ? '重新选择' : '选择文件'}
                  </span>
                </label>
                {sourceAsset && !uploadingSource ? (
                  <div className="clone-video-upload-foot">
                    <span className="badge badge-success">已上传</span>
                    <button type="button" className="clone-video-remove" onClick={() => {
                      setSourceAsset(null)
                      setAnalysis(null)
                    }}>
                      移除原视频
                    </button>
                  </div>
                ) : null}
              </div>
            ) : (
              <div className="field">
                <label className="field-label" htmlFor="clone-reference-copy">参考文案或画面描述（选填）</label>
                <textarea id="clone-reference-copy" className="textarea" maxLength={5000} value={referenceText} onChange={(event) => {
                  setReferenceText(event.target.value)
                  setAnalysis(null)
                }} placeholder="原帖链接无法获取图片时，可补充正文或画面描述。" />
              </div>
            )}
          </div>
        ) : null}

        {step === 2 ? (
          <>
            <div className="grid-2">
              <div className="field">
                <span className="field-label" style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
                  <span>1. 选择要植入的自有商品</span>
                  <button type="button" className="text-button" onClick={() => {
                    setProductForm({ name: '', description: '', seed: 0 })
                    setProductImages([])
                    setProductOpen(true)
                  }}>
                    + 新建商品
                  </button>
                </span>
                <Select className="select" value={productId ?? ''} disabled={analyzing} onChange={(event) => {
                  setProductId(Number(event.target.value) || null)
                  setAnalysis(null)
                }}>
                  <option value="">不绑定商品，只复刻内容结构</option>
                  {products.map((product) => (
                    <option key={product.id} value={product.id}>
                      {product.name}
                    </option>
                  ))}
                </Select>
                <span className="help-text">
                  {selectedProduct
                    ? `${selectedProduct.description ? `${selectedProduct.description} · ` : ''}${selectedProduct.images.length} 张商品参考图`
                    : products.length
                      ? '未绑定商品时将以原爆款主体为参考。'
                      : '当前账号还没有商品资料，点「+ 新建商品」快速创建，或到资产库上传多图参考。'}
                </span>
              </div>
              <div className="field">
                <span className="field-label">2. 自由选择云端生成模型</span>
                <Select className="select" value={selectedModel?.value || ''} onChange={(event) => setModelValue(event.target.value)}>
                  {candidates.length ? null : <option value="">暂无可用的 {mode === 'video' ? '视频' : '图片'} 模型</option>}
                  {candidates.map((model) => (
                    <option key={model.value} value={model.value}>
                      {modelLabel(model)}
                    </option>
                  ))}
                </Select>
                <span className="help-text">
                  平台接口消耗共用积分池，自有模型接口 0 积分。当前可用余额 {user?.credits ?? 0} 积分。
                </span>
              </div>
            </div>

            <p className="help-text">
              {mode === 'video'
                ? '按原片逐镜解析后，Seedance 参考确认的脚本和商品图直接生成。需要跟随动作的内容会附上原片动作片段。'
                : '先确认封面与逐页视觉方案。图片全部生成后，系统读取实际成图，再撰写发布标题、正文和话题。'}
            </p>
            {mode === 'photo' ? (
              <>
              <div className="grid-2">
                <label className="field">
                  <span className="field-label">目标发布平台</span>
                  <Select value={photoPlatform} disabled={analyzing} onChange={(event) => {
                    setPhotoPlatform(event.target.value)
                    setAnalysis(null)
                  }}>
                    <option value="xiaohongshu">小红书</option>
                    <option value="douyin">抖音</option>
                    <option value="general">通用图文</option>
                  </Select>
                </label>
                <label className="field">
                  <span className="field-label">生成页数</span>
                  <Select value={photoCount} disabled={analyzing} onChange={(event) => {
                    setPhotoCount(Number(event.target.value))
                    setAnalysis(null)
                  }}>
                    <option value={0}>自动</option>
                    {[1, 2, 3, 4, 5].map((count) => <option key={count} value={count}>{count} 页</option>)}
                  </Select>
                </label>
              </div>
              <div className="grid-2">
                <div className="field">
                  <span className="field-label">目标参考图（选填）</span>
                  <button type="button" className="btn btn-outline" disabled={analyzing} onClick={() => void openPhotoAssets()}>
                    {photoAssetIds.length ? `已选 ${photoAssetIds.length} 张 · 修改选择` : '从资产库选择图片'}
                  </button>
                </div>
                <label className="field">
                  <span className="field-label">目标内容要求（选填）</span>
                  <textarea className="textarea" rows={2} maxLength={2000} value={targetBrief} disabled={analyzing}
                    placeholder="受众、发布口吻、场景或已确认的卖点"
                    onChange={(event) => {
                      setTargetBrief(event.target.value)
                      setAnalysis(null)
                    }} />
                </label>
              </div>
              </>
            ) : null}

            <div style={{ display: 'grid', gridTemplateColumns: 'repeat(3,minmax(0,1fr))', gap: 10 }}>
              <div className="card" style={{ padding: 14 }}>
                <div className="help-text">原爆款</div>
                <strong style={{ display: 'block', marginTop: 4 }}>{sourceTitle}</strong>
                <div className="help-text" style={{ marginTop: 4 }}>
                  {PLATFORM_LABELS[platform] || platform}
                </div>
                <button
                  type="button"
                  className="text-button"
                  style={{ padding: 0, marginTop: 8 }}
                  onClick={openSourceLink}
                  disabled={!extractHttpUrl(effectiveSourceUrl)}
                >
                  打开原链接 ↗
                </button>
              </div>
              <div className="card" style={{ padding: 14 }}>
                <div className="help-text">植入商品</div>
                <strong style={{ display: 'block', marginTop: 4 }}>{selectedProduct?.name || '不绑定商品'}</strong>
                <div className="help-text" style={{ marginTop: 4 }}>
                  {selectedProduct?.images.length || 0} 张商品图{mode === 'photo' && photoAssetIds.length > 0 ? ` · ${photoAssetIds.length} 张素材图` : ''}
                </div>
              </div>
              <div className="card" style={{ padding: 14 }}>
                <div className="help-text">预计消耗</div>
                <strong className="tabular" style={{ display: 'block', marginTop: 4 }}>
                  {selectedModel?.source === 'custom'
                    ? '0 积分'
                    : mode === 'video'
                      ? `${videoCredits * effectiveVideoDuration} 积分`
                      : canRender ? `${(selectedModel?.credits || 0) * scenes.length} 积分` : '解析后按页数计算'}
                </strong>
                <div className="help-text" style={{ marginTop: 4 }}>
                  {selectedModel?.unit || '按次'}计费
                </div>
              </div>
            </div>

            {analyzing ? (
              <div className="help-text">
                解析已加入异步任务{analyzeJobId ? ` #${analyzeJobId}` : ''}；刷新页面或从左侧「任务」重新进入都不会丢失进度。
              </div>
            ) : null}

            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 12, paddingTop: 12, borderTop: '1px solid var(--border)' }}>
              <button type="button" className="btn btn-outline" onClick={() => setStep(1)}>
                上一步
              </button>
              <button type="button" className="btn btn-accent" onClick={analyze} disabled={analyzing || !hasSource}>
                {analyzing ? '正在解析原素材…' : mode === 'video' ? '解析原片镜头' : '生成图文逐页方案'}
              </button>
            </div>
          </>
        ) : null}

        {step === 3 && mode === 'video' ? (
          <>
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 12, flexWrap: 'wrap' }}>
              <div>
                <div style={{ fontWeight: 600, fontSize: 15 }}>原片分镜与改编要求</div>
                <div className="help-text">
                  来源：{sourceTitle} · 商品：{selectedProduct?.name || '未绑定'} ·{' '}
                  {analysis?.analyzedWithVideo
                    ? `已按原视频 ${(analysis.sourceDuration || 0).toFixed(1)} 秒逐镜分析`
                    : '请重新解析真实原片'}
                </div>
                {analysis?.summary ? (
                  <div className="help-text" style={{ marginTop: 4 }}>
                    原片节奏：{analysis.summary}
                  </div>
                ) : null}
                {analysis?.modelNote ? (
                  <div className="help-text" style={{ marginTop: 4 }}>
                    {analysis.modelNote}
                  </div>
                ) : null}
              </div>
              <div style={{ display: 'flex', gap: 8 }}>
                <button type="button" className="btn btn-outline btn-sm" onClick={saveDraft}>
                  保存为草稿
                </button>
                {scenes.some((scene) => scene.sourceFrameUrl) ? (
                  <button type="button" className="btn btn-outline btn-sm" onClick={() => setPreviewOpen(true)}>
                    查看原片关键帧
                  </button>
                ) : null}
              </div>
            </div>

            <div className="field">
              <span className="field-label">草稿标题</span>
              <input className="input" value={draftTitle} onChange={(event) => setDraftTitle(event.target.value)} placeholder="用于资产归档与草稿箱展示" />
            </div>

            <div className="grid-3">
              <label className="field">
                <span className="field-label">生成时长</span>
                <Select value={effectiveVideoDuration} onChange={(event) => setVideoDuration(Number(event.target.value))}>
                  {Array.from({ length: videoMaxDuration - 3 }, (_, index) => index + 4).map((duration) => (
                    <option key={duration} value={duration}>{duration} 秒</option>
                  ))}
                </Select>
              </label>
              <label className="field">
                <span className="field-label">画面比例</span>
                <Select value={videoRatio} onChange={(event) => setVideoRatio(event.target.value)}>
                  {['9:16', '16:9', '1:1', '3:4', '4:3', '21:9', 'adaptive'].map((ratio) => (
                    <option key={ratio} value={ratio}>{ratio === 'adaptive' ? '自适应' : ratio}</option>
                  ))}
                </Select>
              </label>
              <label className="field">
                <span className="field-label">分辨率</span>
                <Select value={effectiveVideoResolution} onChange={(event) => setVideoResolution(event.target.value)}>
                  {videoResolutions.map((resolution) => <option key={resolution} value={resolution}>{resolution}</option>)}
                </Select>
              </label>
            </div>

            <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
              {scenes.length ? (
                scenes.map((scene, index) => (
                  <div
                    key={scene.index}
                    style={{
                      display: 'grid',
                      gridTemplateColumns: 'minmax(3rem, 88px) repeat(2, minmax(0, 1fr))',
                      gap: 10,
                      alignItems: 'center',
                      background: 'var(--bg)',
                      padding: '10px 12px',
                      borderRadius: 12,
                      border: '1px solid var(--border)',
                    }}
                  >
                    <div>
                      <strong className="tabular">镜 {scene.index}</strong>
                      <div className="help-text tabular" style={{ marginTop: 2 }}>
                        {scene.time}
                      </div>
                    </div>
                    <div className="field">
                      <textarea
                        className="textarea"
                        aria-label={`镜头 ${scene.index} 的画面改编要求`}
                        value={scene.prompt ?? scene.description}
                        onChange={(event) =>
                          setScenes((current) =>
                            current.map((item, idx) => (idx === index ? { ...item, prompt: event.target.value } : item)),
                          )
                        }
                        placeholder="目标画面"
                      />
                      <details className="help-text">
                        <summary>查看原片结构</summary>
                        <p>{scene.description}</p>
                        {scene.onscreenText ? <p>原片文字：{scene.onscreenText}</p> : null}
                      </details>
                    </div>
                    <textarea
                      className="textarea"
                      aria-label={`镜头 ${scene.index} 的机位与运镜`}
                      value={scene.camera || ''}
                      onChange={(event) =>
                        setScenes((current) => current.map((item, idx) => (idx === index ? { ...item, camera: event.target.value } : item)))
                      }
                      placeholder="机位与运镜"
                    />
                  </div>
                ))
              ) : (
                <EmptyState>请先返回上一步解析原爆款，或点击「重新解析」生成分镜脚本。</EmptyState>
              )}
            </div>

            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 12, paddingTop: 12, borderTop: '1px solid var(--border)', flexWrap: 'wrap' }}>
              <div style={{ display: 'flex', gap: 8 }}>
                <button type="button" className="btn btn-outline" onClick={() => setStep(2)}>
                  上一步改模型
                </button>
                <button type="button" className="btn btn-outline" onClick={analyze} disabled={analyzing}>
                  重新解析
                </button>
                {analysis?.sourceVideoKey ? (
                  <label className="help-text" style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
                    <input
                      type="checkbox"
                      checked={preserveSourceAudio}
                      onChange={(event) => setPreserveSourceAudio(event.target.checked)}
                    />
                    保留有权使用的原片音频
                  </label>
                ) : null}
                <label className="help-text" style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
                  <input type="checkbox" checked={generateAudio} onChange={(event) => setGenerateAudio(event.target.checked)} />
                  生成模型音频
                </label>
              </div>
              {submittedRenderJob ? (
                <Link to="/clone/history/video" className="btn btn-outline btn-lg">
                  视频任务 #{submittedRenderJob.id} 已提交 · 查看记录
                </Link>
              ) : (
                <button type="button" className="btn btn-accent btn-lg" onClick={() => void render()} disabled={rendering || analyzing || !canRender || !selectedModel || !selectedProduct}>
                  {rendering ? '正在提交…' : '直接生成视频'}
                </button>
              )}
            </div>
          </>
        ) : null}

        {step === 3 && mode === 'photo' ? (
          <>
            <div className="grid-2">
              <div className="card" style={{ padding: 14 }}>
                <div style={{ fontWeight: 600, marginBottom: 10 }}>图文复刻参考图（原帖封面 + 商品素材）</div>
                {photoPreviewItems.length ? (
                  <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 10 }}>
                    {photoPreviewItems.map((item) => (
                      <figure key={item.key} style={{ margin: 0, display: 'flex', flexDirection: 'column', gap: 6 }}>
                        <div className="art-thumb square clone-ref-thumb" style={{ margin: 0 }}>
                          <Artwork seed={item.seed} label={item.label} sublabel={item.sublabel} url={item.url} fit="contain" />
                        </div>
                        <figcaption className="help-text" style={{ display: 'flex', justifyContent: 'space-between', gap: 8 }}>
                          <span>{item.label}</span>
                          <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>{item.sublabel}</span>
                        </figcaption>
                      </figure>
                    ))}
                  </div>
                ) : (
                  <EmptyState>暂无真实参考图。请先在商品库为商品上传图片，或确认原帖已采集封面。</EmptyState>
                )}
              </div>
              <div className="card" style={{ padding: 14, display: 'flex', flexDirection: 'column', gap: 12 }}>
                <strong>原帖拆解与封面方案</strong>
                {analysis?.photoStrategy ? (
                  <>
                    <div className="help-text">标题钩子：{analysis.photoStrategy.hook}</div>
                    <div className="help-text">行文节奏：{analysis.photoStrategy.storyStructure}</div>
                    <div className="help-text">情绪：{analysis.photoStrategy.emotion}</div>
                    <div className="help-text">封面排版：{analysis.photoStrategy.cover.layout}</div>
                    <div className="help-text">封面短标题建议：{analysis.photoStrategy.cover.headline}</div>
                    {analysis.photoStrategy.pendingItems?.map((item) => <div className="help-text" key={item}>{item}</div>)}
                  </>
                ) : <div className="help-text">请重新解析，获取与新版复刻流程对应的方案。</div>}
                <div className="help-text">发布标题、正文和话题会在全部图片生成后撰写，可在图文复刻记录中查看。</div>
              </div>
            </div>

            {scenes.length ? (
              <div className="card" style={{ padding: 14 }}>
                <div style={{ display: 'flex', alignItems: 'baseline', justifyContent: 'space-between', gap: 10 }}>
                  <strong>图文逐页视觉方案</strong>
                  <span className="help-text">
                    {scenes.length} 页 · 原帖参考 {analysis?.sourceImageCount || 0} 张 · 商品参考 {analysis?.productRefCount || 0} 张
                  </span>
                </div>
                {effectiveSourceUrl && !analysis?.sourceImageCount ? (
                  <p className="clone-record-warning" style={{ marginTop: 10 }}>
                    这次解析没有取到原帖图片，方案与原帖画面不一致。请先在采集页采集这条笔记，再重新解析。
                  </p>
                ) : null}
                <div style={{ display: 'flex', flexDirection: 'column', gap: 8, marginTop: 10 }}>
                  {scenes.map((scene, index) => (
                    <div
                      key={scene.index}
                      style={{
                        display: 'grid',
                        gridTemplateColumns: '54px minmax(0,1fr)',
                        gap: 10,
                        alignItems: 'start',
                        padding: '10px 12px',
                        borderRadius: 10,
                        background: 'var(--bg)',
                        border: '1px solid var(--border)',
                      }}
                    >
                      <span className="badge tabular">P{index + 1}</span>
                      <div style={{ minWidth: 0 }}>
                        <div style={{ display: 'flex', alignItems: 'baseline', justifyContent: 'space-between', gap: 8 }}>
                          <strong style={{ fontSize: 13.5 }}>{scene.title || `第 ${index + 1} 页`}</strong>
                          <span className="help-text tabular">{scene.time}</span>
                        </div>
                        <div className="help-text" style={{ marginTop: 4 }}>
                          {scene.description || scene.prompt}
                        </div>
                        {scene.layout || scene.lighting || scene.textLayout ? (
                          <div className="help-text" style={{ marginTop: 4 }}>
                            {[scene.layout, scene.lighting, scene.textLayout].filter(Boolean).join(' · ')}
                          </div>
                        ) : null}
                      </div>
                    </div>
                  ))}
                </div>
              </div>
            ) : null}

            <div className="field">
              <span className="field-label">草稿标题</span>
              <input className="input" value={draftTitle} onChange={(event) => setDraftTitle(event.target.value)} />
            </div>

            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 12, paddingTop: 12, borderTop: '1px solid var(--border)' }}>
              <div style={{ display: 'flex', gap: 8 }}>
                <button type="button" className="btn btn-outline" onClick={() => setStep(2)}>
                  上一步改模型
                </button>
                <button type="button" className="btn btn-outline" onClick={saveDraft}>
                  保存图文草稿
                </button>
              </div>
              {submittedRenderJob ? (
                <Link to="/clone/history/photo" className="btn btn-outline btn-lg">
                  图文任务 #{submittedRenderJob.id} 已提交 · 查看记录
                </Link>
              ) : (
                <button type="button" className="btn btn-accent btn-lg" onClick={() => void render()} disabled={rendering || analyzing || !canRender || !selectedModel}>
                  {rendering ? '正在提交…' : '提交生成图文成片'}
                </button>
              )}
            </div>
          </>
        ) : null}
      </div>

      <Modal
        open={draftsOpen}
        title="解析与草稿"
        onClose={() => setDraftsOpen(false)}
        footer={
          <button type="button" className="btn btn-outline" onClick={() => setDraftsOpen(false)}>
            关闭
          </button>
        }
      >
        <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
          {!jobsLoading && !analyzeCloneJobs.length && !drafts.length ? (
            <EmptyState>暂无解析记录或已保存草稿。</EmptyState>
          ) : (
            <>


              <section style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
                <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
                  <strong style={{ fontSize: 13.5 }}>解析记录</strong>
                  <span className="badge tabular">{analyzeCloneJobs.length}</span>
                </div>
                {analyzeCloneJobs.length ? (
                  analyzeCloneJobs.map((job) => (
                    <div key={job.id} className="card" style={{ padding: '12px 14px', display: 'flex', flexDirection: 'column', gap: 8 }}>
                      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
                        <div style={{ display: 'flex', alignItems: 'center', gap: 8, minWidth: 0 }}>
                          <strong style={{ fontSize: 13.5 }}>{job.prompt || '爆款结构解析'}</strong>
                          <span className={`badge ${jobBadgeClass(job.status)}`}>{jobStatusLabel(job.status)}</span>
                        </div>
                        <span className="help-text tabular">#{job.id}</span>
                      </div>
                      <div className="help-text">
                        {job.modelLabel || job.modelId || '平台默认'} · {new Date(job.createdAt).toLocaleString()}
                      </div>
                      {job.status === 'failed' && job.errorMessage ? (
                        <div className="help-text" style={{ color: 'var(--danger)' }}>{job.errorMessage}</div>
                      ) : null}
                      <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap' }}>
                        <button type="button" className="btn btn-outline btn-sm" onClick={() => viewAnalyzeJob(job)}>
                          查看解析
                        </button>
                        <button type="button" className="btn btn-outline btn-sm" onClick={() => loadJobSource(job)}>
                          重新解析
                        </button>
                      </div>
                    </div>
                  ))
                ) : (
                  <div className="help-text">暂无解析记录。</div>
                )}
              </section>

              <section style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
                <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
                  <strong style={{ fontSize: 13.5 }}>已保存草稿</strong>
                  <span className="badge tabular">{drafts.length}</span>
                </div>
                {drafts.length ? (
                  drafts.map((draft) => (
                    <div key={draft.id} className="card" style={{ padding: '12px 14px', display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 12 }}>
                      <div>
                        <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                          <strong>{draft.title}</strong>
                          <span className="badge">{draft.status === 'rendered' ? '已生成' : '草稿'}</span>
                        </div>
                        <div className="help-text">
                          {PLATFORM_LABELS[draft.platform] || draft.platform || '未标注平台'} · {new Date(draft.createdAt).toLocaleString()}
                        </div>
                      </div>
                      <div style={{ display: 'flex', gap: 6 }}>
                        <button type="button" className="btn btn-outline btn-sm" onClick={() => loadDraft(draft)}>
                          读取继续
                        </button>
                        <button type="button" className="btn btn-outline btn-sm" onClick={() => void renameDraft(draft)}>
                          改名
                        </button>
                        <button type="button" className="btn btn-danger-outline btn-sm" onClick={() => setDeleteDraft(draft)}>
                          删除
                        </button>
                      </div>
                    </div>
                  ))
                ) : (
                  <div className="help-text">暂无已保存草稿。</div>
                )}
              </section>
            </>
          )}
          {jobsLoading ? <div className="help-text">正在加载记录…</div> : null}
        </div>
      </Modal>

      <Modal
        open={photoAssetsOpen}
        title={`选择目标参考图（${photoAssetIds.length}/4）`}
        onClose={() => setPhotoAssetsOpen(false)}
        wide
        footer={<button type="button" className="btn btn-primary" onClick={() => setPhotoAssetsOpen(false)}>完成</button>}
      >
        {photoAssetsLoading ? <p className="help-text">正在读取图片素材…</p> : photoAssets.length === 0 && photoAssetIds.length === 0 ? (
          <EmptyState>资产库暂无可用图片。</EmptyState>
        ) : (
          <>
            {photoAssetIds.length > 0 ? <button type="button" className="text-button" onClick={() => {
              setPhotoAssetIds([])
              setAnalysis(null)
            }}>清空已选图片</button> : null}
            <div className="grid-4">
              {photoAssets.map((asset) => {
                const checked = photoAssetIds.includes(asset.id)
                return (
                  <label key={asset.id} className="field">
                    <div className="art-thumb square clone-ref-thumb">
                      <Artwork seed={asset.seed} label={asset.name} url={asset.url} fit="contain" />
                    </div>
                    <span><input type="checkbox" checked={checked} disabled={!checked && photoAssetIds.length >= 4}
                      onChange={() => {
                        setPhotoAssetIds((current) => checked ? current.filter((id) => id !== asset.id) : [...current, asset.id])
                        setAnalysis(null)
                      }} /> {asset.name}</span>
                  </label>
                )
              })}
            </div>
          </>
        )}
      </Modal>

      <Modal
        open={productOpen}
        title="新建商品资料"
        onClose={() => setProductOpen(false)}
        closeDisabled={productBusy}
        footer={
          <>
            <button type="button" className="btn btn-outline" onClick={() => setProductOpen(false)} disabled={productBusy}>
              取消
            </button>
            <button type="button" className="btn btn-accent" onClick={() => void createProduct()} disabled={productBusy}>
              {savingProduct ? '保存中…' : '创建并选中'}
            </button>
          </>
        }
      >
        <div className="field">
          <span className="field-label">商品名称</span>
          <input
            className="input"
            value={productForm.name}
            onChange={(event) => setProductForm((current) => ({ ...current, name: event.target.value }))}
            placeholder="如：冰感原纱防晒衣"
          />
        </div>
        <div className="field">
          <span className="field-label">商品描述与核心卖点</span>
          <textarea
            className="textarea"
            value={productForm.description}
            onChange={(event) => setProductForm((current) => ({ ...current, description: event.target.value }))}
            placeholder="版型、面料、使用场景与差异化卖点..."
          />
        </div>
        <div className="field">
          <span className="field-label">商品参考图（选填）</span>
          <label className="asset-upload-dropzone clone-video-upload">
            <input
              className="asset-upload-input"
              type="file"
              accept={PRODUCT_IMAGE_ACCEPT}
              multiple
              aria-label="选择商品参考图"
              aria-describedby="clone-product-image-help"
              disabled={productBusy || productImages.length >= MAX_PRODUCT_IMAGES}
              onChange={(event) => {
                const files = Array.from(event.currentTarget.files ?? [])
                event.currentTarget.value = ''
                void uploadProductImages(files)
              }}
            />
            <span className="asset-upload-icon" aria-hidden="true"><UploadIcon size={19} /></span>
            <span className="asset-upload-copy">
              <strong>{productImages.length >= MAX_PRODUCT_IMAGES ? '已达到图片上限' : '上传本地图片'}</strong>
              <small id="clone-product-image-help">支持 JPG、PNG、WebP、GIF，单张不超过 20 MB</small>
            </span>
            <span className="asset-upload-action" role="status">
              {uploadingProductImages ? '上传中…' : `已添加 ${productImages.length}/${MAX_PRODUCT_IMAGES} 张`}
            </span>
          </label>
          {productImages.length ? (
            <div className="clone-product-previews">
              {productImages.map((image) => (
                <div key={image.id} className="art-thumb square clone-product-preview">
                  <Artwork url={image.url} label={image.name} />
                  <button
                    type="button"
                    className="ref-thumb-remove"
                    aria-label={`移除 ${image.name}`}
                    disabled={productBusy}
                    onClick={() => setProductImages((current) => current.filter((item) => item.id !== image.id))}
                  >×</button>
                </div>
              ))}
            </div>
          ) : null}
        </div>
      </Modal>

      <Modal
        open={previewOpen}
        title="原片关键帧"
        onClose={() => setPreviewOpen(false)}
        wide
        footer={
          <>
            <button type="button" className="btn btn-outline" onClick={() => setPreviewOpen(false)}>
              返回分镜
            </button>
          </>
        }
      >
        <div style={{ display: 'grid', gridTemplateColumns: 'repeat(3,minmax(0,1fr))', gap: 10 }}>
          {scenes.filter((scene) => scene.sourceFrameUrl).map((scene) => (
            <figure key={scene.index} style={{ margin: 0 }}>
              <div className="art-thumb square clone-ref-thumb" style={{ margin: 0 }}>
                <Artwork seed={0} label={`原片镜头 ${scene.index}`} url={scene.sourceFrameUrl} fit="contain" />
              </div>
              <figcaption className="help-text">镜头 {scene.index} · {scene.time}</figcaption>
            </figure>
          ))}
        </div>
      </Modal>

      <Modal
        open={Boolean(renameTarget)}
        title="修改草稿标题"
        onClose={() => setRenameTarget(null)}
        footer={
          <>
            <button type="button" className="btn btn-outline" onClick={() => setRenameTarget(null)}>取消</button>
            <button type="button" className="btn btn-accent" onClick={() => void submitRenameDraft()}>保存标题</button>
          </>
        }
      >
        <label className="field">
          <span className="field-label">草稿标题</span>
          <input
            className="input"
            value={renameTitle}
            onChange={(event) => setRenameTitle(event.target.value)}
            placeholder="请输入复刻草稿标题"
            maxLength={120}
          />
        </label>
      </Modal>

      <ConfirmModal
        open={Boolean(deleteDraft)}
        title="确认删除"
        description={deleteDraft ? `将永久删除复刻草稿「${deleteDraft.title}」，此操作不可恢复。` : '此操作不可恢复。'}
        confirmText="确认删除"
        danger
        onCancel={() => setDeleteDraft(null)}
        onConfirm={() => {
          if (deleteDraft) void removeDraft(deleteDraft)
        }}
      />

      <ConfirmModal
        open={Boolean(confirmDraftLoad)}
        title="载入草稿"
        description="当前工作台的编辑会被这份草稿覆盖，是否继续？"
        confirmText="载入草稿"
        onCancel={() => setConfirmDraftLoad(null)}
        onConfirm={() => {
          if (confirmDraftLoad) loadDraft(confirmDraftLoad, true)
        }}
      />
    </section>
  )
}
