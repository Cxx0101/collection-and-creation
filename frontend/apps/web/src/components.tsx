import { useEffect, useId, useRef, type KeyboardEvent, type ReactNode } from 'react'
import { useToasts } from './AppContext'
import { CloseIcon } from './icons'

export function LoadingScreen() {
  return <div className="root-loading" role="status" aria-live="polite">正在加载工作台…</div>
}

export function ToastHost() {
  const { toasts, dismissToast } = useToasts()
  return (
    <div className="toast-stack" aria-live="polite">
      {toasts.map((item) => (
        <button
          key={item.id}
          type="button"
          role={item.type === 'error' ? 'alert' : 'status'}
          className={`toast ${item.type === 'default' ? '' : item.type}`}
          onClick={() => dismissToast(item.id)}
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
  actions,
  wide,
  className,
  onClose,
  closeDisabled = false,
  inactive = false,
}: {
  open: boolean
  title: string
  children: ReactNode
  footer?: ReactNode
  actions?: ReactNode
  wide?: boolean
  className?: string
  onClose: () => void
  closeDisabled?: boolean
  inactive?: boolean
}) {
  const titleId = useId()
  const boxRef = useRef<HTMLDivElement>(null)

  useEffect(() => {
    if (!open) return
    const active = document.activeElement instanceof HTMLElement ? document.activeElement : null
    const prevOverflow = document.body.style.overflow
    document.body.style.overflow = 'hidden'
    boxRef.current?.focus()
    return () => {
      document.body.style.overflow = prevOverflow
      if (active?.isConnected) active.focus()
    }
  }, [open])

  const handleKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (event.defaultPrevented) return
    if (event.key === 'Escape') {
      event.preventDefault()
      event.stopPropagation()
      if (!closeDisabled) onClose()
      return
    }
    if (event.key !== 'Tab') return

    const box = event.currentTarget
    const controls = Array.from(box.querySelectorAll<HTMLElement>(
      'button, a[href], input, textarea, select, summary, audio[controls], video[controls], [tabindex]',
    )).filter((control) => control.tabIndex >= 0 && !control.matches(':disabled') && control.getClientRects().length > 0)
    const first = controls[0]
    const last = controls[controls.length - 1]
    const active = document.activeElement
    if (!first || !active || !controls.includes(active as HTMLElement) || active === (event.shiftKey ? first : last)) {
      event.preventDefault()
      const target = (event.shiftKey ? last : first) ?? box
      target.focus()
    }
  }

  if (!open) return null
  return (
    <div className="modal-backdrop open" inert={inactive}
      onClick={(event) => !inactive && !closeDisabled && event.target === event.currentTarget && onClose()} role="presentation">
      <div
        ref={boxRef}
        className={`modal-box ${wide ? 'wide' : ''} ${className || ''}`.trim()}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        tabIndex={-1}
        onKeyDown={handleKeyDown}
      >
        <div className="modal-head">
          <h3 id={titleId}>{title}</h3>
          <div className="modal-head-actions">
            {actions}
            <button type="button" className="btn btn-outline btn-sm" onClick={onClose} disabled={closeDisabled} aria-label={`关闭：${title}`}>
              关闭
            </button>
          </div>
        </div>
        <div className="modal-body">{children}</div>
        {footer ? <div className="modal-foot">{footer}</div> : null}
      </div>
    </div>
  )
}

export function ConfirmModal({
  open,
  title,
  description,
  confirmText = '确认',
  danger = false,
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
      onClose={onCancel}
      closeDisabled={busy}
      footer={
        <>
          <button type="button" className="btn btn-outline" onClick={onCancel} disabled={busy}>
            取消
          </button>
          <button type="button" className={`btn ${danger ? 'btn-danger-outline' : 'btn-accent'}`} onClick={onConfirm} disabled={busy} aria-busy={busy}>
            {confirmText}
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

export function CloseButton({ onClick, label }: { onClick: () => void; label: string }) {
  return (
    <button type="button" className="ref-thumb-remove" onClick={onClick} aria-label={label}>
      <CloseIcon size={11} />
    </button>
  )
}

export function EmptyState({ children }: { children: ReactNode }) {
  return <div className="empty-state">{children}</div>
}
