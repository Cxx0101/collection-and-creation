import { useEffect, useLayoutEffect, useRef, type ReactNode } from 'react'
import { useAdminToasts } from './AppContext'

export function ToastHost() {
  const { toasts, dismiss } = useAdminToasts()
  return (
    <div className="toast-stack" aria-live="polite">
      {toasts.map((item) => (
        <button
          key={item.id}
          type="button"
          role={item.type === 'error' ? 'alert' : 'status'}
          className={`toast ${item.type === 'default' ? '' : item.type}`}
          onClick={() => dismiss(item.id)}
        >
          {item.message}
        </button>
      ))}
    </div>
  )
}

export function Modal({
  open,
  title,
  children,
  footer,
  wide,
  onClose,
  closeDisabled = false,
  busy = false,
}: {
  open: boolean
  title: string
  children: ReactNode
  footer?: ReactNode
  wide?: boolean
  onClose: () => void
  closeDisabled?: boolean
  busy?: boolean
}) {
  const dialog = useRef<HTMLDivElement>(null)
  const locked = closeDisabled || busy

  useEffect(() => {
    if (!open) return
    const previous = document.activeElement instanceof HTMLElement ? document.activeElement : null
    const prevOverflow = document.body.style.overflow
    document.body.style.overflow = 'hidden'
    dialog.current?.focus()
    return () => {
      document.body.style.overflow = prevOverflow
      if (previous?.isConnected) previous.focus()
    }
  }, [open])

  useLayoutEffect(() => {
    if (open && busy) dialog.current?.focus()
  }, [open, busy])

  if (!open) return null
  return (
    <div
      ref={dialog}
      tabIndex={-1}
      className="modal-backdrop open"
      onClick={(event) => !locked && event.target === event.currentTarget && onClose()}
      onKeyDown={(event) => {
        if (event.key === 'Escape') {
          event.preventDefault()
          event.stopPropagation()
          if (!locked) onClose()
          return
        }
        if (busy && event.key === 'Tab') {
          event.preventDefault()
          return
        }
        if (event.key === 'Tab') {
          const box = event.currentTarget
          const controls = Array.from(
            box.querySelectorAll<HTMLElement>(
              'button, a[href], input, textarea, select, summary, [tabindex]',
            ),
          ).filter((el) => el.tabIndex >= 0 && !el.matches(':disabled') && el.getClientRects().length > 0)
          const first = controls[0]
          const last = controls[controls.length - 1]
          const active = document.activeElement
          if (!first || !active || !controls.includes(active as HTMLElement) || active === (event.shiftKey ? first : last)) {
            event.preventDefault()
            const target = (event.shiftKey ? last : first) ?? box
            target.focus()
          }
        }
      }}
      role="dialog"
      aria-modal="true"
      aria-label={title}
    >
      <div className={`modal-box ${wide ? 'wide' : ''}`}>
        <div className="modal-head">
          <h3>{title}</h3>
          <button type="button" className="btn btn-outline btn-sm" onClick={onClose} disabled={locked}>
            关闭
          </button>
        </div>
        <div className="modal-body">{children}</div>
        {footer ? <div className="modal-foot">{footer}</div> : null}
      </div>
    </div>
  )
}

export function Confirm({
  open,
  title,
  description,
  confirmText = '确认删除',
  danger = true,
  busy = false,
  onCancel,
  onConfirm,
}: {
  open: boolean
  title: string
  description: ReactNode
  confirmText?: string
  danger?: boolean
  busy?: boolean
  onCancel: () => void
  onConfirm: () => void
}) {
  return (
    <Modal
      open={open}
      title={title}
      busy={busy}
      closeDisabled={busy}
      onClose={onCancel}
      footer={
        <>
          <button type="button" className="btn btn-outline" onClick={onCancel} disabled={busy}>
            取消
          </button>
          <button
            type="button"
            className={`btn ${danger ? 'btn-danger-outline' : 'btn-primary'}`}
            onClick={onConfirm}
            disabled={busy}
          >
            {busy ? '处理中…' : confirmText}
          </button>
        </>
      }
    >
      <div className="help-text" style={{ lineHeight: 1.7 }}>
        {description}
      </div>
    </Modal>
  )
}

export function Empty({ children }: { children: ReactNode }) {
  return <div className="empty-state">{children}</div>
}

export function StatusBadge({ status }: { status: string }) {
  const labels: Record<string, string> = {
    running: '运行中',
    queued: '排队中',
    waiting_for_user: '待确认',
    succeeded: '已成功',
    failed: '已失败',
    cancelled: '已取消',
    active: '正常',
    disabled: '已禁用',
    pending: '待支付',
    paid: '已支付',
    expired: '已过期',
    closed: '已关闭',
  }
  const cls =
    status === 'succeeded' || status === 'active' || status === 'paid'
      ? 'badge-success'
      : status === 'failed' || status === 'disabled'
        ? 'badge-danger'
        : status === 'pending' || status === 'queued'
          ? 'badge-warning'
          : 'badge-accent'
  return <span className={`badge ${cls}`}>{labels[status] || status}</span>
}
