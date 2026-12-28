// The address says which page is open: its path and query, such as /leaderboard?page=2.
// A plugin page has its own copy of this file, so both follow the event on the window.
export const addressChanged = 'hiveops-address'
// The server answers these with the website too. Keep them the same as in web/embed.go.
const page = /^\/(?:(?:servers|players|leaderboard|commands|about|live|login|admin)(?:[/?]|$)|$)/
export const isPage = (address: string) => page.test(address)
export const address = () => window.location.pathname + window.location.search

/** Opens another page of the website without loading everything again. */
export function openAddress(to: string, replace = false) {
  if (to === address()) return
  window.history[replace ? 'replaceState' : 'pushState'](null, '', to)
  window.dispatchEvent(new Event(addressChanged))
}

/** The address to show instead: links from before had a # in front, and a slash at the end means nothing. */
export function tidyAddress(path: string, query: string, hash: string): string {
  if (hash.startsWith('#/')) return isPage(hash.slice(1)) ? hash.slice(1) : '/'
  return (path.replace(/\/+$/, '') || '/') + query
}
function tidy() {
  const { pathname, search, hash } = window.location, to = tidyAddress(pathname, search, hash)
  if (hash.startsWith('#/') || to !== pathname + search) window.history.replaceState(null, '', to)
}

function follow(event: MouseEvent) {
  if (event.defaultPrevented || event.button || event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return
  const link = event.target instanceof Element ? event.target.closest<HTMLAnchorElement>('a[href]') : null
  if (!link || (link.target && link.target !== '_self') || link.hasAttribute('download') || link.origin !== window.location.origin || link.hash) return
  const to = link.pathname + link.search
  if (!isPage(to)) return
  event.preventDefault(); openAddress(to)
}

/** Once, before the first page is drawn. */
export function startAddresses() {
  tidy()
  const changed = () => { tidy(); window.dispatchEvent(new Event(addressChanged)) }
  window.addEventListener('popstate', changed)
  window.addEventListener('hashchange', () => { if (window.location.hash.startsWith('#/')) changed() })
  document.addEventListener('click', follow)
}
