<template>
  <UContainer class="py-6 space-y-6">
    <div>
      <h2 class="text-2xl font-medium tracking-brand text-highlighted">Account security</h2>
      <p class="text-sm text-muted mt-1">Manage your authentication methods.</p>
    </div>
    <UAlert v-if="error" color="error" variant="subtle" :title="error" />
    <UAlert v-if="success" color="success" variant="subtle" :title="success" />
    <UCard>
      <template #header>
        <h3 class="font-medium">Authentication methods</h3>
      </template>
      <p class="text-sm text-muted mb-4">
        To link or remove a provider, sign in again first. Removing an identity does not prevent the provider from creating a new account later.
      </p>
      <div class="space-y-4">
        <div class="flex items-center justify-between gap-4">
          <span>Local password</span>
          <UBadge color="neutral" variant="subtle">{{ user?.has_password && providers?.local ? 'Enabled' : 'Unavailable' }}</UBadge>
        </div>
        <div v-for="identity in identities" :key="identity.id" class="border-t border-default pt-4 space-y-2">
          <div class="flex items-center justify-between gap-4">
            <div>
              <span class="font-medium">{{ identity.provider_name }}</span>
              <UBadge class="ml-2" color="neutral" variant="subtle">{{ identity.available ? 'Linked' : 'Provider unavailable' }}</UBadge>
            </div>
            <UButton color="error" variant="outline" size="sm" :loading="busy === identity.id" @click="unlink(identity)">Remove</UButton>
          </div>
          <dl class="text-xs text-muted space-y-1 break-all">
            <div>Issuer: {{ identity.issuer }}</div>
            <div>Subject: {{ identity.subject }}</div>
            <div v-if="identity.tenant_id">Tenant: {{ identity.tenant_id }}</div>
            <div v-if="identity.object_id">Object ID: {{ identity.object_id }}</div>
            <div>Linked: {{ identity.created_at }}</div>
            <div v-if="identity.last_login_at">Last sign-in: {{ identity.last_login_at }}</div>
          </dl>
        </div>
        <div v-for="provider in unlinkedProviders" :key="provider.id" class="flex items-center justify-between gap-4 border-t border-default pt-4">
          <span>{{ provider.name }}</span>
          <UButton color="neutral" variant="outline" size="sm" :loading="busy === provider.id" @click="link(provider.id)">Link</UButton>
        </div>
      </div>
    </UCard>
    <ConfirmModal
      v-model:open="showRemove"
      title="Remove authentication method"
      :description="`Remove ${removeTarget?.provider_name ?? 'this identity'}? The provider may still create a new account if automatic provisioning is enabled.`"
      confirm-label="Remove"
      confirm-color="error"
      :loading="!!busy"
      :error="error"
      @confirm="confirmUnlink"
    />
  </UContainer>
</template>

<script setup lang="ts">
import type { UserIdentity } from '~/types'
import { getCsrfToken } from '~/composables/useAuth'

definePageMeta({ middleware: ['auth'] })
const { user, providers, fetchProviders } = useAuth()
const identities = ref<UserIdentity[]>([])
const error = ref('')
const success = ref('')
const busy = ref('')
const showRemove = ref(false)
const removeTarget = ref<UserIdentity | null>(null)
const unlinkedProviders = computed(() => (providers.value?.oidc_providers ?? []).filter(provider => !identities.value.some(identity => identity.available && identity.provider_id === provider.id)))

const headers = () => ({ 'X-CSRF-Token': getCsrfToken() ?? '' })
const refresh = async () => {
  const result = await $fetch<{ identities: UserIdentity[] }>('/api/v1/auth/identities', { credentials: 'include' })
  identities.value = result.identities
}
const link = async (id: string) => {
  error.value = ''
  busy.value = id
  try {
    const result = await $fetch<{ authorization_url: string }>(`/api/v1/auth/identities/${encodeURIComponent(id)}/link`, { method: 'POST', credentials: 'include', headers: headers() })
    window.location.href = result.authorization_url
  } catch (err) {
    error.value = getApiErrorMessage(err, 'Could not start linking. Sign in again and retry.')
    busy.value = ''
  }
}
const unlink = (identity: UserIdentity) => { removeTarget.value = identity; showRemove.value = true; error.value = '' }
const confirmUnlink = async () => {
  if (!removeTarget.value) return
  busy.value = removeTarget.value.id
  try {
    await $fetch(`/api/v1/auth/identities/${removeTarget.value.id}`, { method: 'DELETE', credentials: 'include', headers: headers() })
    showRemove.value = false
    success.value = 'Authentication method removed.'
    await refresh()
  } catch (err) {
    error.value = getApiErrorMessage(err, 'Could not remove the authentication method.')
  } finally { busy.value = '' }
}
onMounted(async () => {
  await fetchProviders()
  const fragment = new URLSearchParams(window.location.hash.slice(1))
  const state = fragment.get('oidc_link')
  const provider = fragment.get('provider')
  if (state && provider) {
    window.history.replaceState(null, '', window.location.pathname)
    try {
      await $fetch('/api/v1/auth/identities/confirm', { method: 'POST', credentials: 'include', headers: headers(), body: { state, provider } })
      success.value = 'Authentication method linked.'
    } catch (err) { error.value = getApiErrorMessage(err, 'Could not confirm the authentication method.') }
  } else if (new URLSearchParams(window.location.search).get('error') === 'link_failed') {
    error.value = 'Linking failed. Please sign in again and retry.'
  }
  try { await refresh() } catch (err) { error.value = getApiErrorMessage(err, 'Could not load authentication methods.') }
})
</script>
