<template>
  <UContainer class="py-6 pb-20 lg:pb-6 space-y-6">
    <div class="flex flex-col gap-4 sm:flex-row sm:items-center sm:justify-between animate-fade-in-up">
      <div>
        <h2 class="text-2xl font-medium tracking-brand text-highlighted">Users</h2>
        <p class="text-sm text-muted mt-0.5">Manage admin accounts and roles</p>
      </div>
      <UButton
        color="primary"
        icon="i-lucide-plus"
        size="md"
        class="transition-app shrink-0"
        @click="openCreate"
      >
        Create user
      </UButton>
    </div>

    <UAlert v-if="error" color="error" variant="subtle" :title="error" class="animate-fade-in" />

    <UCard class="shadow-app border-0 ring-1 ring-default overflow-hidden">
      <div class="flex flex-col gap-3 sm:flex-row sm:items-center border-b border-default pb-4 mb-4">
        <UInput
          :model-value="search"
          icon="i-lucide-search"
          placeholder="Search by name or email..."
          class="sm:flex-1"
          @update:model-value="setSearch"
        />
      </div>

      <div v-if="loading" class="space-y-3">
        <div v-for="i in 4" :key="i" class="h-12 rounded-lg animate-shimmer" />
      </div>

      <div
        v-else-if="items.length === 0"
        class="flex flex-col items-center justify-center py-16 px-4 text-center"
      >
        <h3 class="text-lg font-medium tracking-brand text-highlighted mb-1">
          {{ total === 0 && !search ? 'No users yet' : 'No matching users' }}
        </h3>
        <p class="text-sm text-muted mb-6">
          Create users to grant access to the admin console.
        </p>
        <UButton v-if="total === 0 && !search" color="primary" icon="i-lucide-plus" @click="openCreate">
          Create user
        </UButton>
      </div>

      <template v-else>
        <UTable
          v-model:sorting="sorting"
          :columns="columns"
          :data="items"
          :sorting-options="{ manualSorting: true }"
          class="[&_tbody_tr]:transition-app [&_tbody_tr:hover]:bg-muted [&_tbody_tr]:cursor-pointer"
          @select="(_e, row) => openDetails(row.original)"
        >
          <template #name-cell="{ row }">
            <span class="font-medium text-highlighted">{{ row.original.name }}</span>
          </template>

          <template #email-cell="{ row }">
            <span class="text-toned">{{ row.original.email || '—' }}</span>
          </template>

          <template #role-cell="{ row }">
            <UBadge color="neutral" variant="subtle" size="sm" class="capitalize">{{ row.original.role }}</UBadge>
          </template>

          <template #auth_provider-cell="{ row }">
            <span class="text-sm">{{ authenticationMethods(row.original) }}</span>
          </template>

          <template #status-cell="{ row }">
            <UBadge
              :color="row.original.disabled_at ? 'error' : 'success'"
              variant="subtle"
              size="sm"
            >
              {{ row.original.disabled_at ? 'Disabled' : 'Active' }}
            </UBadge>
          </template>

          <template #last_login_at-cell="{ row }">
            <span>{{ row.original.last_login_at ? formatDate(row.original.last_login_at) : '—' }}</span>
          </template>

          <template #actions-cell="{ row }">
            <UDropdownMenu :items="getActionItems(row.original)">
              <UButton
                color="neutral"
                variant="ghost"
                icon="i-lucide-ellipsis-vertical"
                size="sm"
                :loading="actionId === row.original.id"
              />
            </UDropdownMenu>
          </template>
        </UTable>

        <div v-if="totalPages > 1" class="flex justify-end pt-4 border-t border-default mt-4">
          <UPagination
            :page="page"
            :items-per-page="pageSize"
            :total="total"
            @update:page="setPage"
          />
        </div>
      </template>
    </UCard>

    <UCard>
      <template #header><h3 class="font-medium">Detached and revoked identities</h3></template>
      <p class="text-sm text-muted mb-3">These identities cannot automatically create accounts. Releasing one permits future provisioning or reassignment.</p>
      <UAlert v-if="reservationError" color="error" variant="subtle" :title="reservationError" />
      <p v-if="!reservations.length" class="text-sm text-muted">No identity reservations on this page.</p>
      <div v-for="identity in reservations" :key="identity.id" class="border-t border-default py-3 space-y-2 text-sm break-all">
        <div><strong>{{ identity.provider_id }}</strong> · {{ identity.state }} · {{ identity.issuer }} · {{ identity.subject }}</div>
        <div>Original user: {{ identity.user_id || 'Deleted account' }}</div>
        <div class="flex flex-wrap gap-2">
          <UButton v-if="identity.state === 'detached'" size="xs" color="error" variant="outline" @click="openTransition(identity, 'revoke')">Revoke</UButton>
          <UButton v-if="identity.state === 'revoked' && identity.user_id" size="xs" color="primary" variant="outline" @click="openTransition(identity, 'restore')">Restore</UButton>
          <UButton size="xs" color="error" variant="outline" @click="openTransition(identity, 'release')">Release</UButton>
        </div>
      </div>
      <UPagination v-if="reservationTotal > 25" :page="reservationPage" :items-per-page="25" :total="reservationTotal" @update:page="setReservationPage" />
    </UCard>

    <UserFormModal v-model:open="showForm" :user="editingUser" @saved="refresh" />

    <ResetUserPasswordModal v-model:open="showReset" :user="resetTarget" />

    <DetailsModal
      v-model:open="showDetails"
      :title="detailsUser?.name ?? 'User details'"
      icon="i-lucide-user"
      icon-bg-class="bg-brand-100 dark:bg-brand-900/40"
      icon-class="text-brand-600 dark:text-brand-400"
      :items="detailsItems"
    >
      <template #top>
        <UButton size="xs" color="neutral" variant="outline" @click="openProvision">Provision identity</UButton>
        <UButton size="xs" color="error" variant="outline" @click="showRevokeSessions = true">Revoke all sessions</UButton>
        <div v-if="detailsUser && relatedAccounts[detailsUser.id]?.length" class="space-y-1 text-sm">
          <p class="font-medium">Potential related accounts</p>
          <p class="text-muted">A provider-supplied or account email matches. This does not establish that the accounts belong to the same person.</p>
          <p v-for="account in relatedAccounts[detailsUser.id]" :key="account.id">{{ account.name }} ({{ account.id }})</p>
        </div>
        <UAlert v-if="detailsUser && relatedAccountErrors[detailsUser.id]" color="error" variant="subtle" title="Could not check potential related accounts." />
        <UAlert v-if="detailsUser && identityLoadErrors[detailsUser.id]" color="error" variant="subtle" title="Could not load identity details." />
        <div v-for="identity in userIdentities[detailsUser?.id ?? ''] ?? []" :key="identity.id" class="space-y-1 text-xs text-muted break-all border-b border-default pb-3">
          <div class="flex items-center justify-between gap-2">
            <span class="font-medium text-highlighted">{{ identity.provider_name }} ({{ identity.provider_type }}) · {{ identity.state }}</span>
            <div class="flex gap-1">
              <UButton v-if="identity.state === 'active'" size="xs" color="error" variant="ghost" @click="openUnlink(identity)">Unlink</UButton>
              <UButton v-if="identity.state !== 'revoked'" size="xs" color="error" variant="ghost" @click="openTransition(identity, 'revoke')">Revoke</UButton>
              <UButton v-if="identity.state === 'revoked'" size="xs" color="primary" variant="ghost" @click="openTransition(identity, 'restore')">Restore</UButton>
              <UButton v-if="identity.state !== 'active'" size="xs" color="error" variant="ghost" @click="openTransition(identity, 'release')">Release</UButton>
            </div>
          </div>
          <div>Issuer: {{ identity.issuer }}</div>
          <div>Subject: {{ identity.subject }}</div>
          <div>Provider email: {{ identity.email || 'Not provided' }} <span v-if="identity.email">({{ identity.email_verified === true ? 'verified' : identity.email_verified === false ? 'unverified' : 'verification not provided' }})</span></div>
          <div v-if="identity.preferred_username">Preferred username: {{ identity.preferred_username }}</div>
          <div v-if="identity.tenant_id">Tenant: {{ identity.tenant_id }}</div>
          <div v-if="identity.object_id">Object ID: {{ identity.object_id }}</div>
          <div>Linked: {{ formatDate(identity.created_at) }}</div>
          <div v-if="identity.last_login_at">Last sign-in: {{ formatDate(identity.last_login_at) }}</div>
        </div>
      </template>
    </DetailsModal>

    <UModal v-model:open="showProvision" title="Provision external identity">
      <template #body>
        <form class="space-y-4" @submit.prevent="confirmProvision">
          <p class="text-sm text-muted">Verify the exact OIDC subject with the provider. Email, username, and Microsoft Entra Object ID are not the OIDC subject. This will link it to {{ provisionTarget?.name }}.</p>
          <UAlert v-if="provisionError" color="error" variant="subtle" :title="provisionError" />
          <UFormField label="Provider" required>
            <USelect v-model="provisionProvider" :items="providerOptions" placeholder="Select provider" class="w-full" />
          </UFormField>
          <UFormField label="Exact OIDC subject (sub)" required>
            <UInput v-model="provisionSubject" class="w-full" autocomplete="off" />
          </UFormField>
          <UCheckbox v-model="provisionConfirmed" label="I verified this subject belongs to the intended account" />
          <UButton type="submit" :disabled="!provisionProvider || !provisionSubject || !provisionConfirmed" :loading="transitioning">Provision identity</UButton>
        </form>
      </template>
    </UModal>

    <ConfirmModal
      v-model:open="showUnlinkConfirm"
      title="Remove authentication method"
      :description="`Unlink ${unlinkTarget?.provider_name ?? 'this identity'}? It will remain reserved and cannot automatically create another account.`"
      confirm-label="Unlink"
      confirm-color="error"
      :loading="unlinking"
      :error="unlinkError"
      @confirm="confirmUnlink"
    />
    <ConfirmModal v-model:open="showTransition" :title="`${transitionAction} identity`" :description="transitionDescription" :confirm-label="transitionAction" confirm-color="error" :loading="transitioning" :error="reservationError" @confirm="confirmTransition" />
    <ConfirmModal v-model:open="showRevokeSessions" title="Revoke sessions" description="Revoke all OpenLicensd sessions for this user? They will need to sign in again." confirm-label="Revoke sessions" confirm-color="error" :loading="transitioning" :error="reservationError" @confirm="confirmRevokeSessions" />
    <ReauthenticateModal v-model:open="showReauthentication" scope="identity.admin" @verified="continueAfterReauthentication" />

    <ConfirmModal
      v-model:open="showDeleteConfirm"
      title="Delete user"
      :description="deleteConfirmDescription"
      confirm-label="Delete"
      confirm-color="error"
      :loading="deleting"
      :error="deleteConfirmError"
      @confirm="confirmDelete"
    />

    <ConfirmModal
      v-model:open="showDisableConfirm"
      title="Disable user"
      :description="disableConfirmDescription"
      confirm-label="Disable"
      confirm-color="error"
      :loading="disabling"
      :error="disableConfirmError"
      @confirm="confirmDisable"
    />
  </UContainer>
</template>

<script setup lang="ts">
import type { DropdownMenuItem } from '@nuxt/ui'
import type { DetailItem, User, UserIdentity } from '~/types'
import { getCsrfToken } from '~/composables/useAuth'

definePageMeta({
  middleware: ['auth', 'admin']
})

const { listUsers, listUserIdentities, unlinkUserIdentity, deleteUser, disableUser, enableUser } = useApi()
const { user: currentUser, providers, fetchProviders } = useAuth()
const { success: toastSuccess } = useAppToast()

const {
  page,
  pageSize,
  search,
  items,
  total,
  totalPages,
  loading,
  error,
  sorting,
  refresh,
  setSearch,
  setPage
} = usePaginatedList<User>({
  fetcher: (params) => listUsers(params)
})

const userIdentities = ref<Record<string, UserIdentity[]>>({})
const relatedAccounts = ref<Record<string, { id: string; name: string }[]>>({})
const relatedAccountErrors = ref<Record<string, boolean>>({})
const identityLoadErrors = ref<Record<string, boolean>>({})
const showUnlinkConfirm = ref(false)
const unlinkTarget = ref<UserIdentity | null>(null)
const unlinkError = ref('')
const unlinking = ref(false)
type Reservation = { id: string; user_id: string | null; provider_id: string; issuer: string; subject: string; state: 'detached' | 'revoked' }
const reservations = ref<Reservation[]>([])
const reservationPage = ref(1)
const reservationTotal = ref(0)
const reservationError = ref('')
const showTransition = ref(false)
const showRevokeSessions = ref(false)
const transitionTarget = ref<{ id: string; subject: string } | null>(null)
const transitionAction = ref<'revoke' | 'restore' | 'release'>('revoke')
const transitioning = ref(false)
const showReauthentication = ref(false)
const showProvision = ref(false)
const provisionTarget = ref<User | null>(null)
const provisionProvider = ref('')
const provisionSubject = ref('')
const provisionConfirmed = ref(false)
const provisionError = ref('')
const providerOptions = computed(() => (providers.value?.oidc_providers ?? []).map(provider => ({ label: provider.name, value: provider.id })))
const { verified } = useReauthentication()
let pendingAdminAction: (() => Promise<void>) | null = null
const transitionDescription = computed(() => transitionAction.value === 'release'
  ? `Release ${transitionTarget.value?.subject ?? 'this identity'}? It may then be provisioned or assigned to another account. No roles or resources transfer.`
  : transitionAction.value === 'revoke'
    ? `Revoke ${transitionTarget.value?.subject ?? 'this identity'}? Its OpenLicensd sessions will be revoked; access at the identity provider is unchanged.`
    : `Restore ${transitionTarget.value?.subject ?? 'this identity'} to its original account?`)
const loadReservations = async () => {
  try {
    const result = await $fetch<{ items: Reservation[]; total: number }>('/api/v1/identities', { credentials: 'include', query: { page: reservationPage.value, page_size: 25 } })
    reservations.value = result.items
    reservationTotal.value = result.total
    reservationError.value = ''
  } catch (err) { reservationError.value = getApiErrorMessage(err, 'Could not load identity reservations.') }
}
const setReservationPage = (page: number) => { reservationPage.value = page; void loadReservations() }
onMounted(loadReservations)
const requireAdminReauthentication = async (action: () => Promise<void>) => {
  try {
    if (await verified('identity.admin')) { await action(); return }
    pendingAdminAction = action
    showReauthentication.value = true
  } catch (err) {
    const message = getApiErrorMessage(err, 'Could not check authentication.')
    if (showProvision.value) provisionError.value = message
    else reservationError.value = message
  }
}
const continueAfterReauthentication = async () => { const action = pendingAdminAction; pendingAdminAction = null; if (action) await action() }
const openProvision = async () => {
  provisionTarget.value = detailsUser.value
  provisionProvider.value = ''
  provisionSubject.value = ''
  provisionConfirmed.value = false
  provisionError.value = ''
  showProvision.value = true
  await fetchProviders()
}
const confirmProvision = async () => requireAdminReauthentication(performProvision)
const performProvision = async () => {
  if (!provisionTarget.value || !provisionConfirmed.value) return
  transitioning.value = true
  try {
    await $fetch(`/api/v1/users/${provisionTarget.value.id}/identities`, { method: 'POST', credentials: 'include', headers: { 'X-CSRF-Token': getCsrfToken() ?? '' }, body: { provider: provisionProvider.value, subject: provisionSubject.value, confirm: true } })
    userIdentities.value[provisionTarget.value.id] = (await listUserIdentities(provisionTarget.value.id)).identities
    showProvision.value = false
    await refresh()
    toastSuccess('Identity provisioned')
  } catch (err) { provisionError.value = getApiErrorMessage(err, 'Could not provision identity.') }
  finally { transitioning.value = false }
}
const openTransition = (identity: { id: string; subject: string }, action: 'revoke' | 'restore' | 'release') => {
  transitionTarget.value = identity
  transitionAction.value = action
  reservationError.value = ''
  showTransition.value = true
}
const confirmTransition = async () => requireAdminReauthentication(performTransition)
const performTransition = async () => {
  if (!transitionTarget.value) return
  transitioning.value = true
  try {
    await $fetch(`/api/v1/identities/${transitionTarget.value.id}/${transitionAction.value}`, { method: 'POST', credentials: 'include', headers: { 'X-CSRF-Token': getCsrfToken() ?? '' }, body: { confirm: true } })
    showTransition.value = false
    await loadReservations()
    if (detailsUser.value) userIdentities.value[detailsUser.value.id] = (await listUserIdentities(detailsUser.value.id)).identities
    await refresh()
    toastSuccess('Identity updated')
  } catch (err) { reservationError.value = getApiErrorMessage(err, 'Could not update identity.') }
  finally { transitioning.value = false }
}
const confirmRevokeSessions = async () => requireAdminReauthentication(performRevokeSessions)
const performRevokeSessions = async () => {
  if (!detailsUser.value) return
  transitioning.value = true
  try {
    await $fetch(`/api/v1/users/${detailsUser.value.id}/sessions/revoke`, { method: 'POST', credentials: 'include', headers: { 'X-CSRF-Token': getCsrfToken() ?? '' }, body: { confirm: true } })
    showRevokeSessions.value = false
    toastSuccess('Sessions revoked')
    if (detailsUser.value.id === currentUser.value?.id) await navigateTo('/login')
  } catch (err) { reservationError.value = getApiErrorMessage(err, 'Could not revoke sessions.') }
  finally { transitioning.value = false }
}
const authenticationMethods = (user: User) => {
  const current = items.value.find(item => item.id === user.id) ?? user
  const methods = current.authentication_methods ?? (current.has_password ? [{ type: 'local', provider_name: 'Local', available: true }] : [])
  return methods.length ? methods.map(method => `${method.provider_name}${method.available ? '' : ' (unavailable)'}`).join(', ') : 'No currently available method'
}
const openUnlink = (identity: UserIdentity) => { unlinkTarget.value = identity; unlinkError.value = ''; showUnlinkConfirm.value = true }
const confirmUnlink = async () => requireAdminReauthentication(performUnlink)
const performUnlink = async () => {
  if (!detailsUser.value || !unlinkTarget.value) return
  unlinking.value = true
  try {
    await unlinkUserIdentity(detailsUser.value.id, unlinkTarget.value.id)
    userIdentities.value[detailsUser.value.id] = (await listUserIdentities(detailsUser.value.id)).identities
    showUnlinkConfirm.value = false
    await loadReservations()
    await refresh()
  } catch (err) { unlinkError.value = getApiErrorMessage(err, 'Could not remove identity.') }
  finally { unlinking.value = false }
}

const showForm = ref(false)
const showDetails = ref(false)
const showReset = ref(false)
const editingUser = ref<User | null>(null)
const detailsUser = ref<User | null>(null)
const resetTarget = ref<User | null>(null)
const showDeleteConfirm = ref(false)
const showDisableConfirm = ref(false)
const deleteTarget = ref<User | null>(null)
const disableTarget = ref<User | null>(null)
const deleteConfirmError = ref('')
const disableConfirmError = ref('')
const actionId = ref<string | null>(null)
const deleting = ref(false)
const disabling = ref(false)

const columns = [
  { accessorKey: 'name', header: 'Name', enableSorting: true },
  { accessorKey: 'email', header: 'Email', enableSorting: true },
  { accessorKey: 'role', header: 'Role', enableSorting: true },
  { accessorKey: 'auth_provider', header: 'Authentication methods' },
  { accessorKey: 'status', header: 'Status' },
  { accessorKey: 'last_login_at', header: 'Last login', enableSorting: true },
  { id: 'actions', header: '' }
]

const formatDate = (value: string) => new Date(value).toLocaleString()

const detailsItems = computed((): DetailItem[] => {
  const user = detailsUser.value
  if (!user) {
    return []
  }
  return [
    { label: 'Name', value: user.name },
    { label: 'Email', value: user.email || '—' },
    { label: 'Role', value: user.role },
    { label: 'Status', value: user.disabled_at ? 'Disabled' : 'Active' },
    { label: 'Authentication methods', value: authenticationMethods(user) },
    { label: 'Last login', value: user.last_login_at ? formatDate(user.last_login_at) : '—' },
    { label: 'Created', value: formatDate(user.created_at) }
  ]
})

const deleteConfirmDescription = computed(() => {
  const name = deleteTarget.value?.name ?? 'this user'
  return `Are you sure you want to delete "${name}"? This cannot be undone.`
})

const disableConfirmDescription = computed(() => {
  const name = disableTarget.value?.name ?? 'this user'
  return `Are you sure you want to disable "${name}"? They will no longer be able to sign in.`
})

const openCreate = () => {
  editingUser.value = null
  showForm.value = true
}

const openEdit = (user: User) => {
  editingUser.value = user
  showForm.value = true
}

const openDetails = async (user: User) => {
  detailsUser.value = user
  showDetails.value = true
  try {
    userIdentities.value[user.id] = (await listUserIdentities(user.id)).identities
    identityLoadErrors.value[user.id] = false
  } catch {
    identityLoadErrors.value[user.id] = true
  }
  try {
    const result = await $fetch<{ accounts: { id: string; name: string }[] }>(`/api/v1/users/${user.id}/related-accounts`, { credentials: 'include' })
    relatedAccounts.value[user.id] = result.accounts
    relatedAccountErrors.value[user.id] = false
  } catch {
    relatedAccountErrors.value[user.id] = true
  }
}

const openDelete = (user: User) => {
  deleteTarget.value = user
  deleteConfirmError.value = ''
  showDeleteConfirm.value = true
}

const openDisable = (user: User) => {
  disableTarget.value = user
  disableConfirmError.value = ''
  showDisableConfirm.value = true
}

const openReset = (user: User) => {
  resetTarget.value = user
  showReset.value = true
}

const isSelf = (user: User) => currentUser.value?.id === user.id

const getActionItems = (user: User): DropdownMenuItem[][] => {
  const menuItems: DropdownMenuItem[] = [
    { label: 'View details', icon: 'i-lucide-info', onSelect: () => openDetails(user) },
    { label: 'Edit', icon: 'i-lucide-pencil', onSelect: () => openEdit(user) },
    { label: 'Reset password', icon: 'i-lucide-key-round', onSelect: () => openReset(user) }
  ]

  if (!isSelf(user)) {
    if (user.disabled_at) {
      menuItems.push({
        label: 'Enable',
        icon: 'i-lucide-user-check',
        onSelect: () => toggleDisabled(user)
      })
    } else {
      menuItems.push({
        label: 'Disable',
        icon: 'i-lucide-user-x',
        color: 'warning',
        onSelect: () => openDisable(user)
      })
    }
  }

  const destructive: DropdownMenuItem[] = []
  if (!isSelf(user)) {
    destructive.push({
      label: 'Delete',
      icon: 'i-lucide-trash-2',
      color: 'error',
      onSelect: () => openDelete(user)
    })
  }

  return destructive.length > 0 ? [menuItems, destructive] : [menuItems]
}

const toggleDisabled = async (user: User) => {
  actionId.value = user.id
  try {
    await enableUser(user.id)
    toastSuccess('User enabled')
    await refresh()
  } catch (err) {
    error.value = getApiErrorMessage(err, 'Failed to enable user')
  } finally {
    actionId.value = null
  }
}

const confirmDisable = async () => {
  if (!disableTarget.value) {
    return
  }

  actionId.value = disableTarget.value.id
  disabling.value = true
  try {
    await disableUser(disableTarget.value.id)
    showDisableConfirm.value = false
    disableTarget.value = null
    disableConfirmError.value = ''
    toastSuccess('User disabled')
    await refresh()
  } catch (err) {
    disableConfirmError.value = getApiErrorMessage(err, 'Failed to disable user')
  } finally {
    actionId.value = null
    disabling.value = false
  }
}

const confirmDelete = async () => {
  if (!deleteTarget.value) {
    return
  }
  actionId.value = deleteTarget.value.id
  deleting.value = true
  try {
    await deleteUser(deleteTarget.value.id)
    showDeleteConfirm.value = false
    deleteTarget.value = null
    deleteConfirmError.value = ''
    toastSuccess('User deleted')
    await refresh()
  } catch (err) {
    deleteConfirmError.value = getApiErrorMessage(err, 'Failed to delete user')
  } finally {
    actionId.value = null
    deleting.value = false
  }
}
</script>
