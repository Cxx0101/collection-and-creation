import { Link, useLocation } from 'react-router-dom'
import { PulseIcon, UserIcon, WalletIcon } from '../icons'
import { BrandIdentity } from '../Brand'
import { WorkspaceNav } from './WorkspaceNav'

export default function GuestLayout({ children }: { children: React.ReactNode }) {
  const { pathname, search, hash, state } = useLocation()
  const loginState = { from: pathname + search + hash, returnState: state }
  const taskLoginState = { ...loginState, returnState: { ...state, openTaskDrawer: true } }
  return (
    <div className="app-shell guest-shell">
      <aside className="sidebar guest-sidebar">
        <Link className="brand" to="/" aria-label="返回首页">
          <BrandIdentity />
        </Link>
        <WorkspaceNav />
        <div className="rail-group">
          <span className="rail-group-label">工作台</span>
          <Link to="/login" state={taskLoginState} className="rail-item">
            <PulseIcon size={18} />
            <span className="rail-label">任务</span>
          </Link>
          <Link to="/credits" className="rail-item">
            <WalletIcon size={18} />
            <span className="rail-label">积分</span>
          </Link>
          <Link to="/profile" className="rail-item">
            <UserIcon size={18} />
            <span className="rail-label">个人中心</span>
          </Link>
        </div>
        <div className="rail-spacer" />
        <Link to="/login" state={loginState} className="btn btn-primary guest-login">
          登录 / 注册
        </Link>
      </aside>

      <header className="mobile-top guest-mobile-top">
        <Link className="brand" to="/" aria-label="返回首页">
          <BrandIdentity />
        </Link>
        <div className="mobile-top-actions">
          <Link className="pill-btn" to="/credits" aria-label="积分"><WalletIcon size={16} /></Link>
          <Link className="pill-btn" to="/login" state={taskLoginState} aria-label="任务"><PulseIcon size={16} /></Link>
          <Link className="pill-btn" to="/login" state={loginState}>登录</Link>
        </div>
      </header>
      <WorkspaceNav mobile />

      <main className="main-wrap">
        <div className="container">{children}</div>
      </main>
    </div>
  )
}
