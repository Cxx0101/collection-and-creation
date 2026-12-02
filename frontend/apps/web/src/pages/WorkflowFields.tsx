import { useState } from 'react'
import { EmptyState, Modal } from '../components'
import { CheckIcon, PlusIcon, SearchIcon } from '../icons'
import { Select } from '../Select'
import type { Asset, ModelOption, Product, Workflow, WorkflowGeneration, WorkflowSchedule, WorkflowTool } from '../types'

export const WORKFLOW_TOOLS = {
  image: { label: '图片生成', capability: 'image', references: [] },
  video: { label: '视频生成', capability: 'video', references: [] },
  product: { label: '产品图生视频', capability: 'video', references: ['商品参考图'] },
  article: { label: '公众号文章生成', capability: 'understanding', references: [] },
  image_variation: { label: '相似图裂变', capability: 'image', references: ['参考原图'] },
  scene_variation: { label: '场景图裂变', capability: 'image', references: ['商品参考图'] },
  pose_variation: { label: '姿势裂变', capability: 'image', references: ['人物参考图'] },
  print_extract: { label: '印花图案提取', capability: 'image', references: ['带印花的原图'] },
  virtual_try_on: { label: 'AI 穿衣', capability: 'image', references: ['人物参考图', '目标服装图'] },
  apparel_set: { label: '服装套图', capability: 'image', references: ['正面服装图'] },
  product_retouch: { label: '商品精修', capability: 'image', references: ['商品参考图'] },
  clone_photo: { label: '爆款图文复刻', capability: 'image', references: [] },
  clone_video: { label: '爆款视频复刻', capability: 'video', references: [] },
} as const

const WEEKDAYS = ['周日', '周一', '周二', '周三', '周四', '周五', '周六']
const INTERVAL_UNITS = [
  { label: '分钟', minutes: 1 },
  { label: '小时', minutes: 60 },
  { label: '天', minutes: 1440 },
]
const VIDEO_RESOLUTIONS = ['480p', '720p', '1080p']
const RATIOS = ['1:1', '3:4', '4:3', '9:16', '16:9']
const PROMPT_REQUIRED = ['image', 'video', 'product', 'article']

export function isCloneTool(tool: WorkflowTool) {
  return tool === 'clone_photo' || tool === 'clone_video'
}

export function workflowModels(models: ModelOption[], tool: WorkflowTool) {
  return models.filter((model) => {
    const capability = WORKFLOW_TOOLS[tool].capability
    if (model.capability !== capability) return false
    const protocol = model.provider.trim().toLowerCase()
    const ark = ['ark', 'volcengine', 'volc', 'doubao', 'seedream'].includes(protocol)
    if (tool === 'clone_video') return ark && /seedance/i.test(model.modelId)
    return capability !== 'video' || ark || ['minimax', 'kling', 'qwen', 'aliyun', 'dashscope'].includes(protocol)
  })
}

export function workflowVideoOptions(tool: WorkflowTool, model?: ModelOption) {
  const id = model?.modelId.toLowerCase().replaceAll('.', '-') ?? ''
  if (id.includes('seedance-2-5')) return { durations: [4, 5, 6, 8, 10, 12, 15], resolutions: id.includes('flash') ? VIDEO_RESOLUTIONS.slice(0, 2) : VIDEO_RESOLUTIONS }
  if (id.includes('seedance-2-0')) return { durations: [4, 5, 8, 10, 15], resolutions: /fast|mini/.test(id) ? VIDEO_RESOLUTIONS.slice(0, 2) : VIDEO_RESOLUTIONS }
  if (tool === 'clone_video') return { durations: [5, 10, 15], resolutions: ['720p'] }
  if (model?.provider === 'minimax' || id.includes('hailuo')) return { durations: [6, 10], resolutions: VIDEO_RESOLUTIONS.slice(1) }
  if (model?.provider === 'kling' || id.includes('kling')) return { durations: [5, 10], resolutions: VIDEO_RESOLUTIONS.slice(1) }
  return { durations: [5, 10], resolutions: VIDEO_RESOLUTIONS }
}

export function workflowScheduleLabel(row: Workflow) {
  const schedule = row.scheduleConfig
  switch (row.schedule) {
    case 'once': return `单次 · ${schedule?.dateTime?.replace('T', ' ') ?? ''}`
    case 'daily': return `每天 ${schedule?.time ?? '09:00'}`
    case 'weekly': return `每${WEEKDAYS[schedule?.weekday ?? 1]} ${schedule?.time ?? '09:00'}`
    case 'hourly': return '每 6 小时'
    case 'interval': {
      const minutes = schedule?.intervalMinutes ?? 0
      const unit = [...INTERVAL_UNITS].reverse().find((option) => minutes % option.minutes === 0) ?? INTERVAL_UNITS[0]
      return `每 ${minutes / unit.minutes} ${unit.label}`
    }
    default: return '仅手动'
  }
}

export function WorkflowScheduleFields({ kind, schedule, intervalUnit, onKind, onChange, onUnit, disabled }: {
  kind: string
  schedule: WorkflowSchedule
  intervalUnit: number
  onKind: (value: string) => void
  onChange: (value: WorkflowSchedule) => void
  onUnit: (value: number) => void
  disabled: boolean
}) {
  return (
    <fieldset className="workflow-field-group" disabled={disabled}>
      <legend>运行计划（北京时间）</legend>
      <label className="field"><span className="field-label">触发频率</span>
        <Select aria-label="触发频率" disabled={disabled} value={kind} onChange={(event) => onKind(event.target.value)}>
          <option value="manual">仅手动</option>
          <option value="once">指定时间运行一次</option>
          <option value="daily">每天</option>
          <option value="weekly">每周</option>
          <option value="interval">按间隔</option>
          {kind === 'hourly' ? <option value="hourly">每 6 小时（整点）</option> : null}
        </Select>
      </label>
      {kind === 'once' ? (
        <label className="field"><span className="field-label">执行日期和时间</span>
          <input className="input" type="datetime-local" required value={schedule.dateTime ?? ''} onChange={(event) => onChange({ ...schedule, dateTime: event.target.value })} />
        </label>
      ) : null}
      {kind === 'daily' || kind === 'weekly' ? (
        <div className={kind === 'weekly' ? 'grid-2' : undefined}>
          {kind === 'weekly' ? (
            <label className="field"><span className="field-label">执行日</span>
              <Select aria-label="执行日" disabled={disabled} value={schedule.weekday ?? 1} onChange={(event) => onChange({ ...schedule, weekday: Number(event.target.value) })}>
                {WEEKDAYS.map((label, day) => <option key={label} value={day}>{label}</option>)}
              </Select>
            </label>
          ) : null}
          <label className="field"><span className="field-label">执行时间</span>
            <input className="input" type="time" required value={schedule.time ?? '09:00'} onChange={(event) => onChange({ ...schedule, time: event.target.value })} />
          </label>
        </div>
      ) : null}
      {kind === 'interval' ? (
        <div className="grid-2">
          <label className="field"><span className="field-label">运行间隔</span>
            <input className="input" type="number" min={1} max={43200 / intervalUnit} required value={schedule.intervalMinutes ? schedule.intervalMinutes / intervalUnit : ''}
              onChange={(event) => onChange({ ...schedule, intervalMinutes: Number(event.target.value) * intervalUnit })} />
          </label>
          <label className="field"><span className="field-label">间隔单位</span>
            <Select aria-label="间隔单位" disabled={disabled} value={intervalUnit} onChange={(event) => onUnit(Number(event.target.value))}>
              {INTERVAL_UNITS.map((unit) => <option key={unit.minutes} value={unit.minutes}>{unit.label}</option>)}
            </Select>
          </label>
        </div>
      ) : null}
      {kind !== 'manual' ? <p className="help-text">{kind === 'once' ? '如果届时有运行中的任务，单次计划会等它结束。' : '从下一次计划时间开始执行。上轮仍在运行时跳过本轮。'}</p> : null}
    </fieldset>
  )
}

export function WorkflowGenerationFields({ value, models, modelsLoading, modelError, onRetryModels, assets, products, mediaLoading, mediaError, disabled, onChange, onOpenReference }: {
  value: WorkflowGeneration
  models: ModelOption[]
  modelsLoading: boolean
  modelError: string
  onRetryModels: () => void
  assets: Asset[]
  products: Product[]
  mediaLoading: boolean
  mediaError: string
  disabled: boolean
  onChange: (value: WorkflowGeneration) => void
  onOpenReference: (index: number, label: string, trigger: HTMLButtonElement) => void
}) {
  const tool = value.tool ?? 'image'
  const info = WORKFLOW_TOOLS[tool]
  const clone = isCloneTool(tool)
  const video = info.capability === 'video'
  const selectedModel = models.find((model) => model.modelId === value.modelId)
  const modelsUnavailable = modelsLoading || Boolean(modelError)
  const modelPlaceholder = modelsLoading ? '正在加载模型…' : modelError ? '模型加载失败' : models.length ? '请选择模型' : '暂无可用模型'
  const videoOptions = workflowVideoOptions(tool, selectedModel)
  const references = value.referenceIds ?? []
  const needReferences = info.references.length
  const referenceLimit = { image: 4, article: 4, video: 1, apparel_set: 3 }[tool as string] ?? needReferences
  const filledThrough = references.reduce((last, id, index) => id ? index + 1 : last, 0)
  const shownReferences = Math.min(referenceLimit, Math.max(needReferences, filledThrough + 1))
  const counts = tool === 'apparel_set' ? [6, 7, 8, 9] : tool === 'clone_photo' ? [1, 2, 3, 4, 5] : [1, 2, 3, 4]
  const hasCount = !video && !['article', 'print_extract', 'virtual_try_on'].includes(tool)
  return (
    <fieldset className="workflow-field-group" disabled={disabled}>
      <legend>{info.label}</legend>
      <div className={hasCount || video ? 'grid-2' : undefined}>
        <label className="field"><span className="field-label">平台模型</span>
          <Select aria-label="平台模型" disabled={disabled || !models.length} value={modelsUnavailable ? '' : value.modelId} onChange={(event) => {
            const modelId = event.target.value
            const options = workflowVideoOptions(tool, models.find((model) => model.modelId === modelId))
            onChange({ ...value, modelId, duration: options.durations.includes(value.duration ?? 10) ? value.duration : 10,
              resolution: options.resolutions.includes(value.resolution ?? '720p') ? value.resolution : '720p' })
          }}>
            <option value="" disabled>{modelPlaceholder}</option>
            {!modelsUnavailable && value.modelId && !selectedModel ? <option value={value.modelId} disabled>原模型已不可用</option> : null}
            {models.map((item) => <option key={item.id} value={item.modelId}>{item.displayName} · {item.credits} 积分/{item.unit || '次'}</option>)}
          </Select>
        </label>
        {hasCount ? (
          <label className="field"><span className="field-label">{tool === 'clone_photo' ? '计划页数' : '生成数量'}</span>
            <Select aria-label={tool === 'clone_photo' ? '计划页数' : '生成数量'} disabled={disabled} value={value.count} onChange={(event) => onChange({ ...value, count: Number(event.target.value) })}>
              {counts.map((count) => <option key={count} value={count}>{count} {tool === 'clone_photo' ? '页' : '张'}</option>)}
            </Select>
          </label>
        ) : video ? (
          <label className="field"><span className="field-label">视频时长</span>
            <Select aria-label="视频时长" disabled={disabled} value={value.duration ?? 10} onChange={(event) => onChange({ ...value, duration: Number(event.target.value) })}>
              {videoOptions.durations.map((duration) => <option key={duration} value={duration}>{duration} 秒</option>)}
            </Select>
          </label>
        ) : null}
      </div>
      {modelError || (!modelsLoading && !models.length) ? (
        <div>
          {modelError
            ? <p className="workflow-error" role="alert">平台模型加载失败（{modelError}）</p>
            : <p className="help-text" role="status">请在管理后台为此创作工具启用平台模型。</p>}
          <button type="button" className="btn btn-outline btn-sm" onClick={onRetryModels}>重新加载模型</button>
        </div>
      ) : null}
      {video || (!clone && tool !== 'article') ? (
        <div className={video && !clone ? 'grid-2' : undefined}>
          {!clone ? (
            <label className="field"><span className="field-label">画幅</span>
              <Select aria-label="画幅" disabled={disabled} value={value.ratio ?? (video ? '9:16' : '1:1')} onChange={(event) => onChange({ ...value, ratio: event.target.value })}>
                {RATIOS.map((ratio) => <option key={ratio} value={ratio}>{ratio}</option>)}
              </Select>
            </label>
          ) : null}
          {video ? (
            <label className="field"><span className="field-label">分辨率</span>
              <Select aria-label="分辨率" disabled={disabled} value={value.resolution ?? '720p'} onChange={(event) => onChange({ ...value, resolution: event.target.value })}>
                {videoOptions.resolutions.map((resolution) => <option key={resolution} value={resolution}>{resolution}</option>)}
              </Select>
            </label>
          ) : null}
        </div>
      ) : null}
      {clone ? (
        <>
          <label className="field"><span className="field-label">原作品链接</span>
            <input className="input" type="url" required maxLength={512} placeholder="抖音、小红书或 TikTok 作品链接" value={value.sourceUrl ?? ''} onChange={(event) => onChange({ ...value, sourceUrl: event.target.value })} />
          </label>
          {tool === 'clone_photo' ? (
            <label className="field"><span className="field-label">目标平台</span>
              <Select aria-label="目标平台" disabled={disabled} value={value.targetPlatform ?? 'xiaohongshu'}
                onChange={(event) => onChange({ ...value, targetPlatform: event.target.value })}>
                <option value="xiaohongshu">小红书</option><option value="douyin">抖音</option><option value="general">通用</option>
              </Select>
            </label>
          ) : null}
          <label className="field"><span className="field-label">目标商品{tool === 'clone_photo' ? '（可选）' : ''}</span>
            <Select aria-label="目标商品" disabled={disabled || mediaLoading} value={value.productId ?? 0} onChange={(event) => onChange({ ...value, productId: Number(event.target.value) })}>
              <option value={0}>{mediaLoading ? '正在读取商品…' : tool === 'clone_photo' ? '沿用原帖主体' : '请选择带参考图的商品'}</option>
              {value.productId && !products.some((product) => product.id === value.productId) ? <option value={value.productId}>原商品已不可用</option> : null}
              {products.map((product) => <option key={product.id} value={product.id}>{product.name}</option>)}
            </Select>
          </label>
          <p className="help-text">{tool === 'clone_photo' ? '自动解析原帖的页面结构，并按目标平台生成图文方案和成片。' : '自动解析原片，沿用原片画幅和镜头节奏，使用目标商品生成成片。'}</p>
        </>
      ) : null}
      {shownReferences > 0 ? (
        <div className="grid-2">
          {Array.from({ length: shownReferences }, (_, index) => {
            const referenceId = references[index] ?? 0
            const asset = assets.find((item) => item.id === referenceId)
            const label = info.references[index] ?? (tool === 'apparel_set'
              ? ['正面服装图', '背面服装图（可选）', '模特图（可选）'][index] : `参考图 ${index + 1}（可选）`)
            const selection = asset?.name ?? (referenceId ? (mediaLoading ? '正在读取素材…' : `参考图 #${referenceId}`) : '从资产库选择图片')
            return (
              <div className="field workflow-reference-field" key={label}>
                <span className="field-label">{label}</span>
                <button type="button" className="btn btn-outline workflow-reference-trigger" disabled={disabled}
                  aria-label={`${label}，${selection}`} aria-haspopup="dialog" title={selection}
                  onClick={(event) => onOpenReference(index, label, event.currentTarget)}>
                  {asset?.url ? <img src={asset.url} alt="" /> : <PlusIcon size={16} />}
                  <span className="workflow-reference-name">{selection}</span>
                  {referenceId ? <span className="help-text">更换</span> : null}
                </button>
                {referenceId && !asset && !mediaLoading && !mediaError ? <p className="help-text">原参考图已不可用</p> : null}
              </div>
            )
          })}
        </div>
      ) : null}
      {mediaError && clone ? <p className="workflow-error" role="alert">{mediaError}</p> : null}
      {tool === 'print_extract' ? (
        <label className="field"><span className="field-label">印花背景</span>
          <Select aria-label="印花背景" disabled={disabled} value={value.printBackground ?? 'transparent'} onChange={(event) => onChange({ ...value, printBackground: event.target.value })}>
            <option value="transparent">透明背景</option><option value="white">纯白背景</option>
          </Select>
        </label>
      ) : null}
      {tool !== 'clone_video' ? (
        <label className="field"><span className="field-label">{clone ? '复刻补充要求（可选）' : PROMPT_REQUIRED.includes(tool) ? '提示词' : '补充要求（可选）'}</span>
          <textarea className="textarea" required={PROMPT_REQUIRED.includes(tool)} maxLength={clone ? 2000 : 4000} rows={3} value={value.prompt} onChange={(event) => onChange({ ...value, prompt: event.target.value })} />
        </label>
      ) : null}
    </fieldset>
  )
}

export function WorkflowReferencePicker({ label, index, assets, references, loading, error, onClose, onSelect }: {
  label: string
  index: number
  assets: Asset[]
  references: number[]
  loading: boolean
  error: string
  onClose: () => void
  onSelect: (id: number) => void
}) {
  const [search, setSearch] = useState('')
  const query = search.trim().toLowerCase()
  const results = assets.filter((asset) => `${asset.name} #${asset.id}`.toLowerCase().includes(query))
  const selectedId = references[index]
  return (
    <Modal open title={`选择${label.replace('（可选）', '')}`} className="asset-picker-modal workflow-reference-modal"
      onClose={onClose}
      footer={<>
        {selectedId ? <button type="button" className="btn btn-outline workflow-reference-clear" onClick={() => onSelect(0)}>移除参考图</button> : null}
        <button type="button" className="btn btn-outline" onClick={onClose}>取消</button>
      </>}>
      {!loading && !error && assets.length > 0 ? (
        <label className="workflow-reference-search">
          <SearchIcon size={16} />
          <input type="search" className="input" aria-label="搜索资产库图片" placeholder="搜索图片名称或编号"
            value={search} onChange={(event) => setSearch(event.target.value)} />
        </label>
      ) : null}
      {loading ? <EmptyState><span role="status">正在加载资产库图片…</span></EmptyState>
        : error ? <EmptyState><span role="alert">{error}</span></EmptyState>
        : !results.length ? <EmptyState><span role="status">{assets.length ? '没有匹配的图片。' : '个人资产库暂无可选图片。'}</span></EmptyState>
        : (
          <div className="grid-4 asset-picker-grid">
            {results.map((asset) => {
              const selected = asset.id === selectedId
              const used = !selected && references.includes(asset.id)
              return (
                <button type="button" key={asset.id} disabled={used} title={`${asset.name} · #${asset.id}`}
                  aria-label={`${asset.name} · #${asset.id}${used ? '，已用于其他参考位' : ''}`} aria-pressed={selected}
                  className={`aligned-card asset-picker-card${selected ? ' is-selected' : ''}`}
                  onClick={() => onSelect(asset.id)}>
                  {selected || used ? <span className="asset-picker-select-dot" aria-hidden="true">{selected ? <CheckIcon size={14} /> : '已用'}</span> : null}
                  <span className="art-thumb product-art-thumb workflow-reference-preview">
                    {asset.url ? <img src={asset.url} alt="" loading="lazy" decoding="async" /> : <span className="help-text">暂无预览</span>}
                  </span>
                  <span className="card-body-flex"><strong>{asset.name}</strong></span>
                </button>
              )
            })}
          </div>
        )}
    </Modal>
  )
}
