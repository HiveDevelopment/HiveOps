<script setup lang="ts">
import { computed, ref } from 'vue'
import { api, type User } from './api'
import Icon from './Icon.vue'
import AccountSecurity from './AccountSecurity.vue'

defineProps<{ user: User }>()
const emit = defineEmits<{ changed: []; updated: []; error: [error: unknown] }>()
const current = ref('')
const password = ref('')
const confirmation = ref('')
const error = ref('')
const busy = ref(false)
async function save() {
  error.value = ''
  const length = new TextEncoder().encode(password.value).length
  if (length < 12 || length > 72) { error.value = 'Use between 12 and 72 bytes for your new password.'; return }
  if (password.value !== confirmation.value) { error.value = 'The new passwords do not match.'; return }
  busy.value = true
  try {
    await api('/account/password', { method: 'POST', body: JSON.stringify({ current_password: current.value, new_password: password.value }) })
    current.value = ''; password.value = ''; confirmation.value = ''
    emit('changed')
  } catch (e) { emit('error', e) }
  finally { current.value = ''; busy.value = false }
}
const code = ref<{ command: string; code: string; expires_at: number }>()
const codeError = ref('')
const codeText = computed(() => code.value ? `${code.value.command} ${code.value.code}` : '')
async function createCode() {
  codeError.value = ''; code.value = undefined
  try { code.value = await api('/account/game-code', { method: 'POST' }) }
  catch (e) { codeError.value = e instanceof Error ? e.message : 'Could not create a code.' }
}
</script>

<template>
  <div class="page-heading hero"><span class="hero-icon"><Icon name="shield" :size="24" /></span><div><h1>My account</h1><p class="muted">Password and sign-in security for {{ user.username }}.</p></div></div>
  <form class="panel server-form" @submit.prevent="save">
    <h2>Change password</h2>
    <p class="muted">Updating your password signs this account out everywhere. You will need to sign in again.</p>
    <p v-if="error" class="alert error" role="alert">{{ error }}</p>
    <input type="text" class="sr-only" :value="user.username" autocomplete="username" readonly tabindex="-1" aria-label="Username" />
    <fieldset :disabled="busy" class="password-fields">
      <label>Current password<input v-model="current" type="password" autocomplete="current-password" required maxlength="72" /></label>
      <label>New password<input v-model="password" type="password" autocomplete="new-password" required maxlength="72" aria-describedby="password-policy" /></label>
      <label>Confirm new password<input v-model="confirmation" type="password" autocomplete="new-password" required maxlength="72" /></label>
    </fieldset>
    <p class="muted" id="password-policy">Use 12–72 bytes. Characters such as emoji may use more than one byte.</p>
    <div class="form-actions"><button class="primary" :disabled="busy">{{ busy ? 'Updating…' : 'Update password and sign out' }}</button></div>
  </form>
  <AccountSecurity @error="emit('error', $event)" @updated="emit('updated')" />
  <section v-if="!user.must_enroll" class="panel game-code">
    <h2>Log in to game chat</h2>
    <p class="muted">Some communities ask staff to log in before using commands in game. Create a code, then type it in game chat. It works once, only for the player linked to this account.</p>
    <p v-if="codeError" class="alert error" role="alert">{{ codeError }}</p>
    <p v-if="code" class="alert" role="status">Type <strong class="mono">{{ codeText }}</strong> in game chat before {{ new Date(code.expires_at).toLocaleTimeString() }}.</p>
    <button @click="createCode">Create a code</button>
  </section>
</template>

<style scoped>
.password-fields { border: 0; padding: 0; margin: 24px 0; display: grid; gap: 18px; max-width: 480px; min-width: 0; }
.game-code { margin-top: 20px; }
</style>
