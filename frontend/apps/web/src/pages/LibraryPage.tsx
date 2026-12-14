import { useCallback, useEffect, useRef, useState } from 'react'
import { useLocation, useNavigate } from 'react-router-dom'
import { api, ApiError, del, getToken, post, put } from '../api'
import { useApp } from '../AppContext'
import { Artwork } from '../Artwork'
import { ConfirmModal, EmptyState, Modal } from '../components'
import { STUDIO_TOOLS } from '../data'
import { EyeIcon, UploadIcon } from '../icons'
import type { Asset, Product, ProductImage, StudioJob, StudioRouteState } from '../types'
import WorkflowPanel from './WorkflowPanel'

type LibraryTab = 'assets' | 'products' | 'workflows'
type AssetFilter = 'all' | 'image' | 'video' | 'markdown'

const MAX_IMAGE_BYTES = 20 * 1024 * 1024

const KIND_LABELS: Record<string, string> = {
  all: '全部类型',
  image: '图片',
  video: '视频',
  markdown: 'Markdown',
}

function ymd(value: string) {
  if (!value) return '—'
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString()
}

function relativeTime(value: string) {
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  const diffMinutes = Math.max(0, Math.round((Date.now() - date.getTime()) / 60000))
  if (diffMinutes < 1) return '刚刚'
  if (diffMinutes < 60) return `${diffMinutes} 分钟前`
  const diffHours = Math.round(diffMinutes / 60)
  if (diffHours < 24) return `${diffHours} 小时前`
  const diffDays = Math.round(diffHours / 24)
  return `${diffDays} 天前`
}

function formatFileSize(bytes: number) {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
}

function LibrarySkeleton({ cards = 10 }: { cards?: number }) {
  return (
    <div className="grid-5 library-skeleton" aria-busy="true" aria-label="正在加载资产数据">
      {Array.from({ length: cards }).map((_, index) => (
        <article key={index} className="aligned-card media-list-card" aria-hidden="true">
          <span className="skeleton-thumb" />
          <span className="skeleton-line skeleton-line-lg" />
          <span className="skeleton-line skeleton-line-sm" />
          <div className="skeleton-actions">
            <span />
            <span />
          </div>
        </article>
      ))}
    </div>
  )
}

function productToRequest(product: Product) {
  return {
    name: product.name,
    description: product.description,
    seed: product.seed,
    images: product.images.map((image) => ({ name: image.name, url: image.url || '', seed: image.seed })),
  }
}

export default function LibraryPage() {
  const { toast } = useApp()
  const location = useLocation()
  const navigate = useNavigate()
  const requestedTab = new URLSearchParams(location.search).get('tab') === 'workflows'
    ? 'workflows'
    : (location.state as { tab?: LibraryTab } | null)?.tab
  const tab = requestedTab ?? 'assets'
  const [assets, setAssets] = useState<Asset[]>([])
  const [products, setProducts] = useState<Product[]>([])
  const [filter, setFilter] = useState<AssetFilter>('all')
  const [search, setSearch] = useState('')
  const [visibleCount, setVisibleCount] = useState(30)
  const [selected, setSelected] = useState<number[]>([])
  const [assetDetail, setAssetDetail] = useState<Asset | null>(null)
  const [uploadOpen, setUploadOpen] = useState(false)
  const [uploadName, setUploadName] = useState('')
  const [uploadFile, setUploadFile] = useState<File | null>(null)
  const [busy, setBusy] = useState(false)
  const [reusingAssetId, setReusingAssetId] = useState<number | null>(null)
  const reuseRequest = useRef<AbortController | null>(null)
  const [assetsLoading, setAssetsLoading] = useState(true)
  const [staticLoading, setStaticLoading] = useState(true)

  const [productOpen, setProductOpen] = useState(false)
  const [productEdit, setProductEdit] = useState<Product | null>(null)
  const [productForm, setProductForm] = useState({ name: '', description: '', seed: 0 })
  const [productImages, setProductImages] = useState<ProductImage[]>([])
  const [productImageUrl, setProductImageUrl] = useState('')
  const productUploadRef = useRef<HTMLInputElement>(null)

  const [confirmDelete, setConfirmDelete] = useState<{ type: 'asset' | 'batch' | 'product'; id?: number; label: string } | null>(null)

  const loadStatic = useCallback(async () => {
    setStaticLoading(true)
    try {
      setProducts((await api<Product[]>('/products')) ?? [])
    } catch (error) {
      toast(error instanceof Error ? error.message : '资产数据加载失败', 'error')
    } finally {
      setStaticLoading(false)
    }
  }, [toast])

  useEffect(() => {
    void loadStatic()
  }, [loadStatic])

  useEffect(() => () => reuseRequest.current?.abort(), [])

  useEffect(() => {
    const controller = new AbortController()
    const query = new URLSearchParams()
    if (filter !== 'all') query.set('kind', filter)
    if (search.trim()) query.set('q', search.trim())
    setVisibleCount(30)
    setAssetsLoading(true)
    const timer = window.setTimeout(() => {
      void api<Asset[]>(`/assets?${query.toString()}`, { signal: controller.signal })
        .then((data) => {
          if (controller.signal.aborted) return
          setAssets(data)
          const visibleIds = new Set(data.map((asset) => asset.id))
          setSelected((current) => current.filter((id) => visibleIds.has(id)))
        })
        .catch((error) => {
          if (controller.signal.aborted) return
          toast(error instanceof Error ? error.message : '资产筛选失败', 'error')
        })
        .finally(() => {
          if (!controller.signal.aborted) setAssetsLoading(false)
        })
    }, search.trim() ? 280 : 0)
    return () => {
      controller.abort()
      window.clearTimeout(timer)
    }
  }, [filter, search, toast])

  const uploadAsset = async () => {
    if (!uploadFile) return toast('请选择需要上传的文件', 'error')
    if (uploadFile.type.startsWith('image/') && uploadFile.size > MAX_IMAGE_BYTES) {
      return toast('图片大小不能超过 20MB', 'error')
    }
    setBusy(true)
    try {
      const form = new FormData()
      form.append('file', uploadFile)
      if (uploadName.trim()) form.append('name', uploadName.trim())
      const row = await api<Asset>('/assets/upload', { method: 'POST', body: form })
      setAssets((current) => [row, ...current])
      setUploadOpen(false)
      setUploadName('')
      setUploadFile(null)
      toast('素材已上传并转存云端对象存储', 'success')
    } catch (error) {
      toast(error instanceof Error ? error.message : '上传失败', 'error')
    } finally {
      setBusy(false)
    }
  }

  const chooseUploadFile = (file: File | null) => {
    if (file && file.type.startsWith('image/') && file.size > MAX_IMAGE_BYTES) {
      toast('图片大小不能超过 20MB', 'error')
      return
    }
    setUploadFile(file)
    if (file && (!uploadName.trim() || uploadName === uploadFile?.name)) {
      setUploadName(file.name)
    }
  }

  const deleteAsset = async (id: number) => {
    if (busy) return
    setBusy(true)
    try {
      await del(`/assets/${id}`)
      setAssets((current) => current.filter((asset) => asset.id !== id))
      setSelected((current) => current.filter((item) => item !== id))
      setAssetDetail(null)
      setConfirmDelete(null)
      toast('素材已删除')
    } catch (error) {
      toast(error instanceof Error ? error.message : '删除失败', 'error')
    } finally {
      setBusy(false)
    }
  }

  const batchDelete = async () => {
    if (busy || !selected.length) return
    setBusy(true)
    try {
      await post('/assets/batch-delete', { ids: selected })
      setAssets((current) => current.filter((asset) => !selected.includes(asset.id)))
      setSelected([])
      setConfirmDelete(null)
      toast('已批量删除所选素材')
    } catch (error) {
      toast(error instanceof Error ? error.message : '批量删除失败', 'error')
    } finally {
      setBusy(false)
    }
  }

  const downloadZip = async () => {
    if (busy) return
    if (!selected.length) return toast('请先选择要打包的素材', 'error')
    setBusy(true)
    try {
      const res = await fetch(`/api/v1/assets/zip?ids=${selected.join(',')}`, {
        headers: { Authorization: `Bearer ${getToken() || ''}` },
      })
      if (!res.ok) {
        const payload = await res.json().catch(() => null)
        throw new Error(payload?.message || 'ZIP 打包失败')
      }
      const blob = await res.blob()
      const url = URL.createObjectURL(blob)
      const anchor = document.createElement('a')
      anchor.href = url
      anchor.download = `sparkstudio-assets-${Date.now()}.zip`
      anchor.click()
      window.setTimeout(() => URL.revokeObjectURL(url), 30_000)
      toast('ZIP 已开始下载', 'success')
    } catch (error) {
      toast(error instanceof Error ? error.message : 'ZIP 下载失败', 'error')
    } finally {
      setBusy(false)
    }
  }

  const openProduct = (product?: Product) => {
    setProductEdit(product || null)
    setProductForm({
      name: product?.name || '',
      description: product?.description || '',
      seed: product?.seed || 0,
    })
    setProductImages(product?.images.slice().sort((a, b) => (a.sortOrder || 0) - (b.sortOrder || 0)) || [])
    setProductOpen(true)
  }

  const addProductImageByUrl = () => {
    if (!productImageUrl.trim()) return
    setProductImages((current) => [
      ...current,
      { name: `参考图_${String(current.length + 1).padStart(2, '0')}.png`, url: productImageUrl.trim(), seed: current.length % 6 },
    ])
    setProductImageUrl('')
  }

  const uploadProductImages = async (files: FileList | null) => {
    if (!files?.length) return
    const picked = Array.from(files)
    const oversized = picked.find((file) => file.size > MAX_IMAGE_BYTES)
    if (oversized) {
      toast(`「${oversized.name}」超过 20MB，请压缩后再上传`, 'error')
      if (productUploadRef.current) productUploadRef.current.value = ''
      return
    }
    setBusy(true)
    try {
      const uploaded: ProductImage[] = []
      for (const file of picked) {
        const form = new FormData()
        form.append('file', file)
        const row = await api<Asset>('/assets/upload', { method: 'POST', body: form })
        uploaded.push({ name: row.name, url: row.url, seed: row.seed })
      }
      setProductImages((current) => [...current, ...uploaded])
      toast(`已上传 ${uploaded.length} 张商品参考图`, 'success')
    } catch (error) {
      toast(error instanceof Error ? error.message : '参考图上传失败', 'error')
    } finally {
      setBusy(false)
      if (productUploadRef.current) productUploadRef.current.value = ''
    }
  }

  const moveProductImage = (index: number, direction: -1 | 1) => {
    setProductImages((current) => {
      const target = index + direction
      if (target < 0 || target >= current.length) return current
      const next = current.slice()
      const [row] = next.splice(index, 1)
      next.splice(target, 0, row)
      return next
    })
  }

  const saveProduct = async () => {
    if (!productForm.name.trim()) return toast('商品名称不能为空', 'error')
    setBusy(true)
    try {
      const body = {
        ...productForm,
        name: productForm.name.trim(),
        images: productImages.map((image) => ({ name: image.name, url: image.url || '', seed: image.seed })),
      }
      const row = productEdit ? await put<Product>(`/products/${productEdit.id}`, body) : await post<Product>('/products', body)
      setProducts((current) => (productEdit ? current.map((item) => (item.id === row.id ? row : item)) : [row, ...current]))
      setProductOpen(false)
      toast(productEdit ? '商品已更新' : '商品已创建', 'success')
    } catch (error) {
      toast(error instanceof Error ? error.message : '商品保存失败', 'error')
    } finally {
      setBusy(false)
    }
  }

  const removeProduct = async (id: number) => {
    if (busy) return
    setBusy(true)
    try {
      await del(`/products/${id}`)
      setProducts((current) => current.filter((item) => item.id !== id))
      setConfirmDelete(null)
      toast('商品已删除')
    } catch (error) {
      toast(error instanceof Error ? error.message : '商品删除失败', 'error')
    } finally {
      setBusy(false)
    }
  }

  const reuseAsset = async (asset: Asset) => {
    if (reuseRequest.current) return
    const fallbackTool = asset.kind === 'video' ? 'video' : asset.kind === 'markdown' ? 'article' : 'image'
    const fallbackReferences = asset.url && (asset.kind === 'image' || asset.kind === 'video') ? [asset] : []
    const fallbackPrompt = {
      video: `参考资产「${asset.name}」的节奏与主体，重新生成一条短视频。`,
      article: `参考资产「${asset.name}」的内容结构，重新创作一篇公众号长文。`,
      image: `参考资产「${asset.name}」的商品主体、构图与风格，再次创作一张商业图片。`,
    }[fallbackTool]
    const routeState: StudioRouteState = { tool: fallbackTool, references: fallbackReferences, prompt: fallbackPrompt }
    if (!asset.jobId) {
      navigate('/studio', { state: routeState })
      return
    }

    const controller = new AbortController()
    reuseRequest.current = controller
    setReusingAssetId(asset.id)
    try {
      const { job, params, references } = await api<{
        job: StudioJob
        params: { videoMode?: string; references?: { id?: string | number; assetId?: string | number }[] } | null
        references?: (Asset | null)[]
      }>(`/studio/jobs/${asset.jobId}?includeReferences=1`, { signal: controller.signal })
      if (controller.signal.aborted) return
      const originalTool = job.tool === 'similar' ? 'image_variation' : job.tool
      if (originalTool === 'article' || STUDIO_TOOLS.some((tool) => tool.id === originalTool)) {
        routeState.tool = originalTool
      }
      routeState.prompt = job.prompt
      if (job.modelSource === 'platform' && job.modelId) routeState.modelValue = `platform:${job.modelId}`
      if (job.modelSource === 'custom' && job.userProviderId && job.modelId) {
        routeState.modelValue = `custom:${job.userProviderId}:${job.modelId}`
      }
      if (originalTool === 'video' && params?.videoMode === 'first_last_frame') {
        routeState.videoMode = 'first_last_frame'
      }
      let originalReferences = references ?? []
      if (!references && params?.references?.length) {
        const availableAssets = await api<Asset[]>('/assets', { signal: controller.signal })
        if (controller.signal.aborted) return
        const byId = new Map(availableAssets.filter((item) => item.url).map((item) => [String(item.id), item]))
        originalReferences = params.references.map((reference) => byId.get(String(reference?.id ?? reference?.assetId)) ?? null)
      }
      const firstMissing = originalReferences.indexOf(null)
      if (firstMissing !== -1) {
        toast('部分原参考素材已不可用，请在创作页重新选择。')
      }
      if (originalReferences.length || !['image', 'video'].includes(routeState.tool || '')) {
        routeState.references = originalReferences
          .slice(0, firstMissing === -1 ? originalReferences.length : firstMissing)
          .filter((reference): reference is Asset => reference !== null)
      }
    } catch (error) {
      if (controller.signal.aborted) return
      if (!(error instanceof ApiError && error.status === 404)) {
        toast(error instanceof Error ? error.message : '读取原创作任务失败，请重试', 'error')
        return
      }
    } finally {
      reuseRequest.current = null
      if (!controller.signal.aborted) setReusingAssetId(null)
    }
    navigate('/studio', { state: routeState })
  }

  return (
    <section id="view-library" className="view-section active" aria-label="个人资产商品与计划">
      <div className="page-head">
        <div>
          <h1 className="page-title">资产 · 商品 · 自动化计划</h1>
          <p className="page-sub">管理个人云端对象存储素材、多图商品资料及自动化流水线，支持完整增删改查。</p>
        </div>
        <div className="tabs-bar">
          {[
            ['assets', '个人资产库'],
            ['products', '我的商品库'],
            ['workflows', '自动化流水线'],
          ].map(([key, label]) => (
            <button key={key} type="button" className={`tab-btn ${tab === key ? 'active' : ''}`} onClick={() => {
              if (key === 'workflows') navigate('/library?tab=workflows', { replace: true })
              else navigate('/library', { replace: true, state: { tab: key } })
            }}>
              {label}
            </button>
          ))}
        </div>
      </div>

      {tab === 'assets' ? (
        <>
          <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 12, flexWrap: 'wrap', marginBottom: 16 }}>
            <div className="chip-row" style={{ flex: 1 }}>
              {(['all', 'image', 'video'] as AssetFilter[]).map((kind) => (
                <button key={kind} type="button" className={`chip ${filter === kind ? 'active' : ''}`} onClick={() => setFilter(kind)}>
                  {KIND_LABELS[kind] === '全部类型' ? '全部' : KIND_LABELS[kind]}
                </button>
              ))}
              <input
                className="input"
                style={{ height: 34, maxWidth: 240, fontSize: 12.5 }}
                value={search}
                onChange={(event) => setSearch(event.target.value)}
                placeholder="搜索素材文件名..."
              />
            </div>
            <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap' }}>
              <button type="button" className="btn btn-outline btn-sm" onClick={() => void downloadZip()} disabled={!selected.length}>
                批量 ZIP 下载 ({selected.length})
              </button>
              <button type="button" className="btn btn-danger-outline btn-sm" onClick={() => setConfirmDelete({ type: 'batch', label: `所选 ${selected.length} 项素材` })} disabled={!selected.length}>
                批量删除
              </button>
              <button type="button" className="btn btn-accent btn-sm" onClick={() => setUploadOpen(true)}>
                + 上传素材
              </button>
            </div>
          </div>

          {assetsLoading ? (
            <LibrarySkeleton />
          ) : assets.length ? (
            <>
              <div className="grid-5">
                {assets.slice(0, visibleCount).map((asset) => {
                  const checked = selected.includes(asset.id)
                  const previewable = asset.kind === 'image' && Boolean(asset.url)
                  return (
                    <article key={asset.id} className="aligned-card media-list-card" style={{ borderColor: checked ? 'var(--accent)' : undefined, background: checked ? 'var(--accent-soft)' : undefined }}>
                      <div
                        className={`art-thumb${asset.kind === 'video' ? ' video-art-thumb' : ''}${previewable ? ' is-previewable' : ''}`}
                        role={previewable ? 'button' : undefined}
                        tabIndex={previewable ? 0 : undefined}
                        aria-label={previewable ? `查看「${asset.name}」大图` : undefined}
                        onClick={previewable ? () => setAssetDetail(asset) : undefined}
                        onKeyDown={
                          previewable
                            ? (event) => {
                                if (event.key === 'Enter' || event.key === ' ') {
                                  event.preventDefault()
                                  setAssetDetail(asset)
                                }
                              }
                            : undefined
                        }
                      >
                        <Artwork seed={asset.seed} label={asset.name} sublabel={`${asset.source} · ${asset.size}`} url={asset.url} kind={asset.kind} fit="contain" />
                        <div className="thumb-overlay-top">
                          <span className="thumb-pill">{(asset.kind || 'file').toUpperCase()}</span>
                          <button
                            type="button"
                            className="thumb-pill"
                            style={{ pointerEvents: 'auto', cursor: 'pointer', background: checked ? 'var(--accent)' : 'rgba(9,9,11,0.72)' }}
                            onClick={(event) => {
                              event.stopPropagation()
                              setSelected((current) =>
                                checked ? current.filter((id) => id !== asset.id) : [...new Set([...current, asset.id])],
                              )
                            }}
                          >
                            {checked ? '已选' : '多选'}
                          </button>
                        </div>
                      </div>
                      <div className="card-body-flex">
                        <h3 className="media-card-title" title={asset.name}>{asset.name}</h3>
                        <div className="media-card-meta">
                          {asset.source} · {asset.size} · {relativeTime(asset.createdAt)}
                        </div>
                      </div>
                      <div className="card-footer-stick">
                        <button type="button" className="btn btn-danger-outline btn-sm" onClick={() => setConfirmDelete({ type: 'asset', id: asset.id, label: asset.name })}>
                          删除
                        </button>
                        <button type="button" className="btn btn-outline btn-sm" disabled={reusingAssetId !== null} onClick={() => void reuseAsset(asset)}>
                          {reusingAssetId === asset.id ? '正在带入…' : '再次创作'}
                        </button>
                      </div>
                    </article>
                  )
                })}
              </div>
              {assets.length > visibleCount ? (
                <div style={{ display: 'flex', justifyContent: 'center', marginTop: 16 }}>
                  <button type="button" className="btn btn-outline" onClick={() => setVisibleCount((current) => current + 30)}>
                    加载更多（已显示 {Math.min(visibleCount, assets.length)} / {assets.length}）
                  </button>
                </div>
              ) : null}
            </>
          ) : (
            <EmptyState>当前筛选下暂无素材。上传商品图或完成一次 AI 创作后，产物会自动归档到这里。</EmptyState>
          )}
        </>
      ) : null}

      {tab === 'products' ? (
        <>
          <div className="page-head">
            <div>
              <h2 style={{ margin: 0, fontSize: 18 }}>我的商品资料库</h2>
              <p className="page-sub">支持商品多图上传、顺序调整和完整编辑，复刻与套图任务会优先使用这些参考图。</p>
            </div>
            <button type="button" className="btn btn-accent" onClick={() => openProduct()}>
              + 新增商品
            </button>
          </div>
          {staticLoading ? (
            <LibrarySkeleton cards={5} />
          ) : products.length ? (
            <div className="grid-5">
              {products.map((product) => (
                <article key={product.id} className="aligned-card media-list-card">
                  <div className="art-thumb product-art-thumb">
                    <Artwork seed={product.seed} label={product.name} sublabel={product.description || '商品资料'} url={product.images[0]?.url} fit="contain" />
                  </div>
                  <div className="card-body-flex">
                    <div className="media-card-heading">
                      <h3 className="media-card-title" title={product.name}>{product.name}</h3>
                      <span className="badge tabular">{product.images.length} 图</span>
                    </div>
                    <p className="media-card-meta">{product.description || '暂无商品描述'}</p>
                  </div>
                  <div className="card-footer-stick">
                    <button type="button" className="btn btn-outline btn-sm" onClick={() => openProduct(product)}>
                      编辑多图
                    </button>
                    <button type="button" className="btn btn-danger-outline btn-sm" onClick={() => setConfirmDelete({ type: 'product', id: product.id, label: product.name })}>
                      删除
                    </button>
                  </div>
                </article>
              ))}
            </div>
          ) : (
            <EmptyState>还没有商品资料。新建商品并上传多张参考图后，可用于复刻、POD 套图与 AI 穿衣。</EmptyState>
          )}
        </>
      ) : null}

      {tab === 'workflows' ? <WorkflowPanel onPreviewAsset={setAssetDetail} /> : null}

      <Modal
        open={uploadOpen}
        title="上传素材到个人资产库"
        onClose={() => setUploadOpen(false)}
        footer={
          <>
            <button type="button" className="btn btn-outline" onClick={() => setUploadOpen(false)}>
              取消
            </button>
            <button type="button" className="btn btn-accent" onClick={() => void uploadAsset()} disabled={busy || !uploadFile}>
              {busy ? '上传中…' : '上传'}
            </button>
          </>
        }
      >
        <div className="field">
          <span className="field-label">素材文件</span>
          <label
            className={`asset-upload-dropzone${uploadFile ? ' has-file' : ''}`}
            onDragOver={(event) => event.preventDefault()}
            onDrop={(event) => {
              event.preventDefault()
              chooseUploadFile(event.dataTransfer.files?.[0] || null)
            }}
          >
            <input
              className="asset-upload-input"
              type="file"
              accept="image/*,video/*,.md,.txt"
              onClick={(event) => {
                event.currentTarget.value = ''
              }}
              onChange={(event) => chooseUploadFile(event.target.files?.[0] || null)}
            />
            <span className="asset-upload-icon" aria-hidden="true">
              <UploadIcon size={22} />
            </span>
            <span className="asset-upload-copy">
              <strong>{uploadFile ? uploadFile.name : '点击选择文件或拖拽到这里'}</strong>
              <small>
                {uploadFile
                  ? `${formatFileSize(uploadFile.size)} · 点击可重新选择`
                  : '图片 / 视频 / Markdown，图片 ≤ 20MB，视频 ≤ 200MB'}
              </small>
            </span>
            <span className="asset-upload-action">{uploadFile ? '重新选择' : '浏览文件'}</span>
          </label>
        </div>
        <div className="field">
          <span className="field-label">资产显示名称</span>
          <input className="input" value={uploadName} onChange={(event) => setUploadName(event.target.value)} placeholder="例如：夏季防晒衣主图-01" />
        </div>
        <div className="help-text">文件会由后端写入已启用的 OSS / TOS / COS；未配置对象存储的开发环境会落到本地临时目录。</div>
      </Modal>

      <Modal wide className="asset-detail-modal" open={Boolean(assetDetail)} title="素材详情" onClose={() => setAssetDetail(null)} footer={
        assetDetail ? (
          <>
            <button
              type="button"
              className="btn btn-danger-outline"
              onClick={() => setConfirmDelete({ type: 'asset', id: assetDetail.id, label: assetDetail.name })}
            >
              删除素材
            </button>
            {assetDetail.url ? (
              <a className="btn btn-accent" href={assetDetail.url} target="_blank" rel="noreferrer">
                打开原文件
              </a>
            ) : null}
          </>
        ) : null
      }>
        {assetDetail ? (
          <>
            <h3 className="media-detail-title">{assetDetail.name}</h3>
            <div className="art-thumb asset-detail-stage" style={{ margin: 0 }}>
              <Artwork seed={assetDetail.seed} label={assetDetail.name} sublabel={`${assetDetail.source} · ${assetDetail.size}`} url={assetDetail.url} kind={assetDetail.kind} fit="contain" />
            </div>
            <div className="grid-3" style={{ gap: 10 }}>
              <div className="card" style={{ padding: 10 }}>
                <div className="help-text">类型</div>
                <strong>{KIND_LABELS[assetDetail.kind] || assetDetail.kind}</strong>
              </div>
              <div className="card" style={{ padding: 10 }}>
                <div className="help-text">来源</div>
                <strong>{assetDetail.source}</strong>
              </div>
              <div className="card" style={{ padding: 10 }}>
                <div className="help-text">生成时间</div>
                <strong>{ymd(assetDetail.createdAt)}</strong>
              </div>
            </div>
            <div className="help-text">关联任务：{assetDetail.jobId ? `#${assetDetail.jobId}` : '手动上传'} · 资产仅当前账号可见。</div>
          </>
        ) : null}
      </Modal>

      <Modal
        open={productOpen}
        title={productEdit ? '编辑商品资料' : '新增商品资料'}
        onClose={() => setProductOpen(false)}
        wide
        footer={
          <>
            <button type="button" className="btn btn-outline" onClick={() => setProductOpen(false)}>
              取消
            </button>
            <button type="button" className="btn btn-accent" onClick={() => void saveProduct()} disabled={busy}>
              {busy ? '保存中…' : '保存商品'}
            </button>
          </>
        }
      >
        <div className="field">
          <span className="field-label">商品名称</span>
          <input className="input" value={productForm.name} onChange={(event) => setProductForm((current) => ({ ...current, name: event.target.value }))} placeholder="如：冰感原纱防晒衣" />
        </div>
        <div className="field">
          <span className="field-label">商品描述与核心卖点</span>
          <textarea className="textarea" value={productForm.description} onChange={(event) => setProductForm((current) => ({ ...current, description: event.target.value }))} placeholder="版型、面料、使用场景与差异化卖点..." />
        </div>
        <div className="field">
          <span className="field-label">
            <span>商品参考图（最多 8 张，排序会影响生成优先级）</span>
            <button type="button" className="text-button" onClick={() => productUploadRef.current?.click()}>
              + 上传本地图片
            </button>
          </span>
          <input ref={productUploadRef} type="file" accept="image/*" multiple className="file-input-hidden" onChange={(event) => void uploadProductImages(event.target.files)} />
          <div style={{ display: 'flex', gap: 8 }}>
            <input className="input" value={productImageUrl} onChange={(event) => setProductImageUrl(event.target.value)} placeholder="也可粘贴图片 URL" />
            <button type="button" className="btn btn-outline" onClick={addProductImageByUrl}>
              添加 URL
            </button>
          </div>
          <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
            {productImages.length ? (
              productImages.map((image, index) => (
                <div key={`${image.url}-${index}`} style={{ display: 'grid', gridTemplateColumns: '52px minmax(0,1fr) auto', gap: 10, alignItems: 'center', padding: 8, border: '1px solid var(--border)', borderRadius: 10, background: 'var(--bg)' }}>
                  <div className="art-thumb square" style={{ margin: 0 }}>
                    <Artwork seed={image.seed} label="" sublabel="" url={image.url} fit="contain" />
                  </div>
                  <input
                    className="input"
                    value={image.name}
                    onChange={(event) =>
                      setProductImages((current) => current.map((row, idx) => (idx === index ? { ...row, name: event.target.value } : row)))
                    }
                  />
                  <div style={{ display: 'flex', gap: 4 }}>
                    <button type="button" className="btn btn-outline btn-sm" onClick={() => moveProductImage(index, -1)} disabled={index === 0}>
                      ↑
                    </button>
                    <button type="button" className="btn btn-outline btn-sm" onClick={() => moveProductImage(index, 1)} disabled={index === productImages.length - 1}>
                      ↓
                    </button>
                    <button type="button" className="btn btn-danger-outline btn-sm" onClick={() => setProductImages((current) => current.filter((_, idx) => idx !== index))}>
                      删除
                    </button>
                  </div>
                </div>
              ))
            ) : (
              <EmptyState>尚未添加参考图。可上传本地图片或粘贴已转存到对象存储的图片 URL。</EmptyState>
            )}
          </div>
        </div>
      </Modal>

      <ConfirmModal
        open={Boolean(confirmDelete)}
        title="确认删除"
        description={
          confirmDelete?.type === 'batch'
            ? `将永久删除 ${confirmDelete.label}，此操作不可恢复。`
            : `将永久删除「${confirmDelete?.label || ''}」，此操作不可恢复。`
        }
        confirmText="确认删除"
        danger
        onCancel={() => setConfirmDelete(null)}
        onConfirm={() => {
          if (!confirmDelete) return
          if (confirmDelete.type === 'asset' && confirmDelete.id) void deleteAsset(confirmDelete.id)
          if (confirmDelete.type === 'batch') void batchDelete()
          if (confirmDelete.type === 'product' && confirmDelete.id) void removeProduct(confirmDelete.id)
        }}
      />
    </section>
  )
}
