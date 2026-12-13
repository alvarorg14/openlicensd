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
        Identity changes require fresh authentication. Unlinking reserves the identity and prevents automatic creation of another account.
      </p>
      <div class="space-y-4">
        <div class="flex items-center justify-between gap-4">
          <span>Local password</span>
          <UBadge color="neutral" variant="subtle">{{ user?.has_password && providers?.local ? 'Enabled' : 'Unavailable' }}</UBadge>
        </div>
        <p class="text-sm text-muted">Account email: {{ user?.email || 'Not configured' }}</p>
        <div v-for="identity in identities" :key="identity.id" class="border-t border-default pt-4 space-y-2">
          <div class="flex items-center justify-between gap-4">
            <div>
              <span class="font-medium">{{ identity.provider_name }}</span>
              <UBadge class="ml-2" color="neutral" variant="subtle">{{ identity.state !== 'active' ? identity.state : (identity.available ? 'Linked' : 'Provider unavailable') }}</UBadge>
            </div>
            <UButton v-if="identity.state === 'active'" color="error" variant="outline" size="sm" :loading="busy === identity.id" @click="unlink(identity)">Unlink</UButton>
          </div>
          <dl class="text-xs text-muted space-y-1 break-all">
            <div>Provider email: {{ identity.email || 'Not provided' }} <span v-if="identity.email">({{ identity.email_verified === true ? 'verified' : identity.email_verified === false ? 'unverified' : 'verification not provided' }})</span></div>
            <div v-if="identity.preferred_username">Preferred username: {{ identity.preferred_username }}</div>
            <div v-if="identity.last_login_at">Last sign-in: {{ identity.last_login_at }}</div>
          </dl>
          <details class="text-xs text-muted space-y-1 break-all"><summary>Identity details</summary>
            <div>Issuer: {{ identity.issuer }}</div>
            <div>Subject: {{ identity.subject }}</div>
            <div v-if="identity.tenant_id">Tenant: {{ identity.tenant_id }}</div>
            <div v-if="identity.object_id">Object ID: {{ identity.object_id }}</div>
            <div>Linked: {{ identity.created_at }}</div>
          </details>
        </div>
        <div v-for="provider in unlinkedProviders" :key="provider.id" class="flex items-center justify-between gap-4 border-t border-default pt-4">
          <span>{{ provider.name }}</span>
          <UButton color="neutral" variant="outline" size="sm" :loading="busy === provider.id" @click="link(provider.id)">Link</UButton>
        </div>
      </div>
    </UCard>
    <UCard v-if="pendingLink">
      <template #header><h3 class="font-medium">Review identity link</h3></template>
      <p class="text-sm text-toned">Link {{ pendingLink.info.provider_name }} to your existing account? Your role and resources will not change.</p>
      <dl class="mt-3 space-y-1 text-sm break-all">
        <div>Name: {{ pendingLink.info.name || 'Unavailable' }}</div>
        <div>Provider email: {{ pendingLink.info.email || 'Unavailable' }} <span v-if="pendingLink.info.email">({{ pendingLink.info.email_verified === true ? 'verified by provider' : 'unverified provider information' }})</span></div>
        <div v-if="pendingLink.info.tenant_id">Tenant: {{ pendingLink.info.tenant_id }}</div>
      </dl>
      <div class="flex gap-2 mt-4">
        <UButton color="neutral" variant="outline" :loading="!!busy" @click="cancelLink">Cancel</UButton>
        <UButton :loading="!!busy" @click="confirmLink">Confirm linking</UButton>
      </div>
    </UCard>
    <ConfirmModal
      v-model:open="showRemove"
      title="Remove authentication method"
      :description="`Unlink ${removeTarget?.provider_name ?? 'this identity'}? The identity will remain reserved and cannot automatically create another account.`"
      confirm-label="Unlink"
      confirm-color="error"
      :loading="!!busy"
      :error="error"
      @confirm="confirmUnlink"
    />
    <ReauthenticateModal v-model:open="showReauthentication" :scope="reauthenticationScope" @verified="continueAfterReauthentication" />
  </UContainer>
</template>

<script setup lang="ts">
import type { UserIdentity } from '~/types'
import type { ReauthenticationScope } from '~/composables/useReauthentication'
import { getCsrfToken } from '~/composables/useAuth'

definePageMeta({ middleware: ['auth'] })
const { user, providers, fetchProviders } = useAuth()
const identities = ref<UserIdentity[]>([])
const error = ref('')
const success = ref('')
const busy = ref('')
const showRemove = ref(false)
const showReauthentication = ref(false)
const reauthenticationScope = ref<ReauthenticationScope>('identity.link')
let pendingAction: (() => Promise<void>) | null = null
const { verified } = useReauthentication()
type LinkPreview = { provider_name: string; provider_type: string; name: string; email: string | null; email_verified: boolean | null; tenant_id: string | null }
const pendingLink = ref<{ state: string; provider: string; info: LinkPreview } | null>(null)
const removeTarget = ref<UserIdentity | null>(null)
const unlinkedProviders = computed(() => (providers.value?.oidc_providers ?? []).filter(provider => !identities.value.some(identity => identity.provider_id === provider.id && (identity.state === 'revoked' || identity.available))))

const headers = () => ({ 'X-CSRF-Token': getCsrfToken() ?? '' })
const refresh = async () => {
  const result = await $fetch<{ identities: UserIdentity[] }>('/api/v1/auth/identities', { credentials: 'include' })
  identities.value = result.identities
}
const requireReauthentication = async (scope: ReauthenticationScope, action: () => Promise<void>) => {
  error.value = ''
  try {
    if (await verified(scope)) { await action(); return }
    reauthenticationScope.value = scope
    pendingAction = action
    showReauthentication.value = true
  } catch (err) { error.value = getApiErrorMessage(err, 'Could not check authentication.') }
}
const continueAfterReauthentication = async () => {
  const action = pendingAction
  pendingAction = null
  if (action) await action()
}
const link = async (id: string) => requireReauthentication('identity.link', () => startLink(id))
const startLink = async (id: string) => {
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
const confirmUnlink = async () => requireReauthentication('identity.unlink', performUnlink)
const performUnlink = async () => {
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
const confirmLink = async () => {
  if (!pendingLink.value) return
  busy.value = 'link'
  try {
    await $fetch('/api/v1/auth/identities/confirm', { method: 'POST', credentials: 'include', headers: headers(), body: { state: pendingLink.value.state, provider: pendingLink.value.provider } })
    pendingLink.value = null
    success.value = 'Authentication method linked.'
    await refresh()
  } catch (err) { error.value = getApiErrorMessage(err, 'Could not confirm the authentication method.') }
  finally { busy.value = '' }
}
const cancelLink = async () => {
  if (!pendingLink.value) return
  busy.value = 'link'
  try {
    await $fetch('/api/v1/auth/identities/cancel', { method: 'POST', credentials: 'include', headers: headers(), body: { state: pendingLink.value.state, provider: pendingLink.value.provider } })
    pendingLink.value = null
  } catch (err) { error.value = getApiErrorMessage(err, 'Could not cancel the authentication method.') }
  finally { busy.value = '' }
}
onMounted(async () => {
  await fetchProviders()
  const fragment = new URLSearchParams(window.location.hash.slice(1))
  const state = fragment.get('oidc_link')
  const provider = fragment.get('provider')
  if (state && provider) {
    window.history.replaceState(null, '', window.location.pathname)
    try {
      const info = await $fetch<LinkPreview>('/api/v1/auth/identities/preview', { method: 'POST', credentials: 'include', headers: headers(), body: { state, provider } })
      pendingLink.value = { state, provider, info }
    } catch (err) { error.value = getApiErrorMessage(err, 'Could not inspect the authentication method.') }
  } else if (new URLSearchParams(window.location.search).get('error') === 'link_failed') {
    error.value = 'Linking failed. Please sign in again and retry.'
  } else if (new URLSearchParams(window.location.search).get('error') === 'reauth_failed') {
    error.value = 'The provider could not confirm fresh authentication. Try another method.'
  } else if (new URLSearchParams(window.location.search).get('reauth') === 'success') {
    success.value = 'Identity verified. Select the action again to continue.'
  }
  try { await refresh() } catch (err) { error.value = getApiErrorMessage(err, 'Could not load authentication methods.') }
})
</script>
