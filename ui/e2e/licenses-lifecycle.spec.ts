import { expect, test } from '@playwright/test'

import {
  confirmModal,
  createProductPolicyLicense,
  licenseRow,
  login,
  openRowActions,
  uniqueSuffix
} from './helpers'

test('admin revokes, unrevokes, and deletes a license', async ({ page, request }) => {
  const suffix = uniqueSuffix()

  await login(page)
  const { licenseLabel, licenseKey, productCode } = await createProductPolicyLicense(page, suffix)
  const validationData = { key: licenseKey, product: productCode }

  await expect(page.getByLabel('License key')).toBeHidden()
  const row = licenseRow(page, licenseLabel)
  await expect(row).toBeVisible()

  await openRowActions(page, licenseLabel)
  await page.getByRole('menuitem', { name: 'Revoke' }).click()
  await confirmModal(page, 'Revoke')

  await expect(row).toContainText('Revoked')
  const revokedResponse = await request.post('/api/v1/validate', { data: validationData })
  await expect(revokedResponse).toBeOK()
  expect(await revokedResponse.json()).toMatchObject({ valid: false, reason: 'revoked' })

  await openRowActions(page, licenseLabel)
  await page.getByRole('menuitem', { name: 'Unrevoke', exact: true }).click()
  await confirmModal(page, 'Unrevoke')

  await expect(row).toContainText('Active')
  const restoredResponse = await request.post('/api/v1/validate', { data: validationData })
  await expect(restoredResponse).toBeOK()
  expect(await restoredResponse.json()).toMatchObject({ valid: true })

  await openRowActions(page, licenseLabel)
  await page.getByRole('menuitem', { name: 'Delete' }).click()
  await confirmModal(page, 'Delete')

  await expect(row).toHaveCount(0)
})
