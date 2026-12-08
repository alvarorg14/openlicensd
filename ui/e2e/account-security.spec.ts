import { expect, test } from '@playwright/test'
import { login } from './helpers'

test('account security displays methods and confirms removal', async ({ page }) => {
  await login(page)
  let linked = true
  await page.route('**/api/v1/auth/providers', route => route.fulfill({ json: {
    local: true,
    oidc: true,
    oidc_providers: [
      { id: 'google', name: 'Google', type: 'google', login_url: '/api/v1/auth/oidc/google/login' },
      { id: 'entra', name: 'Microsoft', type: 'entra', login_url: '/api/v1/auth/oidc/entra/login' }
    ]
  } }))
  await page.route('**/api/v1/auth/identities', route => route.fulfill({ json: { identities: linked ? [{
    id: '00000000-0000-0000-0000-000000000001', provider_id: 'google', provider_name: 'Google',
    provider_type: 'google', issuer: 'https://accounts.google.com', subject: 'example-subject',
    tenant_id: null, object_id: null, created_at: '2026-01-01T00:00:00Z', last_login_at: null, available: true
  }] : [] } }))
  await page.route('**/api/v1/auth/identities/00000000-0000-0000-0000-000000000001', async route => {
    expect(route.request().method()).toBe('DELETE')
    expect(route.request().headers()['x-csrf-token']).toBeTruthy()
    linked = false
    await route.fulfill({ status: 204 })
  })
  await page.goto('/account')
  await expect(page.getByText('Local password')).toBeVisible()
  await expect(page.getByText('example-subject')).toBeVisible()
  await expect(page.getByText('Microsoft')).toBeVisible()
  await page.getByRole('button', { name: 'Remove', exact: true }).click()
  const dialog = page.getByRole('dialog')
  await expect(dialog.getByText(/provider may still create a new account/)).toBeVisible()
  await dialog.getByRole('button', { name: 'Remove', exact: true }).click()
  await expect(page.getByText('Authentication method removed.')).toBeVisible()
  await expect(page.getByText('example-subject')).toBeHidden()
})
