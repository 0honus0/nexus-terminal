<script setup lang="ts">
	import { KeyRound, LogOut, UserRound } from '@lucide/vue';
	import { computed, onScopeDispose, ref, useId, useTemplateRef, watch } from 'vue';
	import { useI18n } from 'vue-i18n';
	import type { AuthApi } from '../../auth/browser/auth-api.js';
	import type { LogApi } from '../../log/browser/log-api.js';
	import { UiButton, UiDialog, UiField, UiInput } from '../../ui/browser/ui-components-api.js';

	const { auth, log, signingOut, minimized } = defineProps<{
		auth: AuthApi;
		log: Pick<LogApi, 'report'>;
		signingOut: boolean;
		minimized: boolean;
	}>();
	const emit = defineEmits<{ logout: [] }>();
	const { t } = useI18n({ useScope: 'global' });
	const username = computed(() => auth.state.value?.account?.username);
	const accountTitle = useId();
	const passwordForm = useId();
	const passwordError = useId();
	const editButton = useTemplateRef<InstanceType<typeof UiButton>>('editButton');
	const editing = ref(false);
	const changing = ref(false);
	const currentPassword = ref('');
	const newPassword = ref('');
	const confirmation = ref('');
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

	watch(editing, (open) => {
		if (!open) resetPasswords();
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

	function resetPasswords(): void {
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
	<section class="account-card" :aria-labelledby="accountTitle">
		<header class="account-identity">
			<h2 :id="accountTitle">
				<span class="account-avatar" aria-hidden="true"><UserRound :size="22" /></span>
				{{ t('desktop.account') }}
			</h2>
			<bdi v-if="username" class="account-username" :title="username" data-ui-selection="text">
				{{ username }}
			</bdi>
		</header>
		<div class="account-actions">
			<UiButton
				ref="editButton"
				class="account-edit"
				appearance="ghost"
				aria-haspopup="dialog"
				:disabled="changing || signingOut"
				@click="editing = true"
			>
				<template #leading><KeyRound :size="16" aria-hidden="true" /></template>
				{{ t('desktop.changePassword') }}
			</UiButton>
			<UiButton
				class="account-logout"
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
			:close-label="t('desktop.cancelPasswordChange')"
			:show-close="false"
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
						:disabled="changing"
						required
					/>
				</UiField>
				<UiField :label="t('desktop.newPassword')" v-slot="field">
					<UiInput
						:id="field.id"
						v-model="newPassword"
						type="password"
						name="new-password"
						autocomplete="new-password"
						:disabled="changing"
						required
					/>
				</UiField>
				<UiField :label="t('desktop.confirmNewPassword')" v-slot="field">
					<div class="account-confirmation">
						<UiInput
							:id="field.id"
							v-model="confirmation"
							type="password"
							name="confirm-new-password"
							autocomplete="new-password"
							:disabled="changing"
							:invalid="confirmationInvalid"
							:aria-describedby="confirmationInvalid ? passwordError : undefined"
							@blur="confirmationReviewed = true"
							required
						/>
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
	</section>
</template>

<style scoped>
	.account-card {
		--account-divider: color-mix(in srgb, var(--ui-border) 74%, transparent);
		container-type: inline-size;
		min-inline-size: 0;
		overflow: hidden;
		border: 1px solid color-mix(in srgb, var(--ui-border) 82%, transparent);
		border-radius: 16px;
		background: var(--ui-surface);
		box-shadow: 0 2px 10px color-mix(in srgb, #241b35 5%, transparent);
	}
	.account-identity {
		display: grid;
		grid-template-columns: minmax(0, 1fr) var(--settings-control-column);
		align-items: center;
		gap: 12px;
		padding: 16px var(--settings-card-inline);
		background: linear-gradient(
			104deg,
			color-mix(in srgb, var(--ui-primary) 8%, var(--ui-surface)),
			var(--ui-surface) 75%
		);
	}
	.account-identity h2 {
		display: flex;
		align-items: center;
		gap: 12px;
		margin: 0;
		font-size: 16px;
		font-weight: 560;
		white-space: nowrap;
	}
	.account-avatar {
		display: grid;
		flex: none;
		place-items: center;
		inline-size: 44px;
		block-size: 44px;
		border-radius: 13px;
		color: var(--ui-primary);
		background: color-mix(in srgb, var(--ui-primary) 13%, var(--ui-surface));
	}
	.account-username {
		min-inline-size: 0;
		block-size: var(--ui-control-height-default, 36px);
		overflow: hidden;
		padding-inline: 10px;
		border-radius: 9px;
		background: color-mix(in srgb, var(--ui-muted) 9%, var(--ui-surface));
		color: var(--ui-text);
		font-size: 15px;
		font-weight: 560;
		line-height: var(--ui-control-height-default, 36px);
		text-align: center;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	.account-actions {
		--ui-button-height: 46px;
		--ui-button-background: var(--ui-surface);
		--ui-button-border: transparent;
		--ui-button-disabled-border: transparent;
		--ui-button-radius: 0;
		--ui-button-padding-inline: 8px;

		display: grid;
		grid-template-columns: repeat(2, minmax(0, 1fr));
		gap: 1px;
		border-block-start: 1px solid var(--account-divider);
		background: var(--account-divider);
	}
	.account-actions :deep(.ui-button:focus-visible) {
		outline-offset: -4px;
	}
	.account-edit {
		--ui-button-text: var(--ui-primary);
		--ui-button-active-background: color-mix(in srgb, var(--ui-primary) 13%, var(--ui-surface));
	}
	.account-logout {
		--ui-button-text: color-mix(in srgb, var(--ui-danger) 86%, var(--ui-text));
		--ui-button-active-background: color-mix(in srgb, var(--ui-danger) 12%, var(--ui-surface));
	}
	@media (hover: hover) {
		.account-edit {
			--ui-button-hover-background: color-mix(in srgb, var(--ui-primary) 8%, var(--ui-surface));
		}
		.account-logout {
			--ui-button-hover-background: color-mix(in srgb, var(--ui-danger) 8%, var(--ui-surface));
		}
	}
	@container (max-width: 460px) {
		.account-identity {
			padding-block: 14px;
		}
		.account-identity h2 {
			gap: 10px;
		}
		.account-avatar {
			inline-size: 40px;
			block-size: 40px;
		}
		.account-actions {
			--ui-button-padding-inline: 6px;
			--ui-button-gap: 6px;
		}
	}

	:global(.ui-dialog.account-password-dialog) {
		--ui-dialog-width: 408px;
		--ui-dialog-padding: 22px;
		--ui-dialog-radius: 19px;
		--ui-dialog-title-font-size: 17px;
	}
	:global(.ui-dialog.account-password-dialog .ui-dialog__header) {
		padding-block: 13px;
	}
	@media (max-width: 699px) {
		:global(.ui-dialog.account-password-dialog[data-ui='dialog']) {
			--ui-dialog-padding: 16px;
		}
	}
	.account-password {
		--ui-input-height: 38px;
		position: relative;
		display: grid;
		gap: 11px;
	}
	.account-password :deep(.ui-field) {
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
