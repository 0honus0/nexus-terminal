<script setup lang="ts">
	import pTimeout from 'p-timeout';
	import { computed, nextTick, onScopeDispose, ref, shallowRef, toValue, useTemplateRef, watch } from 'vue';
	import { useI18n } from 'vue-i18n';
	import { RefreshCw, LockKeyhole, UserRound, Eye, EyeOff, PanelsTopLeft, Puzzle, Terminal } from '@lucide/vue';
	import type { PluginContributionList, PluginLoginEntry } from '../../plugin/runtime/plugin-browser-api.js';
	import { UiButton, UiInput, UiField } from '../../ui/ui-base-api.js';
	import type { AuthApi } from './auth-api.js';

	interface LoginButton {
		readonly entry: PluginLoginEntry;
		readonly baseURL: string;
	}

	const { auth, contributions, preloginPending } = defineProps<{
		auth: AuthApi;
		contributions: PluginContributionList;
		preloginPending: boolean;
	}>();
	const emit = defineEmits<{ signIn: [] }>();
	const { t } = useI18n({ useScope: 'global' });
	const { state, checking } = auth;
	const page = new AbortController();
	const loading = ref(false);
	const showPassword = ref(false);
	const passwordField = useTemplateRef('passwordField');
	const registering = computed<boolean>((wasRegistering) =>
		state.value?.account ? wasRegistering === true : state.value?.initialized === false,
	);
	const username = ref('');
	const password = ref('');
	const active = shallowRef<LoginButton & { controller: AbortController }>();
	const pending = computed(() => loading.value || !!state.value?.account);
	const pendingMethod = computed(() => (pending.value ? active.value?.entry : undefined));
	const methods = computed(() => {
		const session = state.value;
		if (!session?.initialized) return [];
		return session.methods.flatMap(({ pluginId, id, baseURL }) => {
			if (pluginId === null) return [];
			const entry = contributions.value.find(
				(entry): entry is PluginLoginEntry =>
					entry.kind === 'login' &&
					entry.id === id &&
					entry.context.self.id === pluginId &&
					!entry.lifetime.signal.aborted,
			);
			if (!entry && (!preloginPending || session.account)) return [];
			return [{ key: `${pluginId}:${id}`, button: entry ? { entry, baseURL } : undefined }];
		});
	});

	onScopeDispose(() => page.abort());

	watch(
		methods,
		(current) => {
			const action = active.value;
			if (
				action &&
				!current.some(({ button }) => button?.entry === action.entry && button.baseURL === action.baseURL)
			) {
				active.value = undefined;
				action.controller.abort();
			}
		},
		{ flush: 'sync' },
	);

	async function run(action: () => Promise<void>, signal = page.signal): Promise<void> {
		if (pending.value || signal.aborted) return;
		loading.value = true;
		try {
			await action();
		} catch (cause) {
			if (!signal.aborted) auth.reportFailure(cause);
		} finally {
			if (!page.signal.aborted) loading.value = false;
		}
	}

	async function submit(): Promise<void> {
		await run(async () => {
			active.value = undefined;
			showPassword.value = false;
			emit('signIn');
			try {
				await auth.signIn({ username: username.value, password: password.value }, page.signal);
			} finally {
				if (!page.signal.aborted) password.value = '';
			}
		});
		await nextTick();
		if (!pending.value && !page.signal.aborted && document.activeElement === document.body)
			passwordField.value?.focus();
	}

	async function retry(): Promise<void> {
		await run(() => auth.refresh(page.signal));
	}

	async function startMethod(button: LoginButton): Promise<void> {
		if (pending.value || !methods.value.some(({ button: current }) => current === button)) return;
		const { entry, baseURL } = button;
		const controller = new AbortController();
		const signal = AbortSignal.any([controller.signal, page.signal, entry.lifetime.signal]);
		showPassword.value = false;
		active.value = { ...button, controller };
		try {
			await run(async () => {
				emit('signIn');
				// 给外部授权留出交互时间。即便插件没有响应取消，超时也会释放所有登录入口。
				await pTimeout(
					auth.runPluginLogin(baseURL, signal, (action) => entry.start(action)),
					{ milliseconds: 6 * 60_000, signal },
				);
			}, signal);
		} finally {
			controller.abort();
			// 会话已确认时保留该入口的加载状态，直到桌面就绪。
			if (!page.signal.aborted && !state.value?.account) active.value = undefined;
		}
	}
</script>

<template>
	<main class="auth-screen">
		<section class="auth-layout">
			<div class="auth-story">
				<div class="auth-brand">
					<span class="auth-brand__mark" aria-hidden="true">N</span
					><span>NEXUS<span class="auth-brand__suffix">TERMINAL</span></span>
				</div>
				<div class="auth-story__intro">
					<h2>{{ t('auth.heroTitle') }}</h2>
					<p>{{ t('auth.heroDescription') }}</p>
				</div>
				<div class="auth-preview" aria-hidden="true">
					<div class="auth-preview__bar"><span /><span /><span /></div>
					<div class="auth-preview__tiles">
						<div class="auth-preview__tile auth-preview__tile--main">
							<PanelsTopLeft :size="30" :stroke-width="1.5" /><span>{{ t('auth.workspace') }}</span>
							<div class="auth-preview__lines"><i /><i /></div>
						</div>
						<div class="auth-preview__tile">
							<Puzzle :size="23" :stroke-width="1.5" /><span>{{ t('auth.extensions') }}</span>
						</div>
						<div class="auth-preview__tile">
							<Terminal :size="23" :stroke-width="1.5" /><span>{{ t('auth.terminal') }}</span>
						</div>
					</div>
				</div>
			</div>
			<div class="auth-panel">
				<form class="auth-card" :aria-busy="pending" @submit.prevent="submit">
					<header class="auth-card__header">
						<h1>{{ t(registering ? 'auth.initialize' : 'auth.loginLabel') }}</h1>
						<div v-if="$slots.language" class="auth-card__language">
							<slot name="language" />
						</div>
						<p v-if="registering">{{ t('auth.setupHint') }}</p>
					</header>
					<UiField id="auth-username" :label="t('auth.username')" v-slot="field">
						<UiInput
							:id="field.id"
							v-model="username"
							density="comfortable"
							name="username"
							autocomplete="username"
							autocapitalize="none"
							:spellcheck="false"
							:placeholder="t('auth.usernamePlaceholder')"
							required
							:disabled="!state || pending"
						>
							<template #leading><UserRound :size="18" aria-hidden="true" /></template>
						</UiInput>
					</UiField>
					<UiField id="auth-password" :label="t('auth.password')" v-slot="field">
						<UiInput
							:id="field.id"
							ref="passwordField"
							v-model="password"
							density="comfortable"
							name="password"
							:type="showPassword ? 'text' : 'password'"
							:autocomplete="registering ? 'new-password' : 'current-password'"
							:placeholder="t('auth.passwordPlaceholder')"
							required
							:disabled="!state || pending"
						>
							<template #leading><LockKeyhole :size="18" aria-hidden="true" /></template>
							<template #trailing>
								<UiButton
									class="auth-password-toggle"
									type="button"
									appearance="ghost"
									density="compact"
									:aria-label="t(showPassword ? 'auth.hidePassword' : 'auth.showPassword')"
									:aria-pressed="showPassword"
									:disabled="!state || pending"
									@click="showPassword = !showPassword"
								>
									<component :is="showPassword ? EyeOff : Eye" :size="18" aria-hidden="true" />
								</UiButton>
							</template>
						</UiInput>
					</UiField>
					<UiButton
						v-if="state"
						class="auth-submit"
						type="submit"
						tone="primary"
						appearance="solid"
						block
						:loading="pending && !pendingMethod"
						:disabled="!!pendingMethod"
						loading-animation="spinner"
					>
						{{ t(registering ? 'auth.initialize' : 'auth.login') }}
					</UiButton>
					<UiButton
						v-else
						class="auth-submit"
						type="button"
						block
						:loading="checking"
						:disabled="pending || checking"
						@click="retry"
						><template #leading><RefreshCw :size="18" /></template
						>{{ t(checking ? 'auth.connect' : 'auth.retry') }}</UiButton
					>
					<div
						v-if="methods.length"
						class="auth-alternatives"
						role="group"
						:aria-label="t('auth.otherMethods')"
						:aria-busy="methods.some(({ button }) => !button)"
					>
						<div class="auth-divider" aria-hidden="true">
							<span>{{ t('auth.otherMethods') }}</span>
						</div>
						<div class="auth-methods">
							<template v-for="{ key, button } in methods" :key="key">
								<UiButton
									v-if="button"
									class="auth-method"
									type="button"
									appearance="soft"
									block
									:disabled="pending && pendingMethod !== button.entry"
									:loading="pendingMethod === button.entry"
									loading-animation="spinner"
									@click="startMethod(button)"
								>
									<template v-if="button.entry.icon" #leading>
										<component
											:is="button.entry.icon"
											:size="18"
											class="auth-method__icon"
											aria-hidden="true"
										/>
									</template>
									<span class="auth-method__label">{{ toValue(button.entry.label) }}</span>
								</UiButton>
								<span v-else class="auth-method auth-method--placeholder" aria-hidden="true" />
							</template>
						</div>
					</div>
				</form>
			</div>
		</section>
	</main>
</template>

<style scoped>
	.auth-screen {
		min-height: 100dvh;
		display: grid;
		place-items: center;
		padding: clamp(20px, 5vw, 64px);
		background:
			radial-gradient(ellipse at 16% 8%, color-mix(in srgb, var(--ui-primary) 13%, transparent), transparent 52%),
			var(--ui-background);
	}
	.auth-layout {
		--auth-surface-tint: 13%;
		width: min(100%, 1040px);
		display: grid;
		grid-template-columns: 1fr 1fr;
		overflow: hidden;
		border: 1px solid color-mix(in srgb, var(--ui-border) 70%, transparent);
		border-radius: 28px;
		background:
			radial-gradient(
				ellipse at 6% 0%,
				color-mix(in srgb, var(--ui-primary) var(--auth-surface-tint), transparent),
				transparent 64%
			),
			var(--ui-surface);
		box-shadow: 0 24px 80px color-mix(in srgb, var(--ui-text) 8%, transparent);
	}
	.auth-story {
		display: flex;
		flex-direction: column;
		gap: 36px;
		padding: 40px;
	}
	.auth-brand {
		display: flex;
		align-items: center;
		gap: 12px;
		font-size: 17px;
		font-weight: 600;
		letter-spacing: 0.12em;
	}
	.auth-brand__mark {
		display: grid;
		place-items: center;
		width: 38px;
		height: 38px;
		border-radius: 12px;
		color: var(--ui-primary-text);
		background: var(--ui-primary);
		font-size: 22px;
		font-weight: 650;
		letter-spacing: -0.08em;
	}
	.auth-brand__suffix {
		display: block;
		margin-top: 1px;
		color: var(--ui-muted);
		font-size: 8px;
		letter-spacing: 0.24em;
		font-weight: 450;
	}
	.auth-story__intro h2 {
		margin: 6px 0 18px;
		white-space: pre-line;
		font-size: clamp(32px, 3.4vw, 45px);
		font-weight: 550;
		line-height: 1.35;
		letter-spacing: -0.04em;
	}
	.auth-story__intro p {
		margin: 0;
		font-size: 14px;
		color: var(--ui-muted);
		line-height: 1.9;
	}
	.auth-preview {
		padding: 16px;
		border: 1px solid color-mix(in srgb, var(--ui-border) 65%, transparent);
		border-radius: 19px;
		background: color-mix(in srgb, var(--ui-surface) 75%, transparent);
		box-shadow: 0 12px 28px color-mix(in srgb, var(--ui-primary) 6%, transparent);
	}
	.auth-preview__bar {
		display: flex;
		align-items: center;
		gap: 5px;
		padding-bottom: 16px;
		color: var(--ui-muted);
	}
	.auth-preview__bar > span {
		width: 5px;
		height: 5px;
		border-radius: 50%;
		background: var(--ui-border);
	}
	.auth-preview__tiles {
		display: grid;
		grid-template-columns: 1.1fr 1fr;
		grid-template-rows: 1fr 1fr;
		gap: 10px;
	}
	.auth-preview__tile {
		display: flex;
		align-items: center;
		gap: 10px;
		padding: 18px 12px;
		border-radius: 12px;
		background: color-mix(in srgb, var(--ui-primary) 6%, var(--ui-surface));
		color: var(--ui-primary);
	}
	.auth-preview__tile span {
		color: var(--ui-text);
		font-size: 12px;
	}
	.auth-preview__tile--main {
		grid-row: span 2;
		flex-direction: column;
		align-items: flex-start;
		justify-content: center;
		padding: 20px;
		background: color-mix(in srgb, var(--ui-primary) 13%, var(--ui-surface));
	}
	.auth-preview__lines {
		display: grid;
		gap: 7px;
		width: 100%;
		margin-top: 6px;
	}
	.auth-preview__lines i {
		height: 4px;
		width: 80%;
		border-radius: 4px;
		background: color-mix(in srgb, var(--ui-primary) 18%, transparent);
	}
	.auth-preview__lines i:last-child {
		width: 50%;
	}
	.auth-panel {
		display: grid;
		align-content: center;
		padding: 48px;
		min-width: 0;
	}
	.auth-card {
		--ui-input-height: 48px;
		display: grid;
		gap: 22px;
		width: 100%;
		margin: 0;
	}
	.auth-card__header {
		display: grid;
		grid-template-columns: minmax(0, 1fr) auto;
		align-items: center;
		gap: 9px 10px;
		margin-bottom: 8px;
	}
	.auth-card__language {
		--ui-select-height: 36px;
		--ui-select-radius: 10px;
		--ui-select-font-size: 12px;
		--ui-select-border: transparent;
		--ui-select-background: color-mix(in srgb, var(--ui-text) 5%, var(--ui-surface));
		--ui-control-padding-inline: 9px;
		--ui-control-gap: 5px;
	}
	.auth-card h1 {
		margin: 0;
		font-size: 30px;
		font-weight: 550;
		letter-spacing: -0.025em;
	}
	.auth-card__header p {
		grid-column: 1 / -1;
		margin: 0;
		color: var(--ui-muted);
		font-size: 13px;
		line-height: 1.8;
	}
	.auth-password-toggle {
		--ui-button-disabled-border: transparent;
		--ui-button-disabled-background: transparent;
		--ui-button-disabled-backdrop-filter: none;
	}
	.auth-submit {
		min-height: 48px;
		margin-top: 4px;
	}
	.auth-alternatives {
		container-type: inline-size;
		display: grid;
		gap: 12px;
	}
	.auth-divider {
		display: flex;
		align-items: center;
		gap: 12px;
		color: var(--ui-muted);
		font-size: 11px;
	}
	.auth-divider::before,
	.auth-divider::after {
		content: '';
		flex: 1;
		height: 1px;
		background: var(--ui-border);
	}
	.auth-methods {
		display: grid;
		grid-template-columns: repeat(2, minmax(0, 1fr));
		gap: 10px;
	}
	.auth-methods > :last-child:nth-child(odd) {
		grid-column: 1 / -1;
	}
	.auth-method {
		--auth-method-icon-size: 32px;
		--ui-button-height: 52px;
		--ui-button-radius: 13px;
		--ui-button-padding-inline: 9px;
		--ui-button-gap: 9px;
		--ui-button-font-weight: 610;
		--ui-button-background: color-mix(in srgb, var(--ui-primary) 6%, var(--ui-surface));
		--ui-button-background-image: linear-gradient(
			130deg,
			color-mix(in srgb, var(--ui-primary) 5%, transparent),
			transparent 80%
		);
		--ui-button-border: color-mix(in srgb, var(--ui-primary) 17%, var(--ui-border));
		--ui-button-hover-background: color-mix(in srgb, var(--ui-primary) 11%, var(--ui-surface));
		--ui-button-hover-border: color-mix(in srgb, var(--ui-primary) 37%, var(--ui-border));
		--ui-button-active-background: color-mix(in srgb, var(--ui-primary) 15%, var(--ui-surface));
		--ui-button-shadow: none;
		--ui-button-backdrop-filter: none;
		min-width: 0;
	}
	.auth-method :deep([data-ui-part='button-content']) {
		width: 100%;
		min-width: 0;
	}
	.auth-method :deep([data-ui-part='button-leading']),
	.auth-method--placeholder::before {
		inline-size: var(--auth-method-icon-size);
		block-size: var(--auth-method-icon-size);
		border-radius: 9px;
		background: color-mix(in srgb, var(--ui-primary) 13%, transparent);
		color: var(--ui-primary);
	}
	.auth-method--placeholder {
		box-sizing: border-box;
		display: flex;
		align-items: center;
		justify-content: center;
		gap: var(--ui-button-gap);
		block-size: var(--ui-button-height);
		padding-inline: var(--ui-button-padding-inline);
		border: 1px solid var(--ui-button-border);
		border-radius: var(--ui-button-radius);
		background: var(--ui-button-background);
	}
	.auth-method--placeholder::before,
	.auth-method--placeholder::after {
		content: '';
		flex: none;
	}
	.auth-method--placeholder::after {
		inline-size: min(42%, 90px);
		block-size: 8px;
		border-radius: 4px;
		background: color-mix(in srgb, var(--ui-primary) 13%, transparent);
	}
	.auth-method__icon {
		flex: none;
		inline-size: min(18px, var(--auth-method-icon-size));
		block-size: min(18px, var(--auth-method-icon-size));
	}
	.auth-method__label {
		min-width: 0;
		overflow: hidden;
		text-overflow: ellipsis;
		line-height: 1.5;
		white-space: nowrap;
	}
	@container (max-width: 370px) {
		.auth-methods {
			gap: 8px;
		}
		.auth-method {
			--auth-method-icon-size: 16px;
			--ui-button-height: 48px;
			--ui-button-padding-inline: 5px;
			--ui-button-gap: 5px;
			--ui-button-font-size: 12px;
		}
		.auth-method :deep([data-ui-part='button-leading']) {
			background: none;
		}
	}
	@container (max-width: 290px) {
		.auth-method {
			--auth-method-icon-size: 14px;
			--ui-button-padding-inline: 4px;
			--ui-button-gap: 3px;
			--ui-button-font-size: 11px;
		}
		.auth-method__label {
			letter-spacing: -0.02em;
		}
	}
	@media (max-width: 760px) {
		.auth-screen {
			--auth-mobile-gutter: clamp(13px, 4vw, 16px);
			padding: max(28px, env(safe-area-inset-top)) max(var(--auth-mobile-gutter), env(safe-area-inset-right))
				max(28px, env(safe-area-inset-bottom)) max(var(--auth-mobile-gutter), env(safe-area-inset-left));
			background:
				radial-gradient(
					ellipse at 50% 12%,
					color-mix(in srgb, var(--ui-primary) 16%, transparent),
					transparent 60%
				),
				var(--ui-background);
		}
		.auth-layout {
			--auth-surface-tint: 8%;
			max-width: 420px;
			grid-template-columns: minmax(0, 1fr);
			border-radius: 28px;
			box-shadow: 0 20px 64px color-mix(in srgb, var(--ui-primary) 7%, transparent);
		}
		.auth-story {
			padding: 22px clamp(16px, 5vw, 26px) 0;
		}
		.auth-story__intro,
		.auth-preview {
			display: none;
		}
		.auth-brand {
			gap: 9px;
			font-size: 14px;
		}
		.auth-brand__mark {
			width: 30px;
			height: 30px;
			border-radius: 9px;
			font-size: 18px;
		}
		.auth-panel {
			padding: 24px clamp(16px, 5vw, 26px);
		}
		.auth-card {
			gap: 18px;
		}
		.auth-card__header {
			margin-bottom: 2px;
		}
		.auth-card h1 {
			font-size: clamp(22px, 6.4vw, 25px);
			line-height: 1.3;
		}
		.auth-submit {
			--ui-button-height: 46px;
			min-height: 46px;
			margin-top: 2px;
		}
	}
	@media (max-height: 480px) {
		.auth-screen {
			padding-block: max(12px, env(safe-area-inset-top)) max(12px, env(safe-area-inset-bottom));
		}
	}
	@media (min-width: 761px) and (max-width: 1000px) {
		.auth-story {
			padding: 30px;
		}
		.auth-panel {
			padding: 34px;
		}
	}
</style>
