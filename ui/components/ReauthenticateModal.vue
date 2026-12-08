<template>
  <UModal v-model:open="open" title="Verify your identity">
    <template #body>
      <div class="space-y-4">
        <p class="text-sm text-toned">Verify your identity to continue. This verification is valid for one action for five minutes.</p>
        <UAlert v-if="error" color="error" variant="subtle" :title="error" />
        <form v-if="user?.has_password && providers?.local" class="space-y-3" @submit.prevent="verifyPassword">
          <UFormField label="Current password">
            <UInput v-model="password" type="password" autocomplete="current-password" class="w-full" />
          </UFormField>
          <UButton type="submit" :loading="busy">Verify password</UButton>
        </form>
        <div v-if="oidcIdentities.length" class="space-y-2">
          <p class="text-sm text-muted">Or reauthenticate with a linked provider:</p>
          <div v-for="identity in oidcIdentities" :key="identity.id">
            <UButton color="neutral" variant="outline" :loading="busy" @click="verifyOIDC(identity.provider_id)">
              Continue with {{ identity.provider_name }}
            </UButton>
          </div>
          <p class="text-xs text-muted">The provider must confirm a recent authentication; account selection alone is insufficient.</p>
        </div>
        <p v-if="!(user?.has_password && providers?.local) && !oidcIdentities.length" class="text-sm text-muted">No usable reauthentication method is available. Contact an administrator.</p>
      </div>
    </template>
  </UModal>
</template>

<script setup lang="ts">
import type { UserIdentity } from '~/types'
import { getCsrfToken } from '~/composables/useAuth'

const props = defineProps<{ scope: 'identity.link' | 'identity.unlink' | 'identity.admin' }>()
const open = defineModel<boolean>('open', { required: true })
const emit = defineEmits<{ verified: [] }>()
const { user, providers, fetchProviders } = useAuth()
const password = ref('')
const error = ref('')
const busy = ref(false)
const identities = ref<UserIdentity[]>([])
const oidcIdentities = computed(() => identities.value.filter(identity => identity.state === 'active' && identity.available))
const headers = () => ({ 'X-CSRF-Token': getCsrfToken() ?? '' })

watch(open, async (value) => {
  password.value = ''
  error.value = ''
  if (!value) return
  await fetchProviders()
  try {
    const result = await $fetch<{ identities: UserIdentity[] }>('/api/v1/auth/identities', { credentials: 'include' })
    identities.value = result.identities
  } catch (err) { error.value = getApiErrorMessage(err, 'Could not load authentication methods.') }
})

const verifyPassword = async () => {
  busy.value = true
  error.value = ''
  try {
    await $fetch('/api/v1/auth/reauthenticate', { method: 'POST', credentials: 'include', headers: headers(), body: { password: password.value, scope: props.scope } })
    password.value = ''
    open.value = false
    emit('verified')
  } catch (err) { error.value = getApiErrorMessage(err, 'Could not verify your password.') }
  finally { busy.value = false }
}
const verifyOIDC = async (provider: string) => {
  busy.value = true
  error.value = ''
  try {
    const result = await $fetch<{ authorization_url: string }>(`/api/v1/auth/reauthenticate/${encodeURIComponent(provider)}`, { method: 'POST', credentials: 'include', headers: headers(), body: { scope: props.scope, return_to: window.location.pathname } })
    window.location.href = result.authorization_url
  } catch (err) { error.value = getApiErrorMessage(err, 'Could not start provider reauthentication.'); busy.value = false }
}
</script>
