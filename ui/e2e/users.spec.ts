import { expect, test } from '@playwright/test'

import { confirmModal, login, openRowActions, selectMenuOption, submitDialog, testUser } from './helpers'

test('admin creates, edits, disables, enables, and deletes a user', async ({ page }) => {
  const user = testUser('viewer')

  await login(page)
  await page.goto('/users')
  await page.getByRole('button', { name: 'Create user', exact: true }).click()
  const createDialog = page.getByRole('dialog').filter({ hasText: 'Create user' })
  await createDialog.getByLabel(/^Name/).fill(user.name)
  await createDialog.getByLabel(/^Email/).fill(user.email)
  await createDialog.getByLabel(/^Password/).fill(user.password)
  await submitDialog(createDialog, 'Create')
  await expect(createDialog).toBeHidden()

  const row = page.getByRole('row').filter({ hasText: user.email })
  await expect(row.getByText(user.name, { exact: true })).toBeVisible()
  await expect(row.getByText('viewer', { exact: true })).toBeVisible()
  await expect(row.getByText('Active', { exact: true })).toBeVisible()

  await openRowActions(page, user.email)
  await page.getByRole('menuitem', { name: 'Edit', exact: true }).click()
  const editDialog = page.getByRole('dialog').filter({ hasText: 'Edit user' })
  await selectMenuOption(page, 'Viewer', 'Operator', editDialog)
  await submitDialog(editDialog, 'Save')
  await expect(editDialog).toBeHidden()
  await expect(row.getByText('operator', { exact: true })).toBeVisible()

  await openRowActions(page, user.email)
  await page.getByRole('menuitem', { name: 'Disable', exact: true }).click()
  await confirmModal(page, 'Disable')
  await expect(row.getByText('Disabled', { exact: true })).toBeVisible()

  await openRowActions(page, user.email)
  await page.getByRole('menuitem', { name: 'Enable', exact: true }).click()
  await expect(row.getByText('Active', { exact: true })).toBeVisible()

  await openRowActions(page, user.email)
  await page.getByRole('menuitem', { name: 'Delete', exact: true }).click()
  await confirmModal(page, 'Delete')
  await expect(page.getByText('User deleted', { exact: true })).toBeVisible()
  await expect(row).toHaveCount(0)
})
