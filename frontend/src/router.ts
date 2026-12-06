// hash 路由：参考 workbuddy-manager 的 (auth)/(main) 分组与跳转行为。
// 未登录访问任何页 → #/login；登录成功 → 跳回目标页或默认 #/keys。

export type Route = 'login' | 'accounts' | 'keys' | 'models' | 'usage' | 'logs'

export function currentRoute(): Route {
  const hash = window.location.hash.replace(/^#\/?/, '')
  if (hash === 'login') return 'login'
  if (hash === 'accounts') return 'accounts'
  if (hash === 'models') return 'models'
  if (hash === 'usage') return 'usage'
  if (hash === 'logs') return 'logs'
  return 'keys'
}

export function navigate(route: Route) {
  window.location.hash = '#/' + route
}

// savedRoute 记录未登录时想去的页面，登录后跳回。
let savedRoute: Route | null = null

export function requireAuthRoute(loggedIn: boolean): Route | null {
  if (loggedIn) return savedRoute
  const r = currentRoute()
  if (r !== 'login') {
    savedRoute = r
    navigate('login')
  }
  return null
}

export function afterLogin(): Route {
  const target = savedRoute ?? 'keys'
  savedRoute = null
  navigate(target)
  return target
}
