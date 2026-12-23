export const MAX_DIRECTORY_PAGE = 100000
export function nextDirectoryPage(page: number, hasNext: boolean) { return hasNext && page < MAX_DIRECTORY_PAGE ? page + 1 : null }
export type Directory = 'servers' | 'players'
export interface DirectoryPage<T> { items: T[]; page: number; page_size: number; total: number; total_pages: number; has_next: boolean }
export function defaultPageSize(section: Directory) { return section === 'servers' ? 5 : 25 }
export function directoryParams(section: Directory, query: string) {
  const params = new URLSearchParams(query)
  function integer(key: string, fallback: number, maximum: number) {
    const values = params.getAll(key)
    if (!values.length) return fallback
    const value = values[0] || ''
    if (values.length !== 1 || !/^[1-9][0-9]{0,5}$/.test(value) || Number(value) > maximum) throw new Error('Invalid page link. Open the first page to continue.')
    return Number(value)
  }
  return { page: integer('page', 1, MAX_DIRECTORY_PAGE), size: integer('page_size', defaultPageSize(section), section === 'servers' ? 25 : 50), search: params.get('q') || '' }
}
export function directoryQuery(page: number, size: number, search = '') {
  const query = new URLSearchParams({ page: String(page), page_size: String(size) })
  if (search) query.set('q', search)
  return query.toString()
}
export function directoryURL(section: Directory, page: number, size: number, search = '', profile = '') {
  return `#/${section}${profile ? `/${encodeURIComponent(profile)}` : ''}?${directoryQuery(page, size, search)}`
}
