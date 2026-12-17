import { lazy, useEffect, useLayoutEffect, useRef, useState, type FormEvent } from 'react'
import { Link, Navigate, useLocation, useNavigate, useParams, useSearchParams } from 'react-router-dom'
import { api, ApiError } from '../api'
import { useApp } from '../AppContext'
import { EmptyState, Modal } from '../components'
import { ArrowRightIcon, CloneIcon, PlusIcon, SearchIcon, StudioIcon, UploadIcon } from '../icons'
import type { InspirationUploadPolicy } from '../types'

const StudioPage = lazy(() => import('./StudioPage'))

type InspirationCard = {
  id: number
  title: string
  category: string
  kind: 'single_image' | 'image' | 'video'
  mediaCount: number
  coverUrl: string
}

type InspirationMedia = { id: string; name: string; url: string }
type InspirationDetail = InspirationCard & { media: InspirationMedia[]; coverIndex: number; submittedName?: string }
type ListResponse = { items: InspirationCard[]; hasMore: boolean; categories: string[] }

const REDUCED_MOTION_QUERY = '(prefers-reduced-motion: reduce)'

let sharedReducedMotion: boolean | null = null
const reducedMotionListeners = new Set<(matches: boolean) => void>()
let reducedMotionMedia: MediaQueryList | null = null

function getReducedMotion() {
  if (sharedReducedMotion === null && typeof window !== 'undefined') {
    reducedMotionMedia = window.matchMedia(REDUCED_MOTION_QUERY)
    sharedReducedMotion = reducedMotionMedia.matches
    reducedMotionMedia.addEventListener('change', (event) => {
      sharedReducedMotion = event.matches
      reducedMotionListeners.forEach((listener) => listener(event.matches))
    })
  }
  return sharedReducedMotion ?? false
}

function useReducedMotion() {
  const [matches, setMatches] = useState(getReducedMotion)
  useEffect(() => {
    setMatches(getReducedMotion())
    reducedMotionListeners.add(setMatches)
    return () => {
      reducedMotionListeners.delete(setMatches)
    }
  }, [])
  return matches
}

let sharedVideoObserver: IntersectionObserver | null = null
const videoObserverCallbacks = new WeakMap<Element, (visible: boolean) => void>()

function observeVideoVisibility(el: HTMLVideoElement, onVisible: (visible: boolean) => void) {
  if (!sharedVideoObserver) {
    sharedVideoObserver = new IntersectionObserver((entries) => {
      for (const entry of entries) {
        videoObserverCallbacks.get(entry.target)?.(entry.isIntersecting)
      }
    })
  }
  videoObserverCallbacks.set(el, onVisible)
  sharedVideoObserver.observe(el)
  return () => {
    videoObserverCallbacks.delete(el)
    sharedVideoObserver?.unobserve(el)
  }
}

function mediaLabel(item: InspirationCard) {
  if (item.kind === 'video') return '视频'
  return item.kind === 'single_image' ? '单图' : `${item.mediaCount} 张图片`
}

function Cover({ item }: { item: InspirationCard }) {
  const [ratio, setRatio] = useState(4 / 3)
  const [unavailable, setUnavailable] = useState(false)
  const reducedMotion = useReducedMotion()
  const videoRef = useRef<HTMLVideoElement>(null)
  const updateRatio = (width: number, height: number) => {
    if (width > 0 && height > 0) setRatio(width / height)
  }

  useEffect(() => {
    const video = videoRef.current
    if (!video || reducedMotion) {
      video?.pause()
      return
    }
    const unobserve = observeVideoVisibility(video, (visible) => {
      if (visible) {
        void video.play().catch(() => undefined)
      } else {
        video.pause()
      }
    })
    return () => {
      unobserve()
      video.pause()
    }
  }, [item.coverUrl, item.kind, reducedMotion, unavailable])

  return (
    <div className="inspiration-cover" style={{ aspectRatio: ratio }}>
      {!item.coverUrl || unavailable ? (
        <div className="inspiration-cover-fallback" aria-hidden="true"><StudioIcon size={24} /></div>
      ) : item.kind === 'video' ? (
        <video
          ref={videoRef}
          src={item.coverUrl}
          muted
          loop
          preload="metadata"
          playsInline
          aria-hidden="true"
          onLoadedMetadata={({ currentTarget }) => updateRatio(currentTarget.videoWidth, currentTarget.videoHeight)}
          onError={() => setUnavailable(true)}
        />
      ) : (
        <img
          src={item.coverUrl}
          alt=""
          loading="lazy"
          decoding="async"
          onLoad={({ currentTarget }) => updateRatio(currentTarget.naturalWidth, currentTarget.naturalHeight)}
          onError={() => setUnavailable(true)}
        />
      )}
      <span className="inspiration-cover-label">
        {item.kind === 'video' ? <span className="inspiration-play" aria-hidden="true" /> : <StudioIcon size={14} />}
        {mediaLabel(item)}
      </span>
    </div>
  )
}

export function InspirationPage() {
  const [params, setParams] = useSearchParams()
  const submitted = params.get('q') ?? ''
  const category = params.get('category')?.trim() ?? ''
  const [categories, setCategories] = useState<string[]>([])
  const { user, config } = useApp()
  const navigate = useNavigate()
  const location = useLocation()
  const [uploadOpen, setUploadOpen] = useState(false)
  const [submissionsOpen, setSubmissionsOpen] = useState(false)
  const [galleryVersion, setGalleryVersion] = useState(0)
  const uploadPolicy = config?.inspirationUpload

  const applyFilters = (keyword: string, nextCategory: string) => {
    if (keyword === submitted && nextCategory === category) return
    const nextParams = new URLSearchParams()
    if (keyword) nextParams.set('q', keyword)
    if (nextCategory) nextParams.set('category', nextCategory)
    setParams(nextParams)
  }

  useEffect(() => {
    const state = location.state as { openInspirationUpload?: boolean } | null
    if (!state?.openInspirationUpload) return
    if (user && uploadPolicy?.enabled) setUploadOpen(true)
    navigate(location.pathname + location.search, { replace: true, state: null })
  }, [location.pathname, location.search, location.state, navigate, uploadPolicy?.enabled, user])

  const openUpload = () => {
    if (!user) {
      navigate('/login', {
        state: { from: '/inspiration', returnState: { openInspirationUpload: true } },
      })
      return
    }
    setUploadOpen(true)
  }

  return (
    <section className="view-section active inspiration-page">
      <header className="inspiration-header">
        <h1>灵感</h1>
        <div className="inspiration-header-tools">
          <InspirationSearch key={submitted} initialQuery={submitted} onSearch={(keyword) => applyFilters(keyword, category)} />
          {uploadPolicy?.enabled ? (
            <div className="inspiration-upload-entry">
              <button type="button" className="btn btn-outline" onClick={openUpload}>
                <UploadIcon size={16} />
                上传作品
              </button>
              {user ? (
                <button type="button" className="btn btn-outline btn-sm" onClick={() => setSubmissionsOpen(true)}>
                  我的投稿
                </button>
              ) : null}
            </div>
          ) : null}
        </div>
      </header>
      <div className="inspiration-filter" role="group" aria-label="作品分类">
        <button type="button" aria-pressed={!category} onClick={() => applyFilters(submitted, '')}>全部</button>
        {categories.map((name) => (
          <button key={name} type="button" aria-pressed={category === name} onClick={() => applyFilters(submitted, name)}>
            {name}
          </button>
        ))}
      </div>
      <InspirationGallery
        key={JSON.stringify([submitted, category, galleryVersion])}
        submitted={submitted}
        category={category}
        onCategories={setCategories}
        onClear={() => applyFilters('', '')}
      />
      <InspirationUploadDialog
        open={uploadOpen}
        policy={uploadPolicy}
        categories={[...new Set([...(uploadPolicy?.categories ?? []), ...categories])]}
        onClose={() => setUploadOpen(false)}
        onSubmitted={() => setGalleryVersion((v) => v + 1)}
      />
      <InspirationSubmissionsDialog open={submissionsOpen} onClose={() => setSubmissionsOpen(false)} />
    </section>
  )
}

function InspirationSearch({ initialQuery, onSearch }: { initialQuery: string; onSearch: (keyword: string) => void }) {
  const [query, setQuery] = useState(initialQuery)

  const search = (event: FormEvent) => {
    event.preventDefault()
    const keyword = query.trim()
    setQuery(keyword)
    onSearch(keyword)
  }

  return (
    <form className="inspiration-search" onSubmit={search} role="search">
      <button type="submit" aria-label="搜索">
        <SearchIcon size={16} />
      </button>
      <input type="search" maxLength={120} value={query} onChange={(event) => setQuery(event.target.value)} placeholder="搜索作品标题或分类" aria-label="搜索灵感" />
    </form>
  )
}

const UPLOAD_KINDS = {
  single_image: { label: '单图', hint: '上传 1 张 JPG / PNG / WebP / GIF。' },
  image: { label: '图片组', hint: '最多 12 张图片，共用一段创作说明。' },
  video: { label: '视频', hint: '上传 1 条 MP4 / WebM 视频。' },
}
type UploadKind = keyof typeof UPLOAD_KINDS
type UploadDraftFile = { id: string; file: File; preview: string }
type MySubmission = InspirationCard & {
  reviewStatus: string
  reviewNote: string
  submittedAt: string
  published: boolean
}

function InspirationUploadDialog({ open, policy, categories, onClose, onSubmitted }: {
  open: boolean
  policy?: InspirationUploadPolicy
  categories: string[]
  onClose: () => void
  onSubmitted: () => void
}) {
  const { refreshConfig, toast } = useApp()
  const [formVersion, setFormVersion] = useState<string | null>(null)
  const [agreedVersion, setAgreedVersion] = useState<string | null>(null)
  const [staleVersion, setStaleVersion] = useState<string | null>(null)
  const agreed = Boolean(policy?.enabled && policy.version && agreedVersion === policy.version)
  const [title, setTitle] = useState('')
  const [category, setCategory] = useState('')
  const [prompt, setPrompt] = useState('')
  const [kind, setKind] = useState<UploadKind>('single_image')
  const [files, setFiles] = useState<UploadDraftFile[]>([])
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const fileInput = useRef<HTMLInputElement>(null)
  const previews = useRef<Set<string>>(new Set())

  const clearPreviews = () => {
    previews.current.forEach((url) => URL.revokeObjectURL(url))
    previews.current.clear()
  }

  useEffect(() => {
    if (open) {
      setFormVersion(null)
      setAgreedVersion(null)
      setStaleVersion(null)
      setTitle('')
      setCategory('')
      setPrompt('')
      setKind('single_image')
      setFiles([])
      setBusy(false)
      setError('')
      clearPreviews()
    } else {
      clearPreviews()
      setFiles([])
    }
  }, [open])

  useEffect(() => () => clearPreviews(), [])

  const removeFile = (id: string) => {
    setFiles((current) => {
      const target = current.find((item) => item.id === id)
      if (target) {
        URL.revokeObjectURL(target.preview)
        previews.current.delete(target.preview)
      }
      return current.filter((item) => item.id !== id)
    })
  }

  const changeKind = (next: UploadKind) => {
    setKind(next)
    setError('')
    clearPreviews()
    setFiles([])
  }

  const addFiles = (picked: FileList | null) => {
    if (!picked?.length || !policy) return
    const list = Array.from(picked)
    if (fileInput.current) fileInput.current.value = ''
    const video = kind === 'video'
    const max = video ? 1 : kind === 'single_image' ? 1 : policy.maxImages
    const limitMB = video ? policy.maxVideoMB : policy.maxImageMB
    if (list.length + files.length > max) {
      setError(video || kind === 'single_image' ? `${UPLOAD_KINDS[kind].label}只能上传 1 个文件` : `图片组最多上传 ${max} 张图片`)
      return
    }
    const extensions = video ? /\.(mp4|webm)$/i : /\.(jpe?g|png|webp|gif)$/i
    const invalid = list.find((file) => !extensions.test(file.name) || file.size < 1 || file.size > limitMB * 1024 * 1024)
    if (invalid) {
      setError(`「${invalid.name}」格式不支持、内容为空或超过 ${limitMB} MB`)
      return
    }
    const additions = list.map((file) => {
      const preview = URL.createObjectURL(file)
      previews.current.add(preview)
      return { id: `${file.name}-${file.lastModified}-${Math.random().toString(36).slice(2, 8)}`, file, preview }
    })
    setError('')
    setFiles((current) => [...current, ...additions])
  }

  const refreshUploadPolicy = async (rejectedVersion: string) => {
    const latest = await refreshConfig()
    const next = latest?.inspirationUpload
    if (latest && !next?.enabled) {
      setError('投稿暂未开放。你的草稿仍保留在当前窗口。')
    } else if (!next?.version || next.version === rejectedVersion) {
      setError('暂时无法加载新版协议。你的草稿已保留，请重试。')
    } else {
      setStaleVersion(null)
      setError('上传协议已更新。你的草稿已保留，请阅读新版协议后重新确认。')
    }
  }

  const retryUploadPolicy = async () => {
    if (busy || staleVersion === null) return
    setBusy(true)
    setError('')
    try {
      await refreshUploadPolicy(staleVersion)
    } finally {
      setBusy(false)
    }
  }

  const submit = async () => {
    if (!policy || !agreed || staleVersion !== null || busy) return
    if (!title.trim()) return setError('请填写作品标题')
    if (!category.trim()) return setError('请填写作品分类')
    if (!files.length) return setError('请至少上传 1 个投稿文件')
    const form = new FormData()
    form.set('title', title.trim())
    form.set('category', category.trim())
    form.set('prompt', prompt.trim())
    form.set('kind', kind)
    form.set('mediaOrder', JSON.stringify(files.map(() => '')))
    form.set('agreementVersion', policy.version)
    files.forEach((item) => form.append('files', item.file))
    setBusy(true)
    setError('')
    try {
      await api('/inspiration-uploads', { method: 'POST', body: form })
      toast('作品已发布，现已展示在灵感广场', 'success')
      onClose()
      onSubmitted()
    } catch (err) {
      const message = err instanceof Error ? err.message : '投稿失败，请稍后重试'
      if (err instanceof ApiError && err.status === 409) {
        setFormVersion(null)
        setAgreedVersion(null)
        setStaleVersion(policy.version)
        await refreshUploadPolicy(policy.version)
      } else {
        setError(message)
      }
    } finally {
      setBusy(false)
    }
  }

  const reloadingPolicy = staleVersion !== null
  const agreementStep = !agreed || formVersion !== policy?.version || reloadingPolicy

  return (
    <Modal
      open={open && (Boolean(policy) || reloadingPolicy)}
      title={agreementStep ? '上传灵感作品' : '填写作品资料'}
      wide
      className="inspiration-upload-modal"
      closeDisabled={busy}
      onClose={onClose}
      footer={reloadingPolicy ? (
        <>
          <button type="button" className="btn btn-outline" disabled={busy} onClick={onClose}>取消</button>
          <button type="button" className="btn btn-primary" disabled={busy} onClick={() => void retryUploadPolicy()}>
            {busy ? '正在加载协议…' : '重试加载协议'}
          </button>
        </>
      ) : policy ? (
        agreementStep ? (
          <>
            <button type="button" className="btn btn-outline" disabled={busy} onClick={onClose}>取消</button>
            <button type="button" className="btn btn-primary" disabled={busy || !agreed} onClick={() => {
              setError('')
              setFormVersion(policy.version)
            }}>
              同意并继续
            </button>
          </>
        ) : (
          <>
            <button type="button" className="btn btn-outline" disabled={busy} onClick={() => setFormVersion(null)}>返回协议</button>
            <button type="button" className="btn btn-primary" disabled={busy} onClick={() => void submit()}>
              {busy ? '发布中…' : '确认发布'}
            </button>
          </>
        )
      ) : null}
    >
      {reloadingPolicy ? (
        <div className="inspiration-agreement">
          {busy ? <div role="status">正在加载新版上传协议，草稿已保留。</div>
            : <div className="inspiration-editor-error" role="alert">{error}</div>}
        </div>
      ) : !policy ? null : agreementStep ? (
        <div className="inspiration-agreement">
          {error ? <div className="inspiration-editor-error" role="alert">{error}</div> : null}
          <div className="inspiration-agreement-head">
            <strong>{policy.title}</strong>
            <span>提交后将直接展示在灵感广场，平台发现违规内容时有权下架。</span>
          </div>
          <div className="inspiration-agreement-content" tabIndex={0}>{policy.content}</div>
          <label className="inspiration-agreement-check">
            <input type="checkbox" checked={agreed} disabled={busy || !policy.enabled}
              onChange={(event) => setAgreedVersion(event.target.checked ? policy.version : null)} />
            <span>我已阅读并同意《{policy.title}》</span>
          </label>
        </div>
      ) : (
        <div className="inspiration-upload-form">
          {error ? <div className="inspiration-editor-error" role="alert">{error}</div> : null}
          <div className="grid-2">
            <label className="field">
              <span className="field-label">作品标题</span>
              <input className="input" maxLength={120} value={title} onChange={(event) => setTitle(event.target.value)}
                placeholder="例如：雪山露营冲锋衣组图" />
            </label>
            <label className="field">
              <span className="field-label">作品分类</span>
              <input className="input" list="inspiration-upload-categories" maxLength={48} value={category}
                onChange={(event) => setCategory(event.target.value)} placeholder="例如：户外服饰" />
              <datalist id="inspiration-upload-categories">
                {categories.map((item) => <option key={item} value={item} />)}
              </datalist>
            </label>
          </div>
          <div className="field">
            <span className="field-label">作品类型</span>
            <div className="inspiration-kind-tabs" role="group" aria-label="作品类型">
              {(Object.keys(UPLOAD_KINDS) as UploadKind[]).map((item) => (
                <button key={item} type="button" aria-pressed={kind === item} disabled={files.length > 0} onClick={() => changeKind(item)}>
                  {UPLOAD_KINDS[item].label}
                </button>
              ))}
            </div>
            <span className="help-text">{UPLOAD_KINDS[kind].hint} 单张图片不超过 {policy.maxImageMB} MB，视频不超过 {policy.maxVideoMB} MB。</span>
          </div>
          <div className="inspiration-upload-picker">
            <div>
              <strong>投稿文件</strong>
              <p>支持 JPG、PNG、WebP、GIF 图片或 MP4、WebM 视频。</p>
            </div>
            <button type="button" className="btn btn-outline btn-sm" onClick={() => fileInput.current?.click()}>
              <PlusIcon size={15} />
              选择文件
            </button>
            <input
              ref={fileInput}
              type="file"
              hidden
              accept={kind === 'video' ? '.mp4,.webm' : '.jpg,.jpeg,.png,.webp,.gif'}
              multiple={kind === 'image'}
              onChange={(event) => addFiles(event.target.files)}
            />
          </div>
          {files.length ? (
            <div className="inspiration-upload-previews">
              {files.map((item) => (
                <figure key={item.id}>
                  {kind === 'video'
                    ? <video src={item.preview} muted preload="metadata" />
                    : <img src={item.preview} alt={item.file.name} />}
                  <figcaption title={item.file.name}>{item.file.name}</figcaption>
                  <button type="button" className="text-button danger" onClick={() => removeFile(item.id)}>移除</button>
                </figure>
              ))}
            </div>
          ) : (
            <div className="inspiration-upload-empty">
              <strong>还没有选择文件</strong>
              <span>选择后会在这里预览，提交前可随时移除。</span>
            </div>
          )}
          <label className="field">
            <span className="field-label">
              <span>创作说明（选填）</span>
              <span className="help-text tabular">{prompt.length} / 4000</span>
            </span>
            <textarea
              className="input"
              rows={4}
              maxLength={4000}
              value={prompt}
              onChange={(event) => setPrompt(event.target.value)}
              placeholder="介绍创作思路、提示词或使用场景，发布后会用于「做同款」。"
            />
          </label>
        </div>
      )}
    </Modal>
  )
}

function InspirationSubmissionsDialog({ open, onClose }: { open: boolean; onClose: () => void }) {
  const [items, setItems] = useState<MySubmission[]>([])
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')

  useEffect(() => {
    if (!open) return
    const request = new AbortController()
    setLoading(true)
    setError('')
    api<MySubmission[]>('/inspiration-uploads', { signal: request.signal })
      .then((data) => !request.signal.aborted && setItems(data))
      .catch((err) => !request.signal.aborted && setError(err instanceof Error ? err.message : '投稿记录加载失败'))
      .finally(() => !request.signal.aborted && setLoading(false))
    return () => request.abort()
  }, [open])

  return (
    <Modal open={open} title="我的投稿" wide onClose={onClose}>
      {loading ? <div className="inspiration-loading" role="status">正在加载投稿记录…</div>
        : error ? <div className="inspiration-editor-error" role="alert">{error}</div>
          : items.length ? (
            <div className="inspiration-submission-list">
              {items.map((item) => {
                const status = item.published ? '已发布' : item.reviewStatus === 'rejected' ? '未通过' : '待审核'
                return (
                  <article key={item.id} className={`inspiration-submission ${status === '未通过' ? 'is-rejected' : ''}`}>
                    <div className="inspiration-submission-cover">
                      {item.coverUrl ? <img src={item.coverUrl} alt="" /> : <StudioIcon size={20} />}
                    </div>
                    <div className="inspiration-submission-copy">
                      <strong>{item.title}</strong>
                      <span>{item.category || '未分类'} · {mediaLabel(item)}</span>
                      {item.reviewNote && !item.published ? <p>{item.reviewNote}</p> : null}
                    </div>
                    <span className={`badge ${item.published ? 'badge-success' : status === '未通过' ? 'badge-danger' : 'badge-warning'}`}>{status}</span>
                  </article>
                )
              })}
            </div>
          ) : (
            <div className="inspiration-upload-empty">
              <strong>还没有投稿记录</strong>
              <span>提交作品后可以在这里查看已发布记录。</span>
            </div>
          )}
    </Modal>
  )
}

function InspirationGallery({ submitted, category, onCategories, onClear }: {
  submitted: string
  category: string
  onCategories: (categories: string[]) => void
  onClear: () => void
}) {
  const [items, setItems] = useState<InspirationCard[]>([])
  const [page, setPage] = useState(0)
  const [hasMore, setHasMore] = useState(false)
  const [loading, setLoading] = useState(true)
  const [preparing, setPreparing] = useState(true)
  const [error, setError] = useState('')
  const requestRef = useRef<AbortController | null>(null)

  const load = async (nextPage: number) => {
    requestRef.current?.abort()
    const request = new AbortController()
    requestRef.current = request
    setLoading(true)
    setError('')
    const params = new URLSearchParams({ page: String(nextPage) })
    if (submitted) params.set('q', submitted)
    if (category) params.set('category', category)
    try {
      const data = await api<ListResponse>(`/public/inspirations?${params}`, { signal: request.signal })
      if (request.signal.aborted) return
      onCategories(data.categories ?? [])
      setItems((current) => {
        if (nextPage === 1) return data.items
        const existing = new Set(current.map((item) => item.id))
        return [...current, ...data.items.filter((item) => !existing.has(item.id))]
      })
      setHasMore(data.hasMore)
      setPage(nextPage)
    } catch (err) {
      if (!request.signal.aborted) setError(err instanceof Error ? err.message : '灵感加载失败')
    } finally {
      if (!request.signal.aborted) {
        setLoading(false)
        setPreparing(false)
      }
    }
  }

  useEffect(() => {
    void load(1)
    return () => requestRef.current?.abort()
  }, [submitted, category])

  return (
    <div className="inspiration-gallery">
      {error ? (
        <div className="inspiration-more" role="alert">
          <span>{error}</span>
          <button className="btn btn-outline btn-sm" type="button" onClick={() => void load(page + 1)}>重试</button>
        </div>
      ) : null}
      {items.length ? (
        <>
          <InspirationMasonry items={items} />
          {hasMore && !error ? (
            <div className="inspiration-more">
              <button className="btn btn-outline" type="button" disabled={loading} onClick={() => void load(page + 1)}>
                {loading ? '加载中…' : '加载更多'}
              </button>
            </div>
          ) : null}
        </>
      ) : !error ? (
        preparing ? null : (
          <div className="inspiration-empty">
            {submitted || category ? '没有符合条件的作品' : '暂无已发布作品'}
            {submitted || category ? (
              <button type="button" className="btn btn-outline" onClick={onClear}>清除筛选</button>
            ) : null}
          </div>
        )
      ) : null}
      {preparing ? (
        <div className="inspiration-loading-mask" role="status" aria-live="polite">
          <span className="inspiration-loading-spinner" aria-hidden="true" />
          <span>正在载入灵感作品…</span>
        </div>
      ) : null}
    </div>
  )
}

function InspirationMasonry({ items }: { items: InspirationCard[] }) {
  const { search } = useLocation()
  const gridRef = useRef<HTMLDivElement>(null)

  useLayoutEffect(() => {
    const grid = gridRef.current
    if (!grid) return
    const cards = Array.from(grid.querySelectorAll<HTMLElement>('.inspiration-card'))
    let frame = 0

    const arrange = () => {
      const style = getComputedStyle(grid)
      const columns = Number(style.getPropertyValue('--inspiration-columns'))
      const gap = parseFloat(style.columnGap)
      const cardWidth = (grid.getBoundingClientRect().width - (columns - 1) * gap) / columns
      const cardHeights = cards.map((card) => card.getBoundingClientRect().height)
      const columnHeights = Array<number>(columns).fill(0)

      cards.forEach((card, index) => {
        const top = Math.min(...columnHeights)
        const column = columnHeights.indexOf(top)
        card.style.insetInlineStart = `${column * (cardWidth + gap)}px`
        card.style.top = `${top}px`
        columnHeights[column] = top + cardHeights[index] + gap
      })
      grid.style.height = `${Math.max(0, Math.max(...columnHeights) - gap)}px`
    }

    arrange()
    const observer = new ResizeObserver(() => {
      cancelAnimationFrame(frame)
      frame = requestAnimationFrame(arrange)
    })
    observer.observe(grid)
    cards.forEach((card) => observer.observe(card))
    return () => {
      observer.disconnect()
      cancelAnimationFrame(frame)
    }
  }, [items])

  return (
    <div className="inspiration-grid" ref={gridRef}>
      {items.map((item) => (
        <article key={item.id} className="inspiration-card">
          <Link className="inspiration-card-details" to={`/inspiration/${item.id}`} state={{ listSearch: search }}>
            <Cover item={item} />
            <div className="inspiration-card-copy">
              <h2>{item.title}</h2>
              <span className="inspiration-category">{item.category}</span>
            </div>
          </Link>
          <Link className="btn btn-outline btn-sm inspiration-card-remix" to={inspirationRemixPath(item.id)} aria-label={`做同款：${item.title}`}>
            <CloneIcon size={14} />
            做同款
          </Link>
        </article>
      ))}
    </div>
  )
}

function inspirationRemixPath(id: number | string) {
  return `/studio?inspiration=${id}`
}

export function InspirationDetailPage() {
  const { id } = useParams()
  if (!id || !/^[1-9]\d*$/.test(id)) return <Navigate to="/inspiration" replace />
  return <InspirationDetailContent key={id} id={id} />
}

function InspirationDetailContent({ id }: { id: string }) {
  const { user } = useApp()
  const location = useLocation()
  const [detail, setDetail] = useState<InspirationDetail | null>(null)
  const [selectedIndex, setSelectedIndex] = useState<number | null>(null)
  const [error, setError] = useState('')

  useEffect(() => {
    const request = new AbortController()
    api<InspirationDetail>(`/public/inspirations/${id}`, { signal: request.signal })
      .then((data) => !request.signal.aborted && setDetail(data))
      .catch((err) => !request.signal.aborted && setError(err instanceof Error ? err.message : '作品加载失败'))
    return () => request.abort()
  }, [id])

  const activeIndex = selectedIndex ?? detail?.coverIndex ?? 0
  const activeMedia = detail?.media[activeIndex]

  return (
    <section className="view-section active inspiration-detail">
      <Link className="inspiration-back" to={{ pathname: '/inspiration', search: location.state?.listSearch }}>
        <ArrowRightIcon size={16} />
        返回灵感
      </Link>
      {error ? (
        <div className="inspiration-empty" role="alert">{error}</div>
      ) : !detail ? (
        <div className="inspiration-loading" role="status">正在打开作品…</div>
      ) : (
        <>
          <header className="inspiration-detail-header">
            <div>
              <h1>{detail.title}</h1>
              <p>{detail.category} · {mediaLabel(detail)}</p>
              {detail.submittedName ? <p className="inspiration-detail-author">上传者：{detail.submittedName}</p> : null}
            </div>
            <div className="inspiration-remix">
              <span id="inspiration-remix-hint">{user ? '将提示词带入创作台' : '登录后带入提示词'}</span>
              <Link className="btn btn-primary" to={inspirationRemixPath(id)} aria-describedby="inspiration-remix-hint">
                <CloneIcon size={16} />
                做同款
              </Link>
            </div>
          </header>
          {activeMedia ? (
            <div className={`inspiration-viewer${detail.media.length > 1 ? ' has-thumbnails' : ''}`}>
              <div className="inspiration-preview">
                {detail.kind === 'video' ? (
                  <video
                    key={activeMedia.id}
                    src={activeMedia.url}
                    aria-label={detail.title}
                    controls
                    controlsList="nodownload noremoteplayback noplaybackrate"
                    disablePictureInPicture
                    preload="metadata"
                    playsInline
                  />
                ) : (
                  <img src={activeMedia.url} alt={`${detail.title}，第 ${activeIndex + 1} 张`} />
                )}
              </div>
              {detail.media.length > 1 ? (
                <div className="inspiration-thumbnails" role="group" aria-label="组图预览">
                  {detail.media.map((media, index) => (
                    <button
                      key={media.id}
                      type="button"
                      aria-label={`查看第 ${index + 1} 张`}
                      aria-pressed={index === activeIndex}
                      onClick={() => setSelectedIndex(index)}
                    >
                      <img src={media.url} alt="" loading="lazy" decoding="async" />
                    </button>
                  ))}
                </div>
              ) : null}
            </div>
          ) : null}
        </>
      )}
    </section>
  )
}

export function StudioEntry() {
  const location = useLocation()
  const id = new URLSearchParams(location.search).get('inspiration')
  if (id === null) return <StudioPage key={location.state ? location.key : 'studio'} />
  if (!/^[1-9]\d*$/.test(id)) return <Navigate to="/studio" replace />
  return <InspirationImport key={id} id={id} />
}

function InspirationImport({ id }: { id: string }) {
  const navigate = useNavigate()
  const { logout, toast } = useApp()
  const [error, setError] = useState('')

  useEffect(() => {
    const request = new AbortController()
    api<{ tool: 'image' | 'video'; prompt: string }>(`/inspirations/${id}/prompt`, { signal: request.signal })
      .then((data) => {
        if (request.signal.aborted) return
        toast('已带入灵感提示词', 'success')
        navigate('/studio', { replace: true, state: { tool: data.tool, prompt: data.prompt } })
      })
      .catch((err) => {
        if (request.signal.aborted) return
        if (err instanceof ApiError && err.status === 401) {
          logout()
          navigate('/login', { replace: true, state: { from: `/studio?inspiration=${id}` } })
          return
        }
        setError(err instanceof Error ? err.message : '灵感提示词加载失败')
      })
    return () => request.abort()
  }, [id, logout, navigate, toast])

  if (error) {
    return (
      <section className="view-section active" style={{ minHeight: '60vh', display: 'grid', placeItems: 'center' }}>
        <EmptyState>
          <strong>{error}</strong>
          <Link className="btn btn-outline" to="/inspiration">返回灵感</Link>
        </EmptyState>
      </section>
    )
  }
  return <div className="inspiration-loading" role="status">正在带入提示词…</div>
}
