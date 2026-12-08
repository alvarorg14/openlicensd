import { expect, test } from '@playwright/test'

test('login lists configured OIDC providers and local authentication', async ({ page }) => {
  await page.route('**/api/v1/auth/providers', async route => {
    await route.fulfill({ json: {
      local: true,
      oidc: true,
      oidc_providers: [
        { id: 'google', name: 'Google', type: 'google', login_url: '/api/v1/auth/oidc/google/login' },
        { id: 'entra', name: 'Microsoft', type: 'entra', login_url: '/api/v1/auth/oidc/entra/login' }
      ]
    } })
  })
  await page.goto('/login')
  await expect(page.getByRole('button', { name: 'Sign in with Google' })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Sign in with Microsoft' })).toBeVisible()
  await expect(page.getByLabel('Email', { exact: true })).toBeVisible()
})

test('SSO-only login hides local authentication', async ({ page }) => {
  await page.route('**/api/v1/auth/providers', async route => {
    await route.fulfill({ json: {
      local: false,
      oidc: true,
      oidc_providers: [{ id: 'entra', name: 'Microsoft', type: 'entra', login_url: '/api/v1/auth/oidc/entra/login' }]
    } })
  })
  await page.goto('/login')
  await expect(page.getByRole('button', { name: 'Sign in with Microsoft' })).toBeVisible()
  await expect(page.getByLabel('Email', { exact: true })).toHaveCount(0)
})

test('Google-only login displays the configured provider', async ({ page }) => {
  await page.route('**/api/v1/auth/providers', route => route.fulfill({ json: {
    local: false,
    oidc: true,
    oidc_providers: [{ id: 'google', name: 'Google', type: 'google', login_url: '/api/v1/auth/oidc/google/login' }]
  } }))
  await page.goto('/login')
  await expect(page.getByRole('button', { name: 'Sign in with Google' })).toBeVisible()
  await expect(page.getByLabel('Email', { exact: true })).toHaveCount(0)
})

test('provider discovery failure does not advertise an unavailable login method', async ({ page }) => {
  await page.route('**/api/v1/auth/providers', route => route.abort())
  await page.goto('/login')
  await expect(page.getByText('Sign-in methods are temporarily unavailable. Please try again.')).toBeVisible()
  await expect(page.getByLabel('Email', { exact: true })).toHaveCount(0)
})

test('SSO-only failure does not suggest unavailable password login', async ({ page }) => {
  await page.route('**/api/v1/auth/providers', route => route.fulfill({ json: {
    local: false,
    oidc: true,
    oidc_providers: [{ id: 'entra', name: 'Microsoft', type: 'entra', login_url: '/api/v1/auth/oidc/entra/login' }]
  } }))
  await page.goto('/login?error=sso_failed')
  await expect(page.getByText('Single sign-on failed. Please try again.', { exact: true })).toBeVisible()
  await expect(page.getByLabel('Email', { exact: true })).toHaveCount(0)
})
