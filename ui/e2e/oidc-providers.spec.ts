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

test('mobile login supports keyboard navigation and an accessible password toggle', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 700 })
  await page.route('**/api/v1/auth/providers', route => route.fulfill({ json: {
    local: true,
    oidc: true,
    oidc_providers: [
      { id: 'google', name: 'Google', type: 'google', login_url: '/api/v1/auth/oidc/google/login' },
      { id: 'entra', name: 'Microsoft', type: 'entra', login_url: '/api/v1/auth/oidc/entra/login' }
    ]
  } }))
  await page.goto('/login')
  const google = page.getByRole('button', { name: 'Sign in with Google' })
  const microsoft = page.getByRole('button', { name: 'Sign in with Microsoft' })
  const email = page.getByLabel('Email', { exact: true })
  const password = page.getByLabel('Password', { exact: true })
  await expect(google).toBeVisible()
  await expect(microsoft).toBeVisible()
  await expect(email).toBeVisible()
  await expect(password).toHaveAttribute('type', 'password')
  await google.focus()
  await page.keyboard.press('Tab')
  await expect(microsoft).toBeFocused()
  await page.keyboard.press('Tab')
  await expect(email).toBeFocused()
  const showPassword = page.getByRole('button', { name: 'Show password' })
  await showPassword.focus()
  await page.keyboard.press('Enter')
  await expect(password).toHaveAttribute('type', 'text')
  await expect(page.getByRole('button', { name: 'Hide password' })).toBeFocused()
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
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
