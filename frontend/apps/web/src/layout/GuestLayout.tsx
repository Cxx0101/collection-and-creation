import { Link, NavLink, useLocation } from 'react-router-dom'
import { GridIcon, SparkIcon } from '../icons'
import { BrandIdentity } from '../Brand'

export default function GuestLayout({ children }: { children: React.ReactNode }) {
  const { pathname, search, hash, state } = useLocation()
  const loginState = { from: pathname + search + hash, returnState: state }
  return (
    <div className="app-shell guest-shell">
      <aside className="sidebar guest-sidebar">
        <Link className="brand" to="/" aria-label="返回首页">
          <BrandIdentity />
        </Link>
        <nav className="sidebar-nav" aria-label="公开导航">
          <NavLink to="/" end className={({ isActive }) => `rail-item ${isActive ? 'active' : ''}`}>
            <GridIcon size={18} />
            <span className="rail-label">广场</span>
          </NavLink>
          <NavLink to="/inspiration" className={({ isActive }) => `rail-item ${isActive ? 'active' : ''}`}>
            <SparkIcon size={18} />
            <span className="rail-label">灵感</span>
          </NavLink>
        </nav>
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
          <Link className="pill-btn" to="/inspiration">灵感</Link>
          <Link className="pill-btn" to="/login" state={loginState}>登录</Link>
        </div>
      </header>

      <main className="main-wrap guest-main">
        <div className="container">{children}</div>
      </main>
    </div>
  )
}
