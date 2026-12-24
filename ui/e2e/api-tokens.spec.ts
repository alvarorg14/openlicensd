import { expect, test } from '@playwright/test'

import { confirmModal, login, openRowActions, submitDialog, uniqueSuffix } from './helpers'

test('admin sees the API token secret once, revokes the token, and deletes it', async ({ page, request }) => {
  const tokenName = `E2E Token ${uniqueSuffix()}`

  await login(page)
  await page.goto('/api-tokens')
  await page.getByRole('button', { name: 'Create token', exact: true }).first().click()
  const createDialog = page.getByRole('dialog').filter({ hasText: 'Create API token' })
  await createDialog.getByLabel(/^Name/).fill(tokenName)
  await submitDialog(createDialog, 'Create')

  const secretDialog = page.getByRole('dialog').filter({ hasText: 'API token created' })
  await expect(secretDialog.getByText('The full API token is shown only once and cannot be retrieved later.')).toBeVisible()
  const secretField = secretDialog.getByRole('textbox')
  await expect(secretField).toHaveValue(/\S+/)
  const secret = await secretField.inputValue()
  await submitDialog(secretDialog, 'Done')
  await expect(secretDialog).toBeHidden()

  const headers = { Authorization: `Bearer ${secret}` }
  await expect(await request.get('/api/v1/licenses', { headers })).toBeOK()

  const row = page.getByRole('row').filter({ hasText: tokenName })
  await expect(row.getByText('Active', { exact: true })).toBeVisible()
  await expect(row).not.toContainText(secret)

  await openRowActions(page, tokenName)
  await page.getByRole('menuitem', { name: 'View details', exact: true }).click()
  const detailsDialog = page.getByRole('dialog').filter({ hasText: tokenName })
  await expect(detailsDialog).toBeVisible()
  await expect(detailsDialog).not.toContainText(secret)
  await expect(detailsDialog.getByRole('textbox')).toHaveCount(0)
  await expect(secretDialog).toBeHidden()
  await submitDialog(detailsDialog, 'Close')
  await expect(detailsDialog).toBeHidden()

  await openRowActions(page, tokenName)
  await page.getByRole('menuitem', { name: 'Revoke', exact: true }).click()
  await confirmModal(page, 'Revoke')
  await expect(row.getByText('Revoked', { exact: true })).toBeVisible()
  const revokedResponse = await request.get('/api/v1/licenses', { headers })
  expect(revokedResponse.status()).toBe(401)

  await openRowActions(page, tokenName)
  await page.getByRole('menuitem', { name: 'Delete', exact: true }).click()
  await confirmModal(page, 'Delete')
  await expect(page.getByText('API token deleted', { exact: true })).toBeVisible()
  await expect(row).toHaveCount(0)
})
