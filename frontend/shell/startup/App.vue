<script setup lang="ts">
	import type { WindowLauncher } from '../window/window-plugin-api.js';
	import { promiseTimeout, useEventListener, usePreferredDark, usePreferredReducedMotion } from '@vueuse/core';
	import { computed, onScopeDispose, ref, shallowRef, watch, type Component } from 'vue';
	import { useI18n } from 'vue-i18n';
	import type { StateClient } from '../../platform/state/state-api.js';
	import type { AuthLoginEntries } from '../../platform/auth/auth-plugin-api.js';
	import { AuthPage, type AuthApi } from '../../platform/auth/auth-api.js';
	import { LogNotices, type LogApi } from '../../platform/log/log-api.js';
	import type { MarketplaceInventoryApi } from '../../app/marketplace/marketplace-inventory-api.js';
	import { SettingsPreferencesApi } from '../../app/settings/settings-preferences-api.js';
	import {
		CompactWindowTitlebarHeights,
		DefaultDesktopStyle,
		DefaultWindowThemeColor,
		type SettingsPreferences,
	} from '../../app/settings/settings-types.js';
	import type { PluginContributionList, PluginThemeEntry } from '../../plugin/runtime/plugin-browser-api.js';
	import type { PluginStatuses } from '../../plugin/runtime/plugin-status-api.js';
	import { UiSelect, UiTooltipLayer, UiTransition } from '../../ui/ui-base-api.js';
	import { provideUiMotion } from '../../ui/ui-motion-api.js';
	import { provideUiThemes, UiThemes } from '../../ui/ui-theme-api.js';
	import AppStartup from './AppStartup.vue';
	import type { DesktopLayoutSnapshot } from '../layout/desktop-layout-types.js';
	import { readDesktopPreview, type DesktopPreview } from './desktop-preview.js';

	const props = defineProps<{
		contributions: PluginContributionList;
		loginEntries: AuthLoginEntries;
		log: LogApi;
		auth: AuthApi;
		getState: () => Pick<StateClient, 'subscribe'> | undefined;
		getPluginStatuses: () => PluginStatuses;
		getInventory: () => MarketplaceInventoryApi | undefined;
		desktopPluginsReady: () => boolean;
		sessionUnavailable: () => boolean;
		retrySession: () => void;
		preloginPending: () => boolean;
		resumingLogin: () => boolean;
		preparePlugins: () => void;
		windowLauncher: Pick<WindowLauncher, 'attach'>;
	}>();
	const { locale, t } = useI18n({ useScope: 'global' });
	const preferences = new SettingsPreferencesApi({
		locale: locale.value === 'zh' ? 'zh' : 'en',
		log: props.log,
	});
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
	const inventory = computed(props.getInventory);
	const signedIn = computed(() => !!props.auth.state.value?.account);

	// Keep startup visible until the server has confirmed the initial session state.
	const checkingSession = computed(() => props.auth.state.value === undefined);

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
		if (checkingSession.value || props.resumingLogin()) return false;
		if (!signedIn.value) return true;
		return wasVisible === true && !desktopReady.value && !desktopFailed.value;
	});
	const displayedSettings = computed<SettingsPreferences>((previous) => {
		if (previous && signedIn.value && loginVisible.value) return previous;
		return settings.value;
	});

	function syncSessionPath(): void {
		const session = props.auth.state.value;
		const { pathname, search, hash } = location;
		if (!session || (pathname !== '/' && pathname !== '/login')) return;

		const target = session.account && !loginVisible.value ? '/' : '/login';
		if (pathname !== target) history.replaceState(history.state, '', target + search + hash);
	}

	watch([props.auth.state, loginVisible], syncSessionPath, { immediate: true });
	useEventListener(window, 'popstate', syncSessionPath);

	const signingOut = ref(false);
	const previewSpeed = ref<number>();
	const reducedMotion = usePreferredReducedMotion();
	const motionEnabled = computed(() => displayedSettings.value.motionEffects && reducedMotion.value !== 'reduce');
	const motionSpeed = computed(() => previewSpeed.value ?? displayedSettings.value.animationSpeed);
	provideUiMotion({ enabled: motionEnabled, speed: motionSpeed });
	watch(
		[motionEnabled, motionSpeed],
		([enabled, speed]) => {
			document.documentElement.dataset.uiMotion = enabled ? 'full' : 'reduced';
			document.documentElement.style.setProperty('--ui-motion-speed', String(speed));
		},
		{ immediate: true },
	);
	watch(
		[signedIn, () => props.getState()],
		([active, state]) => {
			if (active) preferences.connect(state);
			else preferences.disconnect();
		},
		{ immediate: true },
	);
	onScopeDispose(() => preferences.disconnect());

	function loadDesktop(): Promise<void> {
		return (desktopLoad ??= import('./AppDesktop.vue')
			.then(({ default: component }) => {
				desktop.value = component;
			})
			.catch((cause: unknown) => {
				desktopLoad = undefined;
				throw cause;
			}));
	}

	function prepareHome(): void {
		props.preparePlugins();
		void loadDesktop().catch(() => undefined);
	}

	// 会话请求发出后，并行准备上次使用过的桌面。
	watch(
		props.auth.checking,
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
			if (sessionStorage.getItem(desktopReloadKey)) return false;
			while (!active.aborted) {
				try {
					await props.auth.reconcileSession(active);
					break;
				} catch {
					if (!active.aborted) await promiseTimeout(1000);
				}
			}
			if (active.aborted || !signedIn.value) return false;
			// A failed module fetch can stay cached for this document.
			sessionStorage.setItem(desktopReloadKey, 'true');
			location.reload();
			return true;
		} catch {
			return false;
		}
	}

	function markDesktopReady(): void {
		desktopReady.value = true;
		try {
			sessionStorage.removeItem(desktopReloadKey);
		} catch {
			// Session storage may be disabled by the browser.
		}
	}

	watch(
		signedIn,
		(active, _, onCleanup) => {
			if (!active) {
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
				props.log.report({ source: 'app', level: 'error', code: 'APP_DESKTOP_LOAD_FAILED' });
			});
		},
		{ immediate: true },
	);

	function retryStartup(): void {
		if (desktopFailed.value) location.reload();
		else props.retrySession();
	}

	const dark = usePreferredDark();
	const selectedTheme = computed({
		get: () => displayedSettings.value.themeId,

		set: (themeId) => preferences.update({ themeId }),
	});
	const themes = new UiThemes(document.documentElement, selectedTheme, locale);
	provideUiThemes(themes);
	onScopeDispose(() => themes.close());
	const registeredThemes = new Map<PluginThemeEntry, () => void>();

	watch(
		() => props.contributions.value.filter((entry) => entry.kind === 'themes'),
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

	watch(
		[dark, () => displayedSettings.value.theme],
		([systemDark, mode]) => {
			document.documentElement.dataset.uiMode =
				mode === 'dark' || (mode === 'system' && systemDark) ? 'dark' : 'light';
		},
		{ immediate: true },
	);

	watch(
		() => displayedSettings.value.desktopStyle,
		(style) => {
			document.documentElement.dataset.uiDesktopStyle = style ?? DefaultDesktopStyle;
		},
		{ immediate: true },
	);

	watch(
		() => displayedSettings.value.wallpaper,
		(wallpaper) => {
			document.documentElement.dataset.uiWallpaper = wallpaper;
		},
		{ immediate: true },
	);

	watch(
		() => displayedSettings.value.windowThemeColor,
		(color) => {
			const meta = document.querySelector<HTMLMetaElement>('meta[name="theme-color"]');
			if (meta) meta.content = color ?? DefaultWindowThemeColor;
		},
		{ immediate: true },
	);
	watch(
		() => displayedSettings.value.dialogTitlebarSize,
		(size) => {
			document.documentElement.dataset.uiDialogTitlebarSize = size;
		},
		{ immediate: true },
	);

	watch(
		() => displayedSettings.value.locale,
		(language) => {
			locale.value = language;
			document.documentElement.lang = language;
		},
		{ immediate: true },
	);

	async function logout(): Promise<void> {
		if (signingOut.value) return;
		signingOut.value = true;
		try {
			await props.auth.logout();
		} catch (cause) {
			props.auth.reportFailure(cause);
		} finally {
			signingOut.value = false;
		}
	}
</script>

<template>
	<UiTooltipLayer />
	<LogNotices
		:log="log"
		:style="{
			'--ui-toast-compact-offset':
				signedIn && desktopReady
					? CompactWindowTitlebarHeights[settings.windowTitlebarSize] + 6 + 'px'
					: undefined,
		}"
	/>
	<UiTransition preset="fade" :appear="false">
		<AppStartup
			v-if="!loginVisible && !desktopReady"
			:motion-enabled="motionEnabled"
			:failure="desktopFailed ? 'desktop' : sessionUnavailable() ? 'session' : undefined"
			:retrying="checkingSession && auth.checking.value"
			@retry="retryStartup"
		/>
	</UiTransition>
	<AuthPage
		v-if="loginVisible"
		:auth="auth"
		:login-entries="loginEntries"
		:prelogin-pending="preloginPending()"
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
		v-model:preview-speed="previewSpeed"
		:plugins-ready="desktopPluginsReady()"
		:preferences="preferences"
		:auth="auth"
		:contributions="contributions"
		:log="log"
		:state="getState()"
		:plugin-statuses="getPluginStatuses()"
		:inventory="inventory"
		:startup-preview="loginVisible ? undefined : desktopPreview"
		:signing-out="signingOut"
		:window-launcher="windowLauncher"
		@ready="markDesktopReady"
		@logout="logout"
	/>
</template>
