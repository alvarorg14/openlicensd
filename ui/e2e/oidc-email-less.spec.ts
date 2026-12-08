import { expect, test } from '@playwright/test'
import { login } from './helpers'

test('email-less OIDC users render in the list and details', async ({ page }) => {
  await login(page)
  await page.route('**/api/v1/users?*', async route => {
    await route.fulfill({ json: {
      items: [{ id: '00000000-0000-4000-8000-000000000001', email: null, name: 'Email-less user', role: 'viewer', auth_provider: 'oidc', created_at: '2026-01-01T00:00:00Z', updated_at: '2026-01-01T00:00:00Z' }],
      page: 1, page_size: 20, total: 1, total_pages: 1
    } })
  })
  await page.goto('/users')
  const row = page.getByRole('row').filter({ hasText: 'Email-less user' })
  await expect(row).toBeVisible()
  await expect(row.getByText('—').first()).toBeVisible()
  await row.click()
  await expect(page.getByRole('dialog')).toBeVisible()
})
