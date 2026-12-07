import { lazy, useEffect, useLayoutEffect, useRef, useState, type FormEvent } from 'react'
import { Link, Navigate, useLocation, useNavigate, useParams, useSearchParams } from 'react-router-dom'
import { api, ApiError } from '../api'
import { useApp } from '../AppContext'
import { EmptyState } from '../components'
import { ArrowRightIcon, CloneIcon, SearchIcon, StudioIcon } from '../icons'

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
type InspirationDetail = InspirationCard & { media: InspirationMedia[]; coverIndex: number }
type ListResponse = { items: InspirationCard[]; hasMore: boolean; categories: string[] }

const COVER_LOAD_TIMEOUT_MS = 12_000
const REDUCED_MOTION_QUERY = '(prefers-reduced-motion: reduce)'

function preloadCover(item: InspirationCard) {
  if (!item.coverUrl) return Promise.resolve()
  return new Promise<void>((resolve) => {
    let timer = 0
    let finished = false
    let media: HTMLImageElement | HTMLVideoElement
    const finish = () => {
      if (finished) return
      finished = true
      window.clearTimeout(timer)
      if (media instanceof HTMLVideoElement) {
        media.removeAttribute('src')
        media.load()
      }
      resolve()
    }

    timer = window.setTimeout(finish, COVER_LOAD_TIMEOUT_MS)
    if (item.kind === 'video') {
      const video = document.createElement('video')
      media = video
      video.preload = 'metadata'
      video.muted = true
      video.playsInline = true
      video.onloadedmetadata = finish
      video.onerror = finish
      video.src = item.coverUrl
      video.load()
      return
    }

    const image = new Image()
    media = image
    image.onload = finish
    image.onerror = finish
    image.src = item.coverUrl
  })
}

function mediaLabel(item: InspirationCard) {
  if (item.kind === 'video') return '视频'
  return item.kind === 'single_image' ? '单图' : `${item.mediaCount} 张图片`
}

function Cover({ item }: { item: InspirationCard }) {
  const [ratio, setRatio] = useState(4 / 3)
  const [unavailable, setUnavailable] = useState(false)
  const [reducedMotion, setReducedMotion] = useState(() => window.matchMedia(REDUCED_MOTION_QUERY).matches)
  const videoRef = useRef<HTMLVideoElement>(null)
  const updateRatio = (width: number, height: number) => {
    if (width > 0 && height > 0) setRatio(width / height)
  }

  useEffect(() => {
    const preference = window.matchMedia(REDUCED_MOTION_QUERY)
    const updatePreference = () => setReducedMotion(preference.matches)
    preference.addEventListener('change', updatePreference)
    updatePreference()
    return () => preference.removeEventListener('change', updatePreference)
  }, [])

  useEffect(() => {
    const video = videoRef.current
    if (!video || reducedMotion) {
      video?.pause()
      return
    }
    const observer = new IntersectionObserver(([entry]) => {
      if (entry.isIntersecting) {
        void video.play().catch(() => undefined)
      } else {
        video.pause()
      }
    })
    observer.observe(video)
    return () => {
      observer.disconnect()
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
          loading="eager"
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

  const applyFilters = (keyword: string, nextCategory: string) => {
    if (keyword === submitted && nextCategory === category) return
    const nextParams = new URLSearchParams()
    if (keyword) nextParams.set('q', keyword)
    if (nextCategory) nextParams.set('category', nextCategory)
    setParams(nextParams)
  }

  return (
    <section className="view-section active inspiration-page">
      <header className="inspiration-header">
        <h1>灵感</h1>
        <InspirationSearch key={submitted} initialQuery={submitted} onSearch={(keyword) => applyFilters(keyword, category)} />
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
        key={JSON.stringify([submitted, category])}
        submitted={submitted}
        category={category}
        onCategories={setCategories}
        onClear={() => applyFilters('', '')}
      />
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
      await Promise.allSettled(data.items.map(preloadCover))
      if (request.signal.aborted) return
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
