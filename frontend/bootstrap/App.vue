<script setup lang="ts">
	import { promiseTimeout, useEventListener } from '@vueuse/core';
	import { computed, onScopeDispose, ref, shallowRef, watch, type Component } from 'vue';
	import { useI18n } from 'vue-i18n';
	import { useAppearance } from '../system/appearance/appearance-api.js';
	import { useAppContext } from './context.js';
	import { readStorage, writeStorage } from '../infra/storage/storage-api.js';
	import type { SettingsPreferences } from '../system/preferences/settings-types.js';
	import type { PluginThemeEntry } from '../plugin/runtime/plugin-browser-api.js';
	import AuthPage from './AuthPage.vue';
	import LogNotices from './LogNotices.vue';
	import { UiSelect, UiTooltipLayer, UiTransition } from '../ui/components/ui-base-api.js';
	import AppStartup from './AppStartup.vue';
	import type { DesktopLayoutSnapshot } from '../system/layout/desktop-layout-types.js';
	import { readDesktopPreview, type DesktopPreview } from './desktop-preview.js';

	const { plugins, auth, preferences, log, session, previewSpeed, applications } = useAppContext();
	const { contributions } = plugins;
	const { locale, t } = useI18n({ useScope: 'global' });
	const settings = preferences.value;
	const languageOptions = [
		{ value: 'en', label: 'English' },
		{ value: 'zh', label: '简体中文' },
	];
	const language = computed({
		get: () => locale.value,

		set: (value: string | undefined) => {
			if (value === 'en' || value === 'zh') preferences.update({ locale: value });
		},
	});
	const inventory = computed(() => plugins.inventory);
	const signedIn = computed(() => !!auth.state.value?.account);

	// Keep startup visible until the server has confirmed the initial session state.
	const checkingSession = computed(() => auth.state.value === undefined);

	const desktop = shallowRef<Component>();
	const initialLayout = shallowRef<DesktopLayoutSnapshot | null>();
	const desktopPreview = shallowRef<DesktopPreview>();
	const desktopFailed = ref(false);
	const desktopReady = ref(false);
	let desktopLoad: Promise<void> | undefined;
	const preloadErrors = new WeakSet<Error>();
	useEventListener(window, 'vite:preloadError', ({ payload }) => preloadErrors.add(payload));
	const desktopReloadKey = 'nexus.desktop.reloading';
	// 登录页已显示时，等桌面首屏可呈现后再切换。
	const loginVisible = computed<boolean>((wasVisible) => {
		if (checkingSession.value || session.resumingLogin) return false;
		if (!signedIn.value) return true;
		return wasVisible === true && !desktopReady.value && !desktopFailed.value;
	});
	const displayedSettings = computed<SettingsPreferences>((previous) => {
		if (previous && signedIn.value && loginVisible.value) return previous;
		return settings.value;
	});

	function syncSessionPath(): void {
		const session = auth.state.value;
		const { pathname, search, hash } = location;
		if (!session || (pathname !== '/' && pathname !== '/login')) return;

		const target = session.account && !loginVisible.value ? '/' : '/login';
		if (pathname !== target) history.replaceState(history.state, '', target + search + hash);
	}

	watch([auth.state, loginVisible], syncSessionPath, { immediate: true });
	useEventListener(window, 'popstate', syncSessionPath);

	const { themes, motionEnabled } = useAppearance(displayedSettings, previewSpeed, locale, (themeId) =>
		preferences.update({ themeId }),
	);
	const registeredThemes = new Map<PluginThemeEntry, () => void>();

	watch(
		() => contributions.value.filter((entry) => entry.kind === 'themes'),
		(entries) => {
			const current = new Set(entries);
			for (const [entry, dispose] of registeredThemes) {
				if (current.has(entry)) continue;
				dispose();
				registeredThemes.delete(entry);
			}
			for (const entry of entries) {
				if (!entry.lifetime.signal.aborted && !registeredThemes.has(entry))
					registeredThemes.set(entry, themes.registerTheme(entry.context.self.id, entry));
			}
		},
		{ immediate: true },
	);
	onScopeDispose(() => registeredThemes.clear());

	function loadDesktop(): Promise<void> {
		if (desktopLoad) return desktopLoad;
		void applications.preload();
		const loading = import('./AppDesktop.vue')
			.then(({ default: component }) => {
				if (desktopLoad === loading) desktop.value = component;
			})
			.catch((cause: unknown) => {
				if (desktopLoad === loading) desktopLoad = undefined;
				throw cause;
			});
		return (desktopLoad = loading);
	}

	function prepareHome(): void {
		plugins.prepare();
		void loadDesktop().catch(() => undefined);
	}

	// 会话请求发出后，并行准备上次使用过的桌面。
	watch(
		auth.checking,
		(checking) => {
			if (!checking) return;
			desktopPreview.value = readDesktopPreview();
			if (desktopPreview.value && location.pathname === '/') void loadDesktop().catch(() => undefined);
		},
		{ once: true },
	);

	async function recoverDesktop(signal: AbortSignal): Promise<boolean> {
		const active = AbortSignal.any([signal, AbortSignal.timeout(15_000)]);
		try {
			if (readStorage('sessionStorage', desktopReloadKey) !== null) return false;
			while (!active.aborted) {
				try {
					await auth.reconcileSession(active);
					break;
				} catch {
					if (!active.aborted) await promiseTimeout(1000);
				}
			}
			if (active.aborted || !signedIn.value) return false;
			// A failed module fetch can stay cached for this document.
			if (!writeStorage('sessionStorage', desktopReloadKey, 'true')) return false;
			location.reload();
			return true;
		} catch {
			return false;
		}
	}

	function markDesktopReady(): void {
		desktopReady.value = true;
		writeStorage('sessionStorage', desktopReloadKey, null);
	}

	watch(
		signedIn,
		(active, _, onCleanup) => {
			if (!active) {
				// A new login retries missing applications. Successful imports stay cached.
				desktopLoad = undefined;
				desktop.value = undefined;
				desktopReady.value = false;
				initialLayout.value = undefined;
				return;
			}
			const scope = new AbortController();
			onCleanup(() => scope.abort());
			void preferences.readLayout().then(
				(snapshot) => {
					if (!scope.signal.aborted) initialLayout.value = snapshot;
				},
				() => {
					if (!scope.signal.aborted) initialLayout.value = null;
				},
			);
			if (desktop.value) return;
			desktopFailed.value = false;
			void loadDesktop().catch(async (cause: unknown) => {
				if (scope.signal.aborted) return;
				const loadFailed = cause instanceof TypeError || (cause instanceof Error && preloadErrors.has(cause));
				if (loadFailed && (await recoverDesktop(scope.signal))) return;
				if (scope.signal.aborted) return;
				desktopFailed.value = true;
				log.report({ source: 'app', level: 'error', code: 'APP_DESKTOP_LOAD_FAILED' });
			});
		},
		{ immediate: true },
	);

	function retryStartup(): void {
		if (desktopFailed.value) location.reload();
		else session.retrySession();
	}
</script>
<template>
	<UiTooltipLayer />
	<LogNotices :log="log" />
	<UiTransition preset="fade" :appear="false">
		<AppStartup
			v-if="!loginVisible && !desktopReady"
			:motion-enabled="motionEnabled"
			:failure="desktopFailed ? 'desktop' : session.sessionUnavailable ? 'session' : undefined"
			:retrying="checkingSession && auth.checking.value"
			@retry="retryStartup"
		/>
	</UiTransition>
	<AuthPage
		v-if="loginVisible"
		:auth="auth"
		:login-entries="plugins.loginEntries"
		:prelogin-pending="session.preloginPending"
		@sign-in="prepareHome"
	>
		<template #language>
			<UiSelect
				v-model="language"
				appearance="filled"
				density="compact"
				content-align="end"
				match-trigger-width
				:options="languageOptions"
				:aria-label="t('language')"
				:disabled="signedIn"
			/>
		</template>
	</AuthPage>
	<component
		:is="desktop"
		v-if="signedIn && desktop && inventory && initialLayout !== undefined"
		:initial-layout="initialLayout"
		:inventory="inventory"
		:startup-preview="loginVisible ? undefined : desktopPreview"
		@ready="markDesktopReady"
	/>
</template>
