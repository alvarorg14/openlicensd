import assert from 'node:assert/strict'
import { afterEach, test } from 'node:test'
import { useReauthentication } from '../composables/useReauthentication.ts'

const originalFetch = globalThis.$fetch

afterEach(() => {
  if (originalFetch === undefined) {
    delete globalThis.$fetch
  } else {
    globalThis.$fetch = originalFetch
  }
})

test('reauthentication checks each operation with session credentials', async () => {
  const requests = []
  globalThis.$fetch = async (path, options) => {
    requests.push({ path, options })
    return { verified: options.query.scope === 'identity.link' }
  }

  const { verified } = useReauthentication()
  assert.equal(await verified('identity.link'), true)
  assert.equal(await verified('identity.unlink'), false)
  assert.equal(await verified('identity.admin'), false)
  assert.deepEqual(requests.map(request => request.path), [
    '/api/v1/auth/reauthenticate',
    '/api/v1/auth/reauthenticate',
    '/api/v1/auth/reauthenticate'
  ])
  assert.deepEqual(requests.map(request => request.options.query.scope), [
    'identity.link', 'identity.unlink', 'identity.admin'
  ])
  assert.ok(requests.every(request => request.options.credentials === 'include'))
})

test('reauthentication errors propagate instead of granting a proof', async () => {
  const failure = new Error('reauthentication unavailable')
  globalThis.$fetch = async () => { throw failure }
  await assert.rejects(useReauthentication().verified('identity.admin'), failure)
})
