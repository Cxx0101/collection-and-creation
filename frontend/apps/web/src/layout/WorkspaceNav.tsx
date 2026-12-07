import { NavLink } from 'react-router-dom'
import { CloneIcon, DownloadIcon, FolderIcon, GridIcon, SparkIcon, StudioIcon } from '../icons'

const navItems = [
  { label: '广场', to: '/', icon: GridIcon },
  { label: '灵感', to: '/inspiration', icon: SparkIcon },
  { label: '采集', to: '/collect', icon: DownloadIcon },
  { label: '创作', to: '/studio', icon: StudioIcon },
  { label: '复刻', to: '/clone', icon: CloneIcon },
  { label: '资产', to: '/library', icon: FolderIcon },
]

export function navClass({ isActive }: { isActive: boolean }, base: string) {
  return isActive ? `${base} active` : base
}

export function WorkspaceNav({ mobile = false }: { mobile?: boolean }) {
  return (
    <nav className={mobile ? 'mobile-tabs' : 'sidebar-nav'} aria-label={mobile ? '移动端主导航' : '主导航'}>
      {navItems.map(({ label, to, icon: Icon }) => (
        <NavLink key={to} to={to} end={to === '/'} className={(state) => navClass(state, mobile ? 'mobile-tab-btn' : 'rail-item')}>
          <Icon size={18} />
          <span className={mobile ? undefined : 'rail-label'}>{label}</span>
        </NavLink>
      ))}
    </nav>
  )
}
