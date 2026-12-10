import { expect, test } from '@playwright/test'
import { login } from './helpers'

test('email-less OIDC users render in the list and details', async ({ page }) => {
  await login(page)
  let identityRequests = 0
  await page.route('**/api/v1/users/*/identities', async route => {
    identityRequests++
    await route.fulfill({ json: { identities: [] } })
  })
  await page.route('**/api/v1/users/*/related-accounts', route => route.fulfill({ json: { accounts: [] } }))
  await page.route('**/api/v1/users?*', async route => {
    await route.fulfill({ json: {
      items: [{ id: '00000000-0000-4000-8000-000000000001', email: null, name: 'Email-less user', role: 'viewer', auth_provider: 'oidc', authentication_methods: [{ type: 'oidc', provider_id: 'entra', provider_name: 'Microsoft', available: true }], created_at: '2026-01-01T00:00:00Z', updated_at: '2026-01-01T00:00:00Z' }],
      page: 1, page_size: 20, total: 1, total_pages: 1
    } })
  })
  await page.goto('/users')
  const row = page.getByRole('row').filter({ hasText: 'Email-less user' })
  await expect(row).toBeVisible()
  await expect(row.getByText('Microsoft')).toBeVisible()
  await expect(row.getByText('—').first()).toBeVisible()
  expect(identityRequests).toBe(0)
  await row.click()
  await expect(page.getByRole('dialog')).toBeVisible()
  await expect.poll(() => identityRequests).toBe(1)
})

test('administrator provisions a verified OIDC subject with fresh authentication', async ({ page }) => {
  await login(page)
  const userID = '00000000-0000-4000-8000-000000000001'
  let provisioned: unknown = null
  await page.route('**/api/v1/auth/providers', route => route.fulfill({ json: {
    local: true, oidc: true,
    oidc_providers: [{ id: 'entra', name: 'Microsoft', type: 'entra', login_url: '/api/v1/auth/oidc/entra/login' }]
  } }))
  await page.route('**/api/v1/users?*', route => route.fulfill({ json: {
    items: [{ id: userID, email: null, name: 'Email-less user', role: 'viewer', auth_provider: 'oidc', created_at: '2026-01-01T00:00:00Z', updated_at: '2026-01-01T00:00:00Z' }],
    page: 1, page_size: 20, total: 1, total_pages: 1
  } }))
  await page.route('**/api/v1/users/*/related-accounts', route => route.fulfill({ json: { accounts: [] } }))
  await page.route('**/api/v1/users/*/identities', async route => {
    if (route.request().method() === 'POST') {
      provisioned = route.request().postDataJSON()
      await route.fulfill({ status: 201, json: { id: '00000000-0000-4000-8000-000000000002' } })
    } else await route.fulfill({ json: { identities: [] } })
  })
  await page.goto('/users')
  await page.getByRole('row').filter({ hasText: 'Email-less user' }).click()
  await page.getByRole('button', { name: 'Provision identity', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: 'Provision external identity' })
  await expect(dialog.getByText(/Object ID are not the OIDC subject/)).toBeVisible()
  await dialog.getByRole('combobox').click()
  await page.getByRole('option', { name: 'Microsoft' }).click()
  await dialog.getByLabel('Exact OIDC subject (sub)').fill('verified-subject')
  await dialog.getByRole('checkbox').check()
  await dialog.getByRole('button', { name: 'Provision identity', exact: true }).click()
  const verify = page.getByRole('dialog', { name: 'Verify your identity' })
  await verify.getByLabel('Current password').fill('admin')
  await verify.getByRole('button', { name: 'Verify password' }).click()
  await expect.poll(() => provisioned).toEqual({ provider: 'entra', subject: 'verified-subject', confirm: true })
})
