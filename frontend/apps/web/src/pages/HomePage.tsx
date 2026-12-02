import { useEffect, useRef, useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { ArrowRightIcon, SearchIcon } from '../icons'
import { Select } from '../Select'

const QUICK_STARTS = [
  { label: '视频复刻', value: 'clone-video', placeholder: '粘贴视频的分享链接或口令', inputLabel: '视频分享链接' },
  { label: '图文复刻', value: 'clone-photo', placeholder: '粘贴图文的分享链接或口令', inputLabel: '图文分享链接' },
  { label: 'AI 生图', value: 'studio-image', placeholder: '描述商品、场景或想要的画面', inputLabel: '生图提示词' },
  { label: 'POD 套图', value: 'studio-pod', placeholder: '描述服装和想要的展示方式', inputLabel: '套图提示词' },
  { label: '关键词采集', value: 'collect', placeholder: '输入商品或选题关键词', inputLabel: '采集关键词' },
] as const

type QuickStartMode = (typeof QUICK_STARTS)[number]['value']

const QUICK_EXAMPLES: Array<{ label: string; mode: QuickStartMode; text: string }> = [
  { label: '商品棚拍', mode: 'studio-image', text: '米白保温杯商品主图，暖色棚拍台面，自然斜光，突出杯身材质。' },
  { label: '服装套图', mode: 'studio-pod', text: '短款水洗牛仔夹克，在浅暖灰背景中展示模特正面、背面与细节。' },
  { label: '选题采集', mode: 'collect', text: '户外保温杯' },
]

const MARKETING_APPS = [
  {
    title: '广告营销爆款复刻',
    cover: '/plaza/marketing-ad-remake.webp',
    to: '/clone',
  },
  {
    title: '爆款图文复刻',
    cover: '/plaza/marketing-photo-remake.webp',
    to: '/clone',
    state: { mode: 'photo' },
  },
  {
    title: '产品图视频生成器',
    cover: '/plaza/marketing-product-video.webp',
    to: '/studio',
    state: { tool: 'product' },
  },
  {
    title: '电商主图生成器',
    cover: '/plaza/marketing-product-image.webp',
    to: '/studio',
    state: { tool: 'image' },
  },
  {
    title: '爆款图案裂变',
    cover: '/plaza/marketing-image-variations.webp?v=cartoon-pattern',
    to: '/studio',
    state: { tool: 'image_variation' },
  },
  {
    title: '印花图案提取',
    cover: '/plaza/marketing-print-extract.webp',
    to: '/studio',
    state: { tool: 'print_extract' },
  },
  {
    title: '场景图裂变器',
    cover: '/plaza/marketing-scene-variations.webp',
    to: '/studio',
    state: { tool: 'scene_variation' },
  },
  {
    title: '产品套图生成器',
    cover: '/plaza/marketing-product-set.webp?v=garment-set',
    to: '/studio',
    state: { tool: 'apparel_set' },
  },
]

const WORKFLOW_POSTER = '/plaza/workflow-preview.webp'
const REDUCED_MOTION_QUERY = '(prefers-reduced-motion: reduce)'

function PlazaWorkflowPreview() {
  const videoRef = useRef<HTMLVideoElement>(null)
  const [reducedMotion, setReducedMotion] = useState(() => window.matchMedia(REDUCED_MOTION_QUERY).matches)
  const [videoFailed, setVideoFailed] = useState(false)
  const [playing, setPlaying] = useState(false)
  const showVideo = !reducedMotion && !videoFailed

  useEffect(() => {
    const preference = window.matchMedia(REDUCED_MOTION_QUERY)
    const updatePreference = () => {
      setReducedMotion(preference.matches)
      if (preference.matches) setPlaying(false)
    }
    preference.addEventListener('change', updatePreference)
    updatePreference()
    return () => preference.removeEventListener('change', updatePreference)
  }, [])

  const togglePlayback = () => {
    const video = videoRef.current
    if (!video) return
    if (video.paused) void video.play().catch(() => setPlaying(false))
    else video.pause()
  }

  return (
    <figure className="plaza-feature">
      {showVideo ? (
        <video
          ref={videoRef}
          className="plaza-feature-media"
          src="/plaza/workflow-preview.mp4"
          poster={WORKFLOW_POSTER}
          width={1200}
          height={800}
          autoPlay
          muted
          loop
          playsInline
          aria-label="演示如何采集素材、拆解复刻并生成作品"
          onPlay={() => setPlaying(true)}
          onPause={() => setPlaying(false)}
          onError={() => setVideoFailed(true)}
        />
      ) : (
        <img className="plaza-feature-media" src={WORKFLOW_POSTER} alt="以户外双肩包为例的创作流程演示封面" width={1200} height={800} />
      )}
      <figcaption className="plaza-feature-caption">
        <div className="plaza-feature-copy">
          <strong>创作流程演示</strong>
          <span>采集、复刻与生成</span>
        </div>
        <div className="plaza-feature-actions">
          {showVideo ? (
            <button
              type="button"
              className="plaza-playback"
              aria-label={playing ? '暂停流程演示' : '播放流程演示'}
              onClick={togglePlayback}
            >
              <svg aria-hidden="true" width="16" height="16" viewBox="0 0 16 16" fill="currentColor">
                <path d={playing ? 'M4 3h2.5v10H4zm5.5 0H12v10H9.5z' : 'M5 3v10l7.5-5z'} />
              </svg>
            </button>
          ) : null}
          <Link to="/library?tab=workflows" className="plaza-text-link">
            打开自动化流水线
            <ArrowRightIcon size={15} />
          </Link>
        </div>
      </figcaption>
    </figure>
  )
}

export default function HomePage() {
  const navigate = useNavigate()
  const [value, setValue] = useState('')
  const [mode, setMode] = useState<QuickStartMode>('clone-video')
  const inputRef = useRef<HTMLInputElement>(null)
  const selectedMode = QUICK_STARTS.find((item) => item.value === mode) ?? QUICK_STARTS[0]

  const launch = () => {
    const text = value.trim()
    if (mode === 'clone-video' || mode === 'clone-photo') {
      navigate('/clone', { state: { mode: mode === 'clone-photo' ? 'photo' : 'video', sourceUrl: text } })
    } else if (mode === 'studio-image') {
      navigate('/studio', { state: { tool: 'image', prompt: text } })
    } else if (mode === 'studio-pod') {
      navigate('/studio', { state: { tool: 'apparel_set', prompt: text } })
    } else {
      navigate('/collect', { state: { keyword: text } })
    }
  }

  return (
    <section id="view-home" className="view-section active plaza-page" aria-labelledby="plaza-title">
      <div className="plaza-hero">
        <div className="plaza-hero-copy">
          <p className="plaza-eyebrow">创作广场</p>
          <h1 id="plaza-title">从灵感到成片</h1>
          <p className="plaza-lede">
            输入商品描述、采集关键词，或粘贴参考作品的分享链接。
          </p>

          <form
            className="plaza-composer"
            onSubmit={(event) => {
              event.preventDefault()
              launch()
            }}
          >
            <div className="plaza-input-row">
              <SearchIcon size={18} />
              <input
                ref={inputRef}
                type="text"
                value={value}
                onChange={(event) => setValue(event.target.value)}
                placeholder={selectedMode.placeholder}
                aria-label={selectedMode.inputLabel}
              />
            </div>
            <div className="plaza-composer-actions">
              <Select
                className="plaza-mode-select"
                value={mode}
                onChange={(event) => setMode(event.target.value as QuickStartMode)}
                aria-label="选择创作方式"
              >
                {QUICK_STARTS.map((item) => (
                  <option key={item.value} value={item.value}>{item.label}</option>
                ))}
              </Select>
              <button type="submit" className="btn btn-primary plaza-submit">
                开始创作
                <ArrowRightIcon size={16} />
              </button>
            </div>
          </form>

          <div className="plaza-quick-row">
            <span>试试示例</span>
            {QUICK_EXAMPLES.map((example) => (
              <button
                key={example.mode}
                type="button"
                className="plaza-quick-link"
                onClick={() => {
                  setMode(example.mode)
                  setValue(example.text)
                  inputRef.current?.focus()
                }}
              >
                {example.label}
              </button>
            ))}
          </div>
        </div>

        <PlazaWorkflowPreview />
      </div>

      <section className="plaza-section" aria-labelledby="plaza-tools-heading">
        <h2 id="plaza-tools-heading">营销应用</h2>
        <div className="plaza-tool-grid">
          {MARKETING_APPS.map((app) => (
            <Link key={app.title} to={app.to} state={app.state} className="plaza-tool-card">
              <span className="plaza-tool-media">
                <img className="plaza-tool-cover" src={app.cover} alt="" width={768} height={432} loading="lazy" decoding="async" />
              </span>
              <span className="plaza-tool-title">{app.title}</span>
            </Link>
          ))}
        </div>
      </section>
    </section>
  )
}
