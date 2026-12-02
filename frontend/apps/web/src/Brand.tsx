import { useApp } from './AppContext'
import { ProofMarkIcon } from './icons'

export function BrandIdentity() {
  const { config } = useApp()
  const name = config?.site.name || '星芒创作 SparkStudio'
  const logoUrl = config?.site.logoUrl
  return (
    <>
      <span className={`brand-mark${logoUrl ? ' has-image' : ''}`} aria-hidden="true">
        {logoUrl ? <img src={logoUrl} alt="" /> : <ProofMarkIcon size={17} />}
      </span>
      <span className="brand-name" title={name}>{name}</span>
    </>
  )
}

export function UserAvatar({
  src,
  name,
  size = 28,
}: {
  src?: string
  name?: string
  size?: number
}) {
  return (
    <span className={`avatar-circle${src ? ' has-image' : ''}`} style={{ width: size, height: size }} aria-hidden="true">
      {src ? <img src={src} alt="" /> : name?.charAt(0) || '创'}
    </span>
  )
}
