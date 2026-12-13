<script setup lang="ts">
	import { ChevronRight, Eye, EyeOff, LockKeyhole, LogOut, UserRound } from '@lucide/vue';
	import { computed, nextTick, onScopeDispose, ref, useId, useTemplateRef, watch } from 'vue';
	import { useI18n } from 'vue-i18n';
	import type { AuthApi } from '../../platform/auth/auth-api.js';
	import type { LogApi } from '../../platform/log/log-api.js';
	import { UiButton, UiDialog, UiField, UiInput } from '../../ui/ui-components-api.js';

	const { auth, log, signingOut, minimized } = defineProps<{
		auth: AuthApi;
		log: Pick<LogApi, 'report'>;
		signingOut: boolean;
		minimized: boolean;
	}>();
	const emit = defineEmits<{ logout: [] }>();
	const { t } = useI18n({ useScope: 'global' });
	const username = computed(() => auth.state.value?.account?.username);
	const initial = computed(() => Array.from(username.value ?? '')[0]);
	const passwordForm = useId();
	const passwordError = useId();
	const editButton = useTemplateRef<InstanceType<typeof UiButton>>('editButton');
	const editing = ref(false);
	const changing = ref(false);
	const currentPassword = ref('');
	const newPassword = ref('');
	const confirmation = ref('');
	const revealed = ref<'new' | 'confirm'>();
	const confirmationReviewed = ref(false);
	const confirmationInvalid = computed(
		() =>
			confirmationReviewed.value &&
			!!newPassword.value &&
			!!confirmation.value &&
			newPassword.value !== confirmation.value,
	);
	const canSave = computed(
		() => !!currentPassword.value && !!newPassword.value && newPassword.value === confirmation.value,
	);
	let disposed = false;

	watch(editing, (open, _, onCleanup) => {
		if (!open) return resetPasswords();
		window.addEventListener('blur', conceal);
		onCleanup(() => window.removeEventListener('blur', conceal));
	});
	watch(
		() => minimized || signingOut,
		(hidden) => {
			if (hidden) editing.value = false;
		},
	);
	onScopeDispose(() => {
		disposed = true;
		resetPasswords();
	});

	function conceal(): void {
		revealed.value = undefined;
	}

	function concealOnExit(event: FocusEvent): void {
		if (event.relatedTarget instanceof Node && (event.currentTarget as HTMLElement).contains(event.relatedTarget))
			return;
		conceal();
	}

	async function toggleVisibility(field: 'new' | 'confirm', event: MouseEvent): Promise<void> {
		if (changing.value || !editing.value || minimized || signingOut) return;
		const button = event.currentTarget as HTMLButtonElement;
		const active = button.ownerDocument.activeElement;
		const input =
			active instanceof HTMLInputElement && active.id === button.getAttribute('aria-controls') ? active : null;
		if (!input) button.focus({ preventScroll: true });
		const start = input?.selectionStart;
		const end = input?.selectionEnd;
		const direction = input?.selectionDirection;
		revealed.value = revealed.value === field ? undefined : field;
		if (!input || start == null || end == null) return;
		await nextTick();
		if (input.isConnected && input.ownerDocument.activeElement === input) {
			input.setSelectionRange(start, end, direction ?? undefined);
		}
	}

	function resetPasswords(): void {
		conceal();
		currentPassword.value = '';
		newPassword.value = '';
		confirmation.value = '';
		confirmationReviewed.value = false;
	}

	function restoreEditFocus(event: Event): void {
		const button = editButton.value?.$el as HTMLButtonElement | undefined;
		if (
			editing.value ||
			disposed ||
			minimized ||
			!button?.isConnected ||
			button.disabled ||
			button.closest('[inert]')
		)
			return;
		event.preventDefault();
		button.focus({ preventScroll: true });
	}

	async function changePassword(): Promise<void> {
		confirmationReviewed.value = true;
		if (!editing.value || changing.value || signingOut || !canSave.value) return;
		conceal();
		changing.value = true;
		try {
			await auth.changePassword({ currentPassword: currentPassword.value, newPassword: newPassword.value });
			log.report({ source: 'settings', level: 'info', code: 'SETTINGS_PASSWORD_CHANGED', userVisible: true });
			if (!disposed) editing.value = false;
		} catch (cause) {
			auth.reportFailure(cause);
		} finally {
			if (!disposed) {
				changing.value = false;
				if (editing.value) resetPasswords();
			}
		}
	}
</script>

<template>
	<div class="account-card">
		<div class="account-identity">
			<span class="account-avatar" aria-hidden="true">
				<template v-if="initial">{{ initial }}</template>
				<UserRound v-else :size="18" />
			</span>
			<bdi v-if="username" class="account-username" :title="username" data-ui-selection="text">
				{{ username }}
			</bdi>
		</div>
		<div class="account-actions">
			<UiButton
				ref="editButton"
				class="account-edit"
				:title="t('desktop.changePassword')"
				appearance="ghost"
				aria-haspopup="dialog"
				:disabled="changing || signingOut"
				@click="editing = true"
			>
				<template #leading><LockKeyhole :size="16" aria-hidden="true" /></template>
				{{ t('desktop.changePassword') }}
				<template #trailing><ChevronRight class="account-chevron" :size="15" aria-hidden="true" /></template>
			</UiButton>
			<UiButton
				class="account-logout"
				:title="t('auth.logout')"
				appearance="ghost"
				tone="danger"
				:loading="signingOut"
				:disabled="changing"
				loading-animation="spinner"
				@click="emit('logout')"
			>
				<template #leading><LogOut :size="16" aria-hidden="true" /></template>
				{{ t('auth.logout') }}
			</UiButton>
		</div>
		<UiDialog
			v-model:open="editing"
			class="account-password-dialog"
			size="sm"
			:title="t('desktop.changePassword')"
			:close-label="t('closeDialog')"
			:resizable="false"
			:close-disabled="changing"
			:close-on-interact-outside="false"
			@close-auto-focus="restoreEditFocus"
		>
			<form :id="passwordForm" class="account-password" :aria-busy="changing" @submit.prevent="changePassword">
				<input
					class="account-autofill"
					type="text"
					name="username"
					autocomplete="username"
					:aria-label="t('auth.username')"
					:value="username"
					readonly
					tabindex="-1"
					aria-hidden="true"
				/>
				<UiField :label="t('desktop.currentPassword')" v-slot="field">
					<UiInput
						:id="field.id"
						v-model="currentPassword"
						type="password"
						name="current-password"
						autocomplete="current-password"
						autofocus
						:disabled="changing"
						required
					/>
				</UiField>
				<UiField :label="t('desktop.newPassword')" v-slot="field">
					<div class="account-secret" @focusout="concealOnExit">
						<UiInput
							:id="field.id"
							v-model="newPassword"
							:type="revealed === 'new' ? 'text' : 'password'"
							name="new-password"
							autocomplete="new-password"
							autocapitalize="none"
							autocorrect="off"
							spellcheck="false"
							:disabled="changing"
							required
						>
							<template #trailing>
								<UiButton
									class="account-reveal"
									type="button"
									icon-only
									appearance="ghost"
									:aria-controls="field.id"
									:aria-pressed="revealed === 'new'"
									:aria-label="
										t(revealed === 'new' ? 'desktop.hideNewPassword' : 'desktop.showNewPassword')
									"
									:disabled="changing"
									@pointerdown.prevent
									@click="toggleVisibility('new', $event)"
								>
									<component :is="revealed === 'new' ? EyeOff : Eye" :size="18" aria-hidden="true" />
								</UiButton>
							</template>
						</UiInput>
					</div>
				</UiField>
				<UiField :label="t('desktop.confirmNewPassword')" v-slot="field">
					<div class="account-confirmation" @focusout="concealOnExit">
						<UiInput
							:id="field.id"
							v-model="confirmation"
							:type="revealed === 'confirm' ? 'text' : 'password'"
							name="confirm-new-password"
							autocomplete="new-password"
							autocapitalize="none"
							autocorrect="off"
							spellcheck="false"
							:disabled="changing"
							:invalid="confirmationInvalid"
							:aria-describedby="confirmationInvalid ? passwordError : undefined"
							@blur="confirmationReviewed = true"
							required
						>
							<template #trailing>
								<UiButton
									class="account-reveal"
									type="button"
									icon-only
									appearance="ghost"
									:aria-controls="field.id"
									:aria-pressed="revealed === 'confirm'"
									:aria-label="
										t(
											revealed === 'confirm'
												? 'desktop.hideConfirmation'
												: 'desktop.showConfirmation',
										)
									"
									:disabled="changing"
									@pointerdown.prevent
									@click="toggleVisibility('confirm', $event)"
								>
									<component
										:is="revealed === 'confirm' ? EyeOff : Eye"
										:size="18"
										aria-hidden="true"
									/>
								</UiButton>
							</template>
						</UiInput>
						<p :id="passwordError" class="account-password-error" aria-live="polite">
							{{ confirmationInvalid ? t('desktop.passwordMismatch') : '' }}
						</p>
					</div>
				</UiField>
			</form>
			<template #footer>
				<UiButton :disabled="changing" @click="editing = false">{{
					t('desktop.cancelPasswordChange')
				}}</UiButton>
				<UiButton
					type="submit"
					:form="passwordForm"
					appearance="solid"
					tone="primary"
					:disabled="!canSave || signingOut"
					:loading="changing"
					loading-animation="spinner"
				>
					{{ t('desktop.savePassword') }}
				</UiButton>
			</template>
		</UiDialog>
	</div>
</template>

<style scoped>
	.account-card {
		container-type: inline-size;
		display: flex;
		align-items: center;
		gap: 16px;
		min-inline-size: 0;
	}
	.account-identity {
		display: flex;
		align-items: center;
		flex: 1;
		min-inline-size: 0;
		justify-content: center;
		gap: 12px;
	}
	.account-avatar {
		display: grid;
		place-items: center;
		flex: none;
		inline-size: 38px;
		block-size: 38px;
		border-radius: 11px;
		background: var(--settings-accent);
		color: var(--ui-surface);
		font-size: 17px;
		font-weight: 700;
		text-transform: uppercase;
	}
	.account-username {
		min-inline-size: 0;
		overflow-wrap: anywhere;
		color: var(--ui-text);
		font-size: 16px;
		font-weight: 650;
		line-height: 1.4;
	}
	.account-actions {
		--ui-button-height: 40px;
		--ui-button-padding-inline: 10px;
		--ui-button-gap: 9px;
		--ui-button-focus-color: var(--settings-accent);
		--ui-button-focus-shadow: none;
		--ui-button-disabled-border: transparent;

		display: grid;
		grid-template-columns: minmax(0, 1fr);
		flex: 0 0 calc(50% - 8px);
	}
	.account-edit,
	.account-logout {
		min-inline-size: 0;
		height: auto;
		justify-content: flex-start;
		white-space: normal;
		line-height: 1.3;
		text-align: start;
	}
	.account-edit {
		--ui-button-hover-background: var(--settings-soft);
		--ui-button-active-background: color-mix(in srgb, var(--settings-accent) 13%, transparent);
		padding-inline-end: 30px;
	}
	.account-chevron {
		position: absolute;
		inset-inline-end: 10px;
		color: var(--ui-muted);
	}
	.account-logout {
		--ui-button-text: color-mix(in srgb, var(--ui-danger) 86%, var(--ui-text));
		--ui-button-hover-background: color-mix(in srgb, var(--ui-danger) 8%, transparent);
		--ui-button-active-background: color-mix(in srgb, var(--ui-danger) 12%, transparent);
	}
	@container (max-width: 500px) {
		.account-identity {
			gap: 8px;
		}
		.account-avatar {
			inline-size: 34px;
			block-size: 34px;
		}
		.account-username {
			font-size: 14px;
		}
		.account-actions {
			--ui-button-height: 44px;
			--ui-button-gap: 7px;
			--ui-button-padding-inline: 6px;
			flex-basis: auto;
			min-inline-size: min(112px, 55%);
			max-inline-size: 60%;
		}
		.account-edit {
			padding-inline-end: var(--ui-button-padding-inline);
		}
		.account-chevron {
			display: none;
		}
	}

	:global([data-ui='dialog'].account-password-dialog) {
		--ui-dialog-width: 408px;
		--ui-dialog-padding: 22px;
		--ui-dialog-radius: 19px;
		--ui-dialog-title-font-size: 17px;
	}
	@media (max-width: 699px) {
		:global([data-ui='dialog'].account-password-dialog[data-ui='dialog']) {
			--ui-dialog-padding: 16px;
		}
	}
	.account-password {
		--ui-input-height: 38px;
		position: relative;
		display: grid;
		gap: 11px;
	}
	.account-secret,
	.account-confirmation {
		min-inline-size: 0;
	}
	.account-reveal {
		--ui-button-height: calc(var(--ui-input-height) - 4px);
		margin-inline-end: -8px;
	}
	@media (any-pointer: coarse) {
		.account-password {
			--ui-input-height: 44px;
		}
	}
	.account-password :deep([data-ui='field']) {
		gap: 6px;
	}
	.account-autofill {
		position: absolute;
		inline-size: 1px;
		block-size: 1px;
		overflow: hidden;
		clip-path: inset(50%);
	}
	.account-confirmation {
		display: grid;
		gap: 4px;
	}
	.account-confirmation .account-password-error {
		min-block-size: 17px;
		margin: 0;
		color: var(--ui-danger);
		font-size: 12px;
		line-height: 17px;
	}
</style>
