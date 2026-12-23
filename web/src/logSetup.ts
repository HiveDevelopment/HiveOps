export function logSetup(serverID: string, path: string, remote: boolean, baseURL: string, tokenFile: string, stats = false) {
  if (!serverID || !path.trim()) throw new Error('Enter the file’s path on the machine that reads it.')
  const local = { server_id: serverID, path, ...(stats && { stats }) }
  if (!remote) return { central: local }
  let url: URL
  try { url = new URL(baseURL) } catch { throw new Error('Enter the relay’s HTTPS address.') }
  if (url.username || url.password || baseURL.includes('?') || baseURL.includes('#') || (url.protocol !== 'https:' && !(url.protocol === 'http:' && ['127.0.0.1', '[::1]'].includes(url.hostname)))) throw new Error('Use HTTPS without a password, query or fragment. HTTP is allowed only for loopback testing.')
  if (!tokenFile.trim()) throw new Error('Enter the token file path on the HiveOps machine.')
  return { central: { server_id: serverID, url: `${url.toString().replace(/\/$/, '')}/v1/${stats ? 'stats' : 'logs'}/${encodeURIComponent(serverID)}`, token_file: tokenFile, ...(stats && { stats }) }, relay: local }
}
