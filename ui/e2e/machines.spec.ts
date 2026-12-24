import { expect, test } from '@playwright/test'

import { confirmModal, createProductPolicyLicense, login, openRowActions, uniqueSuffix } from './helpers'

test('admin releases a machine so another machine can activate', async ({ page, request }) => {
  await login(page)
  const { licenseLabel, licenseKey, productCode } = await createProductPolicyLicense(page, uniqueSuffix(), 1)
  const originalMachine = { fingerprint: 'original-fingerprint', hostname: 'original-host' }
  const replacementMachine = { fingerprint: 'replacement-fingerprint', hostname: 'replacement-host' }
  const validateMachine = (machine: typeof originalMachine) => request.post('/api/v1/validate', {
    data: { key: licenseKey, product: productCode, ...machine }
  })

  const activated = await validateMachine(originalMachine)
  await expect(activated).toBeOK()
  expect(await activated.json()).toMatchObject({ valid: true, activation_count: 1, max_activations: 1 })

  const blocked = await validateMachine(replacementMachine)
  await expect(blocked).toBeOK()
  expect(await blocked.json()).toMatchObject({ valid: false, reason: 'activation_limit' })

  await page.goto('/licenses')
  await openRowActions(page, licenseLabel)
  await page.getByRole('menuitem', { name: 'Manage machines', exact: true }).click()
  const machinesDialog = page.getByRole('dialog').filter({ hasText: `Machines — ${licenseLabel}` })
  const machineRow = machinesDialog.getByRole('row').filter({ hasText: originalMachine.hostname })
  await expect(machineRow.getByText('Active', { exact: true })).toBeVisible()

  await machineRow.getByRole('button', { name: 'Release machine', exact: true }).click()
  await confirmModal(page, 'Release')
  await expect(machineRow.getByText('Released', { exact: true })).toBeVisible()

  const replacement = await validateMachine(replacementMachine)
  await expect(replacement).toBeOK()
  expect(await replacement.json()).toMatchObject({ valid: true, activation_count: 1, max_activations: 1 })
})
