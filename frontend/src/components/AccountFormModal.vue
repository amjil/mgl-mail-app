<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, reactive, ref, watch } from 'vue';
import type { MailAccount, ProbeResult, ProviderPreset, TLSMode } from '@/api/accounts';
import { ApiError } from '@/api/client';
import { t } from '@/i18n';
import { attachFieldIme } from '@/ime';
import { useAccountsStore } from '@/stores/accounts';
import { useUiStore } from '@/stores/ui';

const props = defineProps<{
  open: boolean;
  editing: MailAccount | null;
}>();

const emit = defineEmits<{
  close: [];
  saved: [account: MailAccount];
}>();

const accountsStore = useAccountsStore();
const ui = useUiStore();

const nameInputRef = ref<HTMLInputElement | null>(null);
const passwordInputRef = ref<HTMLInputElement | null>(null);
const showPassword = ref(false);
let nameImeHandle: { destroy: () => void } | null = null;

const showAdvanced = ref(false);
const saving = ref(false);
const oauthBusy = ref(false);
const errorText = ref('');
const probeResult = ref<ProbeResult | null>(null);

const form = reactive({
  provider: '163',
  account_name: '',
  email_address: '',
  username: '',
  password: '',
  imap_host: '',
  imap_port: 993,
  imap_tls_mode: 'ssl' as TLSMode,
  smtp_host: '',
  smtp_port: 465,
  smtp_tls_mode: 'ssl' as TLSMode,
  auto_saves_sent: false,
  require_imap_id: false,
  skip_probe: false,
  status: 'active' as 'active' | 'disabled',
});

const isEdit = computed(() => Boolean(props.editing));
const currentPreset = computed<ProviderPreset | null>(
  () => accountsStore.providers.find((p) => p.id === form.provider) ?? null,
);
const supportsOAuth = computed(() => form.provider === 'gmail' || form.provider === 'outlook');
const supportsPassword = computed(() => {
  if (isEdit.value) return props.editing?.auth_type === 'password';
  if (!currentPreset.value) return true;
  return currentPreset.value.auth_types.includes('password');
});

function applyPreset(presetId: string): void {
  form.provider = presetId;
  const preset = accountsStore.providers.find((p) => p.id === presetId);
  if (!preset) return;
  form.imap_host = preset.imap_host;
  form.imap_port = preset.imap_port;
  form.imap_tls_mode = preset.imap_tls_mode;
  form.smtp_host = preset.smtp_host;
  form.smtp_port = preset.smtp_port;
  form.smtp_tls_mode = preset.smtp_tls_mode;
  form.auto_saves_sent = preset.auto_saves_sent;
  form.require_imap_id = preset.require_imap_id;
  if (presetId === 'custom') showAdvanced.value = true;
}

function resetForm(): void {
  showPassword.value = false;
  errorText.value = '';
  probeResult.value = null;
  saving.value = false;
  oauthBusy.value = false;

  if (props.editing) {
    const a = props.editing;
    form.provider = a.provider || 'custom';
    form.account_name = a.account_name;
    form.email_address = a.email_address;
    form.username = a.username;
    form.password = '';
    form.imap_host = a.imap_host;
    form.imap_port = a.imap_port;
    form.imap_tls_mode = a.imap_tls_mode;
    form.smtp_host = a.smtp_host;
    form.smtp_port = a.smtp_port;
    form.smtp_tls_mode = a.smtp_tls_mode;
    form.auto_saves_sent = a.auto_saves_sent;
    form.require_imap_id = a.require_imap_id;
    form.skip_probe = false;
    form.status = a.status === 'disabled' ? 'disabled' : 'active';
    showAdvanced.value = a.provider === 'custom';
    return;
  }

  form.account_name = '';
  form.email_address = '';
  form.username = '';
  form.password = '';
  form.skip_probe = false;
  form.status = 'active';
  showAdvanced.value = false;
  const defaultId = accountsStore.providers.some((p) => p.id === '163')
    ? '163'
    : (accountsStore.providers[0]?.id ?? 'custom');
  applyPreset(defaultId);
}

function detachIme(): void {
  nameImeHandle?.destroy();
  nameImeHandle = null;
}

watch(
  () => [props.open, props.editing] as const,
  async ([isOpen]) => {
    detachIme();
    if (!isOpen) return;
    if (!accountsStore.providers.length) {
      try {
        await accountsStore.loadProviders();
      } catch {
        /* allow manual custom server entry */
      }
    }
    resetForm();
    await nextTick();
    if (nameInputRef.value) {
      nameImeHandle = attachFieldIme(nameInputRef.value);
    }
  },
);

onBeforeUnmount(detachIme);

async function pastePassword(): Promise<void> {
  try {
    if (!navigator.clipboard?.readText) {
      throw new Error('no clipboard api');
    }
    const text = (await navigator.clipboard.readText()).trim();
    if (!text) {
      ui.pushToast(t('pasteEmpty'));
      return;
    }
    form.password = text;
  } catch {
    // If clipboard access is blocked, reveal the password and focus the field for manual paste.
    showPassword.value = true;
    await nextTick();
    passwordInputRef.value?.focus();
    ui.pushToast(t('pasteFailed'), 'error');
  }
}

async function handleOAuthStart(): Promise<void> {
  if (form.provider !== 'gmail' && form.provider !== 'outlook') return;
  errorText.value = '';
  oauthBusy.value = true;
  try {
    const authUrl = await accountsStore.startOAuth(form.provider, {
      accountName: form.account_name.trim(),
      accountId: props.editing?.id,
    });
    location.assign(authUrl);
  } catch (err) {
    if (err instanceof ApiError && err.code === 'oauth_not_configured') {
      errorText.value = t('oauthNotConfigured');
    } else {
      errorText.value = err instanceof Error ? err.message : t('oauthBindFailed');
    }
    oauthBusy.value = false;
  }
}

async function handleSubmit(): Promise<void> {
  errorText.value = '';
  probeResult.value = null;
  saving.value = true;
  try {
    if (props.editing) {
      const updated = await accountsStore.updateAccount(props.editing.id, {
        account_name: form.account_name.trim(),
        email_address: form.email_address.trim(),
        provider: form.provider,
        imap_host: form.imap_host.trim(),
        imap_port: Number(form.imap_port),
        imap_tls_mode: form.imap_tls_mode,
        smtp_host: form.smtp_host.trim(),
        smtp_port: Number(form.smtp_port),
        smtp_tls_mode: form.smtp_tls_mode,
        username: form.username.trim() || form.email_address.trim(),
        password: form.password || undefined,
        auto_saves_sent: form.auto_saves_sent,
        require_imap_id: form.require_imap_id,
        status: form.status,
      });
      ui.pushToast(t('accountUpdated'));
      emit('saved', updated);
      emit('close');
      return;
    }

    const { account } = await accountsStore.createPasswordAccount({
      account_name: form.account_name.trim() || form.email_address.trim(),
      email_address: form.email_address.trim(),
      provider: form.provider,
      imap_host: form.imap_host.trim(),
      imap_port: Number(form.imap_port),
      imap_tls_mode: form.imap_tls_mode,
      smtp_host: form.smtp_host.trim(),
      smtp_port: Number(form.smtp_port),
      smtp_tls_mode: form.smtp_tls_mode,
      username: form.username.trim() || form.email_address.trim(),
      password: form.password,
      auto_saves_sent: form.auto_saves_sent,
      require_imap_id: form.require_imap_id,
      skip_probe: form.skip_probe,
    });
    ui.pushToast(t('accountCreated'));
    emit('saved', account);
    emit('close');
  } catch (err) {
    if (err instanceof ApiError && err.body && typeof err.body === 'object') {
      const body = err.body as { probe?: ProbeResult };
      if (body.probe) probeResult.value = body.probe;
    }
    errorText.value = err instanceof Error ? err.message : t('probeFailed');
  } finally {
    saving.value = false;
  }
}
</script>

<template>
  <Teleport to="body">
    <div v-if="open" class="mail-modal-backdrop" @click.self="!saving && !oauthBusy && emit('close')">
      <form class="account-modal" role="dialog" aria-modal="true" @submit.prevent="handleSubmit">
        <div class="account-modal__head">
          <h2 class="account-modal__title">
            {{ isEdit ? t('editAccount') : t('addAccount') }}
          </h2>
          <button
            type="button"
            class="btn account-modal__close"
            :disabled="saving || oauthBusy"
            @click="emit('close')"
          >
            ✕
          </button>
        </div>

        <div v-if="!isEdit && accountsStore.providers.length" class="account-field">
          <span class="settings-label">{{ t('provider') }}</span>
          <div class="settings-chips account-preset-chips">
            <button
              v-for="p in accountsStore.providers"
              :key="p.id"
              type="button"
              class="chip"
              :class="{ 'is-active': form.provider === p.id }"
              @click="applyPreset(p.id)"
            >
              {{ p.name }}
            </button>
          </div>
        </div>

        <div class="account-field">
          <label for="acc-name-input" class="settings-label">{{ t('accountName') }}</label>
          <input
            id="acc-name-input"
            ref="nameInputRef"
            v-model="form.account_name"
            type="text"
            class="mn-input account-input"
            lang="mn-Mong"
            spellcheck="false"
            autocomplete="off"
          />
        </div>

        <div v-if="supportsOAuth" class="account-field">
          <button
            type="button"
            class="btn btn--primary"
            :disabled="oauthBusy || saving"
            @click="handleOAuthStart"
          >
            {{ isEdit ? t('oauthReauthBtn') : t('oauthBindBtn') }}
          </button>
        </div>

        <template v-if="supportsPassword">
          <div class="account-field">
            <label for="acc-email-input" class="settings-label">{{ t('emailAddress') }}</label>
            <input
              id="acc-email-input"
              v-model="form.email_address"
              type="email"
              class="mn-input mn-input-latin account-input"
              required
              autocomplete="email"
              autocapitalize="off"
              autocorrect="off"
              spellcheck="false"
            />
          </div>

          <div class="account-field">
            <label for="acc-password-input" class="settings-label">{{ t('passwordOrAuthCode') }}</label>
            <div class="account-password-wrap">
              <input
                id="acc-password-input"
                ref="passwordInputRef"
                v-model="form.password"
                :type="showPassword ? 'text' : 'password'"
                class="mn-input mn-input-latin account-input"
                :required="!isEdit"
                autocomplete="off"
                autocapitalize="off"
                autocorrect="off"
                spellcheck="false"
              />
              <div class="account-password-tools">
                <button type="button" class="chip account-tool-btn" @click="pastePassword">
                  {{ t('paste') }}
                </button>
                <button
                  type="button"
                  class="chip account-tool-btn"
                  :class="{ 'is-active': showPassword }"
                  @click="showPassword = !showPassword"
                >
                  {{ showPassword ? t('hidePassword') : t('showPassword') }}
                </button>
              </div>
            </div>
            <span v-if="isEdit" class="account-field__hint">{{ t('passwordKeepBlankHint') }}</span>
          </div>
        </template>

        <div v-if="isEdit" class="account-field">
          <span class="settings-label">{{ t('statusLabel') }}</span>
          <div class="settings-chips">
            <button
              type="button"
              class="chip"
              :class="{ 'is-active': form.status === 'active' }"
              @click="form.status = 'active'"
            >
              {{ t('statusActive') }}
            </button>
            <button
              type="button"
              class="chip"
              :class="{ 'is-active': form.status === 'disabled' }"
              @click="form.status = 'disabled'"
            >
              {{ t('statusDisabled') }}
            </button>
          </div>
        </div>

        <div class="account-field">
          <button
            type="button"
            class="chip"
            :class="{ 'is-active': showAdvanced }"
            @click="showAdvanced = !showAdvanced"
          >
            {{ t('advancedSettings') }}
          </button>
        </div>

        <template v-if="showAdvanced">
          <label class="account-field">
            <span class="settings-label">{{ t('username') }}</span>
            <input
              v-model="form.username"
              type="text"
              class="mn-input mn-input-latin account-input"
              spellcheck="false"
              autocomplete="off"
            />
          </label>

          <label class="account-field">
            <span class="settings-label">{{ t('imapHost') }}</span>
            <input
              v-model="form.imap_host"
              type="text"
              class="mn-input mn-input-latin account-input"
              required
              spellcheck="false"
            />
          </label>

          <label class="account-field">
            <span class="settings-label">{{ t('imapPort') }}</span>
            <input
              v-model.number="form.imap_port"
              type="number"
              min="1"
              max="65535"
              class="mn-input mn-input-latin account-input account-input--short"
              required
            />
          </label>

          <div class="account-field">
            <span class="settings-label">IMAP {{ t('tlsMode') }}</span>
            <div class="settings-chips">
              <button
                type="button"
                class="chip"
                :class="{ 'is-active': form.imap_tls_mode === 'ssl' }"
                @click="form.imap_tls_mode = 'ssl'"
              >
                SSL
              </button>
              <button
                type="button"
                class="chip"
                :class="{ 'is-active': form.imap_tls_mode === 'starttls' }"
                @click="form.imap_tls_mode = 'starttls'"
              >
                STARTTLS
              </button>
            </div>
          </div>

          <label class="account-field">
            <span class="settings-label">{{ t('smtpHost') }}</span>
            <input
              v-model="form.smtp_host"
              type="text"
              class="mn-input mn-input-latin account-input"
              required
              spellcheck="false"
            />
          </label>

          <label class="account-field">
            <span class="settings-label">{{ t('smtpPort') }}</span>
            <input
              v-model.number="form.smtp_port"
              type="number"
              min="1"
              max="65535"
              class="mn-input mn-input-latin account-input account-input--short"
              required
            />
          </label>

          <div class="account-field">
            <span class="settings-label">SMTP {{ t('tlsMode') }}</span>
            <div class="settings-chips">
              <button
                type="button"
                class="chip"
                :class="{ 'is-active': form.smtp_tls_mode === 'ssl' }"
                @click="form.smtp_tls_mode = 'ssl'"
              >
                SSL
              </button>
              <button
                type="button"
                class="chip"
                :class="{ 'is-active': form.smtp_tls_mode === 'starttls' }"
                @click="form.smtp_tls_mode = 'starttls'"
              >
                STARTTLS
              </button>
            </div>
          </div>

          <label class="account-check">
            <input v-model="form.auto_saves_sent" type="checkbox" />
            <span>{{ t('autoSavesSent') }}</span>
          </label>

          <label class="account-check">
            <input v-model="form.require_imap_id" type="checkbox" />
            <span>{{ t('requireImapId') }}</span>
          </label>

          <label v-if="!isEdit && supportsPassword" class="account-check">
            <input v-model="form.skip_probe" type="checkbox" />
            <span>{{ t('skipProbe') }}</span>
          </label>
        </template>

        <div v-if="probeResult" class="probe-box">
          <div class="probe-line" :class="probeResult.imap_ok ? 'is-ok' : 'is-err'">
            IMAP: {{ probeResult.imap_ok ? 'OK' : (probeResult.imap_error || 'FAIL') }}
          </div>
          <div class="probe-line" :class="probeResult.smtp_ok ? 'is-ok' : 'is-err'">
            SMTP: {{ probeResult.smtp_ok ? 'OK' : (probeResult.smtp_error || 'FAIL') }}
          </div>
        </div>
        <p v-if="errorText" class="auth-error" role="alert">{{ errorText }}</p>

        <div class="account-modal__actions">
          <button type="button" class="btn" :disabled="saving || oauthBusy" @click="emit('close')">
            {{ t('cancel') }}
          </button>
          <button
            v-if="supportsPassword || isEdit"
            type="submit"
            class="btn btn--primary"
            :disabled="saving || oauthBusy"
          >
            {{ saving ? t('saving') : t('save') }}
          </button>
        </div>
      </form>
    </div>
  </Teleport>
</template>
