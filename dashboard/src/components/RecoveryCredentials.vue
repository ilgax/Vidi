<template>
  <section class="surface space-y-4">
    <h2 class="font-semibold">{{ c.title }}</h2>
    <p v-if="error" role="alert" class="text-rose-700 dark:text-rose-300">{{ error }}</p>
    <p v-if="notice && user.recovery_session" role="status">{{ c.passwordReset }}</p>
    <p v-if="user.recovery_session" class="rounded border border-amber-400 p-3">{{ c.recoveryHelp }}</p>
    <form class="grid gap-3 max-w-md" @submit.prevent="changePassword">
      <label v-if="!user.recovery_session">{{ c.current }}<input v-model="current" type="password" autocomplete="current-password" class="input block w-full mt-1" required maxlength="256" /></label>
      <label>{{ c.password }}<input v-model="password" type="password" autocomplete="new-password" class="input block w-full mt-1" minlength="14" maxlength="256" required /></label>
      <label>{{ c.repeat }}<input v-model="repeat" type="password" autocomplete="new-password" class="input block w-full mt-1" minlength="14" maxlength="256" required /></label>
      <p class="text-sm text-slate-500">{{ c.passwordHelp }}</p>
      <button class="btn-primary justify-self-start" :disabled="busy || (!elevated && !user.recovery_session)">{{ c.change }}</button>
    </form>
    <div class="border-t border-slate-200 dark:border-slate-800 pt-4 space-y-3">
      <h3 class="font-semibold">{{ c.codes }}</h3>
      <p class="text-sm">{{ user.recovery_codes?.ready ? `${user.recovery_codes.remaining} ${c.remaining}` : c.none }}</p>
      <p class="text-sm text-slate-500">{{ c.codesHelp }}</p>
      <button class="btn-secondary" :disabled="busy || !elevated" @click="generate">{{ c.generate }}</button>
      <div v-if="draft" class="space-y-3 rounded border border-amber-400 p-3">
        <p class="text-sm">{{ c.saveHelp }}</p>
        <ol class="grid gap-2"><li v-for="code in draft.codes" :key="code" class="font-mono text-xs break-all" data-testid="recovery-code">{{ code }}</li></ol>
        <button class="btn-secondary" @click="download">{{ c.download }}</button>
        <form class="space-y-3" @submit.prevent="activate">
          <label class="block">{{ c.test }}<input v-model="code" class="input block w-full mt-1" autocomplete="off" spellcheck="false" required maxlength="100" /></label>
          <p class="text-sm text-slate-500">{{ c.testHelp }}</p>
          <button class="btn-primary" :disabled="busy || !elevated">{{ c.activate }}</button>
        </form>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import {computed, ref} from 'vue'
import {useI18n} from 'vue-i18n'
import {operationsApi as api, operationsError, type OperationsUser} from '../operations'
const props = defineProps<{user: OperationsUser; elevated: boolean}>()
const emit = defineEmits<{changed: []; signedOut: []}>()
const {locale} = useI18n()
const current = ref(''), password = ref(''), repeat = ref(''), code = ref(''), error = ref(''), busy = ref(false), notice = ref(false)
const draft = ref<{batch: string; codes: string[]} | null>(null)
const en = {
  title: 'Recovery credentials', current: 'Current password', password: 'New password', repeat: 'Repeat new password', change: 'Change password', passwordHelp: 'Use at least 14 characters. Changing the password signs out existing Operations sessions.',
  recoveryHelp: 'You signed in with an offline code. This session lasts 10 minutes and cannot change the host. Reset your password if needed, then add a new passkey. Revoke any lost passkeys afterward.',
  codes: 'Offline recovery codes', remaining: 'unused recovery codes available.', none: 'No tested recovery codes. Save and test a set before enabling host changes.', codesHelp: 'Each code can recover this Operations account once without the password or a passkey. Keep them securely offline, separate from the server and your passkeys.',
  generate: 'Generate replacement codes', saveHelp: 'Save these codes now. They are shown only once. Your previous codes remain usable until this new set is tested and activated.', download: 'Download recovery codes', test: 'Enter one saved code to test', testHelp: 'Testing consumes that code and activates the remaining seven. All previous codes stop working.', activate: 'Test and activate codes', mismatch: 'The new passwords do not match.', failed: 'The request failed. Check your session and try again.', passwordReset: 'Password changed. Add your replacement passkey to finish recovery.',
}
const tr: typeof en = {
  title: 'Kurtarma kimlik bilgileri', current: 'Geçerli parola', password: 'Yeni parola', repeat: 'Yeni parolayı tekrarla', change: 'Parolayı değiştir', passwordHelp: 'En az 14 karakter kullanın. Parola değişikliği mevcut Operasyon oturumlarını kapatır.',
  recoveryHelp: 'Çevrimdışı kodla giriş yaptınız. Bu oturum 10 dakika sürer ve sunucuda değişiklik yapamaz. Gerekirse parolayı sıfırlayın, ardından yeni bir geçiş anahtarı ekleyin. Sonra kayıp anahtarları iptal edin.',
  codes: 'Çevrimdışı kurtarma kodları', remaining: 'kullanılmamış kurtarma kodu var.', none: 'Test edilmiş kurtarma kodu yok. Sunucu değişikliklerini açmadan önce kodları kaydedin ve test edin.', codesHelp: 'Her kod, parola veya geçiş anahtarı olmadan Operasyon hesabını bir kez kurtarabilir. Kodları sunucudan ve geçiş anahtarlarından ayrı, güvenli ve çevrimdışı saklayın.',
  generate: 'Yeni kodlar oluştur', saveHelp: 'Kodları şimdi kaydedin. Yalnızca bir kez gösterilirler. Yeni kodlar test edilip etkinleştirilene kadar önceki kodlar geçerlidir.', download: 'Kurtarma kodlarını indir', test: 'Test için kaydettiğiniz bir kodu girin', testHelp: 'Test girilen kodu tüketir ve kalan yedi kodu etkinleştirir. Önceki kodlar geçersiz olur.', activate: 'Kodları test et ve etkinleştir', mismatch: 'Yeni parolalar eşleşmiyor.', failed: 'İstek başarısız oldu. Oturumu kontrol edip tekrar deneyin.', passwordReset: 'Parola değiştirildi. Kurtarmayı tamamlamak için yeni geçiş anahtarınızı ekleyin.',
}
const c = computed(() => locale.value === 'tr' ? tr : en)
async function run(action: () => Promise<void>) { busy.value = true; error.value = ''; try { await action() } catch (e) { error.value = operationsError(e, c.value.failed) } finally { busy.value = false } }
async function changePassword() {
  if (password.value !== repeat.value) { error.value = c.value.mismatch; return }
  await run(async () => {
    if (props.user.recovery_session) {
      await api.post('/recovery/password', {password: password.value}); notice.value = true; emit('changed')
    } else { await api.post('/password', {current: current.value, password: password.value}); emit('signedOut') }
    current.value = ''; password.value = ''; repeat.value = ''
  })
}
async function generate() { await run(async () => { draft.value = (await api.post('/recovery-codes')).data; code.value = '' }) }
async function activate() {
  if (!draft.value) return
  await run(async () => { await api.post('/recovery-codes/activate', {batch: draft.value!.batch, code: code.value}); draft.value = null; code.value = ''; emit('changed') })
}
function download() {
  if (!draft.value) return
  const file = new Blob([`Vidi Operations\n${location.origin}\n${props.user.name}\n\n${draft.value.codes.join('\n')}\n`], {type: 'text/plain'})
  const url = URL.createObjectURL(file), link = document.createElement('a')
  link.href = url; link.download = 'vidi-operations-recovery-codes.txt'; link.click()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}
</script>
