import { expect, test } from '@playwright/test'

import { ADMIN_EMAIL, ADMIN_PASSWORD } from './helpers'

test('invalid credentials leave the user on the login page', async ({ page }) => {
  await page.goto('/login')
  await page.getByLabel('Email', { exact: true }).fill(ADMIN_EMAIL)
  await page.getByLabel('Password', { exact: true }).fill(`${ADMIN_PASSWORD}-wrong`)
  const [response] = await Promise.all([
    page.waitForResponse('**/api/v1/auth/login'),
    page.getByRole('button', { name: 'Sign in', exact: true }).click()
  ])

  expect(response.status()).toBe(401)
  await expect(page.getByText('Invalid email or password', { exact: true })).toBeVisible()
  await expect(page).toHaveURL(/\/login\/?$/)
})

test('SSO failure shows a message and leaves local sign-in available', async ({ page }) => {
  await page.goto('/login?error=sso_failed')

  await expect(page.getByText('Single sign-on failed. Please try again or use your email and password.')).toBeVisible()
  await expect(page.getByLabel('Email', { exact: true })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Sign in', exact: true })).toBeVisible()
})
