export function loginDestination(state: unknown) {
  const redirect = state as { from?: unknown; returnState?: unknown } | null
  const from = redirect?.from
  const home = { path: '/', state: null }
  if (typeof from !== 'string' || !from.startsWith('/') || from.startsWith('//')) return home
  try {
    const target = new URL(from, window.location.origin)
    if (target.origin === window.location.origin && !target.pathname.startsWith('//') && !/^\/(?:login|register)(?:\/|$)/i.test(target.pathname)) {
      return { path: target.pathname + target.search + target.hash, state: redirect?.returnState ?? null }
    }
  } catch {
    return home
  }
  return home
}
