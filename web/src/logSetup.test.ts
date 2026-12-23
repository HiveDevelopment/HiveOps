import { expect, it } from 'vitest'
import { logSetup } from './logSetup'

it('builds matching local/remote mappings without putting a token into the URL', () => {
  expect(logSetup('server', 'D:/game/games.log', false, '', '')).toEqual({ central: { server_id: 'server', path: 'D:/game/games.log' } })
  const remote = logSetup('server', '/game/games.log', true, 'https://logs.example.com/', './relay.token')
  expect(remote.central).toEqual({ server_id: 'server', url: 'https://logs.example.com/v1/logs/server', token_file: './relay.token' })
  expect(remote.relay).toEqual({ server_id: 'server', path: '/game/games.log' })
})
it('marks the statistics file on both machines', () => {
  expect(logSetup('server', 'D:/s.log', false, '', '', true)).toEqual({ central: { server_id: 'server', path: 'D:/s.log', stats: true } })
  expect(logSetup('server', '/s.log', true, 'https://logs.example.com', 't', true)).toEqual({ central: { server_id: 'server', url: 'https://logs.example.com/v1/stats/server', token_file: 't', stats: true }, relay: { server_id: 'server', path: '/s.log', stats: true } })
})
it('rejects missing paths, insecure remote hosts and credentials in addresses', () => {
  for (const url of ['http://logs.example.com', 'https://user:secret@logs.example.com', 'https://logs.example.com?token=x', 'https://logs.example.com#x', 'https://logs.example.com?', 'https://logs.example.com#']) expect(() => logSetup('server', '/game/log', true, url, './token')).toThrow()
  expect(() => logSetup('server', '', false, '', '')).toThrow()
  expect(() => logSetup('server', '/game/log', true, 'https://logs.example.com', '')).toThrow()
})
