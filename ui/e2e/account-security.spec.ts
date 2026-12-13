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
    tenant_id: null, object_id: null, created_at: '2026-01-01T00:00:00Z', last_login_at: null, available: true, state: 'active'
  }] : [] } }))
  await page.route('**/api/v1/auth/identities/00000000-0000-0000-0000-000000000001', async route => {
    expect(route.request().method()).toBe('DELETE')
    expect(route.request().headers()['x-csrf-token']).toBeTruthy()
    linked = false
    await route.fulfill({ status: 204 })
  })
  await page.goto('/account')
  await expect(page.getByText('Local password')).toBeVisible()
  await page.getByText('Identity details', { exact: true }).click()
  await expect(page.getByText('example-subject')).toBeVisible()
  await expect(page.getByText('Microsoft')).toBeVisible()
  await page.getByRole('button', { name: 'Unlink', exact: true }).click()
  const dialog = page.getByRole('dialog')
  await expect(dialog.getByText(/identity will remain reserved/)).toBeVisible()
  await dialog.getByRole('button', { name: 'Unlink', exact: true }).click()
  const verification = page.getByRole('dialog', { name: 'Verify your identity' })
  await verification.getByLabel('Current password').fill('admin')
  await verification.getByRole('button', { name: 'Verify password' }).click()
  await expect(page.getByText('Authentication method removed.')).toBeVisible()
  await expect(page.getByText('example-subject')).toBeHidden()
})

test('identity linking waits for explicit confirmation and can be cancelled', async ({ page }) => {
  await login(page)
  let confirmed = false
  let cancelled = false
  await page.route('**/api/v1/auth/identities/preview', route => route.fulfill({ json: {
    provider_name: 'Example', provider_type: 'generic', name: 'Example user',
    email: 'person@example.com', email_verified: false, tenant_id: null
  } }))
  await page.route('**/api/v1/auth/identities/confirm', async route => {
    confirmed = true
    await route.fulfill({ status: 201, json: { id: '00000000-0000-0000-0000-000000000001' } })
  })
  await page.route('**/api/v1/auth/identities/cancel', async route => {
    cancelled = true
    await route.fulfill({ status: 204 })
  })
  await page.goto('/account#oidc_link=pending&provider=example')
  await expect(page.getByText('Review identity link')).toBeVisible()
  await expect(page.getByText(/unverified provider information/)).toBeVisible()
  expect(confirmed).toBe(false)
  await page.getByRole('button', { name: 'Cancel', exact: true }).click()
  await expect(page.getByText('Review identity link')).toBeHidden()
  expect(cancelled).toBe(true)
  expect(confirmed).toBe(false)
})
