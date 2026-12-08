export type ReauthenticationScope = 'identity.link' | 'identity.unlink' | 'identity.admin'

export const useReauthentication = () => {
  const verified = async (scope: ReauthenticationScope) => {
    const result = await $fetch<{ verified: boolean }>('/api/v1/auth/reauthenticate', { credentials: 'include', query: { scope } })
    return result.verified
  }
  return { verified }
}
