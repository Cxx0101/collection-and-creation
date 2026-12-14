import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { api, getToken, setToken } from './api'
import type { AdminUser } from './types'

type Toast = { id: number; message: string; type: 'default' | 'success' | 'error' }

type ToastContextValue = {
  toasts: Toast[]
  dismiss: (id: number) => void
}

export type Branding = {
  name: string
  logoUrl: string
  faviconUrl: string
}

export const DEFAULT_SITE_NAME = 'SparkStudio'

type ContextValue = {
  user: AdminUser | null
  booting: boolean
  branding: Branding | null
  login: (token: string, user: AdminUser) => void
  logout: () => void
  refreshUser: () => Promise<AdminUser | null>
  setBranding: (branding: Branding) => void
  toast: (message: string, type?: Toast['type']) => void
}

const Context = createContext<ContextValue | null>(null)
const ToastContext = createContext<ToastContextValue | null>(null)

export function AdminProvider({ children }: { children: ReactNode }) {
  const [user, setUser] = useState<AdminUser | null>(null)
  const [branding, setBranding] = useState<Branding | null>(null)
  const [booting, setBooting] = useState(true)
  const [toasts, setToasts] = useState<Toast[]>([])
  const seq = useRef(0)

  const toast = useCallback((message: string, type: Toast['type'] = 'default') => {
    const id = ++seq.current
    setToasts((current) => [...current.slice(-2), { id, message, type }])
    window.setTimeout(() => setToasts((current) => current.filter((row) => row.id !== id)), 3200)
  }, [])

  const refreshUser = useCallback(async () => {
    const token = getToken()
    if (!token) {
      setUser(null)
      return null
    }
    try {
      const fresh = await api<AdminUser>('/me')
      if (getToken() !== token) return null
      if (fresh.role !== 'admin') {
        setToken(null)
        setUser(null)
        return null
      }
      setUser(fresh)
      return fresh
    } catch {
      if (!getToken()) setUser(null)
      return null
    }
  }, [])

  useEffect(() => {
    const request = new AbortController()
    void api<{ site: Branding }>('/public/config', { signal: request.signal })
      .then(({ site }) => {
        if (!request.signal.aborted) setBranding((current) => current ?? site)
      })
      .catch(() => undefined)
    void refreshUser().finally(() => setBooting(false))
    return () => request.abort()
  }, [refreshUser])

  useEffect(() => {
    const siteName = branding?.name?.trim() || DEFAULT_SITE_NAME
    document.title = `${siteName} · 统一管理后台`
    const icon = document.querySelector<HTMLLinkElement>('link[rel="icon"]')
    if (icon) icon.href = branding?.faviconUrl || '/admin/favicon.svg'
  }, [branding?.faviconUrl, branding?.name])

  const login = useCallback((token: string, nextUser: AdminUser) => {
    setToken(token)
    setUser(nextUser)
  }, [])

  const logout = useCallback(() => {
    setToken(null)
    setUser(null)
  }, [])

  const dismiss = useCallback((id: number) => {
    setToasts((current) => current.filter((row) => row.id !== id))
  }, [])

  const toastValue = useMemo(() => ({ toasts, dismiss }), [dismiss, toasts])

  const value = useMemo(
    () => ({
      user, branding, booting, login, logout, refreshUser, setBranding, toast,
    }),
    [branding, booting, login, logout, refreshUser, toast, user],
  )

  return (
    <Context.Provider value={value}>
      <ToastContext.Provider value={toastValue}>{children}</ToastContext.Provider>
    </Context.Provider>
  )
}

export function useAdmin() {
  const value = useContext(Context)
  if (!value) throw new Error('useAdmin must be used inside AdminProvider')
  return value
}

export function useAdminToasts() {
  const value = useContext(ToastContext)
  if (!value) throw new Error('useAdminToasts must be used inside AdminProvider')
  return value
}
