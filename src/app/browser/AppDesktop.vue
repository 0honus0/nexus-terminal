<script setup lang="ts">
	import { version as hostVersion } from '../../../package.json';
	import type { WindowLauncher } from '../../window/browser/window-plugin-api.js';
	import { Archive, Logs, Puzzle, Settings, Store } from '@lucide/vue';
	import { computed, nextTick, onMounted, onScopeDispose, ref, shallowRef, watch, watchPostEffect } from 'vue';
	import { useI18n } from 'vue-i18n';
	import type { StateClient } from '../../state/browser/state-api.js';
	import { BackupApi, BackupApp, BackupTile } from '../../backup/browser/backup-api.js';
	import { DesktopApi, DesktopShell, type DesktopApplication } from '../../desktop/browser/desktop-api.js';
	import { LogApp, LogTile } from '../../log/browser/log-history-api.js';
	import type { LogApi } from '../../log/browser/log-api.js';
	import {
		MarketplaceApp,
		MarketplaceDesktopApi,
		MarketplaceTile,
		marketplaceDependencyBlocks,
		marketplaceInstalledName,
	} from '../../marketplace/browser/marketplace-desktop-api.js';
	import { readMarketplaceInstalled } from '../../marketplace/browser/marketplace-frontend-api.js';
	import type { MarketplacePlugin } from '../../marketplace/marketplace-types.js';
	import {
		contributionPluginId,
		resolveApplicationLabel,
		resolvePluginIconAppearance,
		type PluginContributionList,
	} from '../../plugin/plugin-api.browser.js';
	import type { PluginRuntimeInfo } from '../../plugin/plugin-state-types.js';
	import { SettingsApp, SettingsTile } from '../../settings/browser/settings-api.js';
	import type { SettingsPreferencesApi } from '../../settings/browser/settings-preferences-api.js';
	import { CompactWindowTitlebarHeights, WindowTitlebarHeights } from '../../settings/settings-types.js';
	import type { AuthApi } from '../../auth/browser/auth-api.js';
	import { UiButton, UiEmptyState } from '../../ui/browser/ui-components-api.js';
	import { saveDesktopPreview, type DesktopPreview } from './desktop-preview.js';

	const {
		contributions,
		log,
		signingOut,
		state,
		pluginRuntime,
		pluginsReady,
		initialInstalled,
		startupPreview,
		preferences,
		auth,
		windowLauncher,
	} = defineProps<{
		contributions: PluginContributionList;
		log: LogApi;
		signingOut: boolean;
		state?: Pick<StateClient, 'subscribe'>;
		pluginRuntime?: ReadonlyMap<string, PluginRuntimeInfo>;
		pluginsReady: boolean;
		initialInstalled?: Promise<readonly MarketplacePlugin[] | undefined>;
		startupPreview?: DesktopPreview;
		preferences: SettingsPreferencesApi;
		auth: AuthApi;
		windowLauncher: Pick<WindowLauncher, 'attach'>;
	}>();
	const emit = defineEmits<{ ready: []; logout: [] }>();
	const previewSpeed = defineModel<number>('previewSpeed');
	const settings = preferences.value;
	const { t, locale } = useI18n({ useScope: 'global' });
	const desktop = new DesktopApi(log);
	const preview = desktop.hasSavedLayout ? startupPreview : undefined;
	const backup = new BackupApi();
	const builtins: readonly (DesktopApplication & { description: () => string })[] = [
		{
			key: 'builtin:marketplace',

			label: () => t('market'),

			description: () => t('marketDescription'),

			icon: Store,
			scrollMode: 'window',
			scrollbarGutter: 'stable',
			color: 'var(--ui-app-rose)',
		},
		{
			key: 'builtin:settings',

			label: () => t('settings'),

			description: () => t('settingsDescription'),

			icon: Settings,
			color: 'var(--ui-app-slate)',
		},
		{
			key: 'builtin:log',

			label: () => t('logViewer.title'),

			description: () => t('logViewer.description'),

			icon: Logs,
			color: 'var(--ui-app-cyan)',
		},
		{
			key: 'builtin:backup',

			label: () => t('backup.title'),

			description: () => t('backup.description'),

			icon: Archive,
			color: 'var(--ui-app-amber)',

			get size() {
				return { width: 680, height: 448 + WindowTitlebarHeights[settings.value.windowTitlebarSize] };
			},
		},
	];
	const marketplaceBuiltins = computed(() =>
		builtins.map((application) => ({
			key: application.key,
			label: application.label(),
			icon: application.icon,
			version: hostVersion,
			visible: desktop.isTileVisible(application.key),
			description: application.description(),
		})),
	);

	const request = new AbortController();
	const marketplace = new MarketplaceDesktopApi(request.signal, log);
	const marketplaceWindow = ref<InstanceType<typeof MarketplaceApp>>();
	const installed = shallowRef<readonly MarketplacePlugin[]>();
	const installedById = computed(
		() => installed.value && new Map(installed.value.map((item) => [item.pluginId, item])),
	);
	const dependencyBlocks = computed(() => marketplaceDependencyBlocks(installedById.value ?? new Map()));
	const blockedPlugins = computed(() => new Set(dependencyBlocks.value.keys()));
	const contributedPluginIds = computed(() => new Set(contributions.value.map(({ context }) => context.self.id)));
	const pluginIcons = computed(
		() =>
			new Map(
				(installed.value ?? preview?.plugins)?.flatMap(({ pluginId, icon }) => {
					const appearance = resolvePluginIconAppearance(icon);
					return appearance ? [[pluginId, appearance] as const] : [];
				}),
			),
	);
	const currentPreview = computed<DesktopPreview | undefined>(() => {
		const records = installed.value;
		if (!records) return;
		return {
			count: records.length,
			plugins: records
				.filter(({ pluginId, enabled }) => enabled && !blockedPlugins.value.has(pluginId))
				.map(({ pluginId, icon, displayName, localizedNames }) => ({
					pluginId,
					icon,
					displayName,
					localizedNames,
				})),
		};
	});
	const pendingPluginNames = computed(
		() =>
			new Map(
				preview &&
					(currentPreview.value ?? preview).plugins.map(
						(item) => [item.pluginId, marketplaceInstalledName(item, locale.value)] as const,
					),
			),
	);

	const marketplaceApplications = computed(() =>
		contributions.value.flatMap((entry) =>
			entry.kind === 'applications'
				? [
						{
							key: entry.key,
							id: entry.id,
							pluginId: entry.context.self.id,
							label: resolveApplicationLabel(entry.label, locale.value),
							icon: pluginIcons.value.get(entry.context.self.id)?.component ?? entry.icon,
							visible: desktop.isTileVisible(entry.key),
							tileSize: entry.defaultTileSize && {
								w: entry.defaultTileSize.columns,
								h: entry.defaultTileSize.rows,
							},
							readiness: entry.context.self.readiness.value,
						},
					]
				: [],
		),
	);

	function showApplication(key: string, visible: boolean): void {
		const builtin = builtins.find((item) => item.key === key);
		if (builtin) {
			desktop.setTileVisible(key, builtin.label(), visible, builtin.tileSize);
			return;
		}
		const application = marketplaceApplications.value.find((item) => item.key === key);
		if (application && !blockedPlugins.value.has(application.pluginId))
			desktop.setTileVisible(key, application.label, visible, application.tileSize);
	}

	function dependencyMessage(pluginId: string): string {
		const block = dependencyBlocks.value.get(pluginId)?.[0];
		if (!block) return t('marketplace.status.blocked');
		const dependency = installedById.value?.get(block.pluginId);
		const name = dependency ? marketplaceInstalledName(dependency, locale.value) : block.pluginId;
		return t('marketplace.dependency.' + block.reason, { name });
	}

	async function recoverDependency(pluginId: string, open: (key: string) => unknown): Promise<void> {
		if (!dependencyBlocks.value.has(pluginId) || !open('builtin:marketplace')) return;
		await nextTick();
		const block = dependencyBlocks.value.get(pluginId)?.[0];
		if (block) marketplaceWindow.value?.openDependency(block.pluginId);
	}

	const loading = ref(false);
	const initialReadSettled = ref(false);
	const initialReadDeadline = AbortSignal.timeout(5_000);
	const startupSettled = computed(() => pluginsReady && initialReadSettled.value);
	const ready = computed(() => !!preview || startupSettled.value);
	let installedRead: AbortController | undefined;

	watchPostEffect(() => {
		if (ready.value) emit('ready');
	});
	watch(
		[startupSettled, currentPreview],
		([settled, current]) => {
			if (settled && current) saveDesktopPreview(current);
		},
		{ flush: 'post' },
	);
	watch([startupSettled, installedById], ([isReady, records]) => {
		if (!isReady || !records) return;
		const contributing = contributedPluginIds.value;
		const blocked = blockedPlugins.value;
		desktop.pruneTiles((key) => {
			const pluginId = contributionPluginId(key);
			if (pluginId === undefined) return;
			if (blocked.has(pluginId)) return 'disabled';
			if (contributing.has(pluginId)) return;
			const record = records.get(pluginId);
			if (!record) return 'uninstalled';
			if (!record.enabled) return 'disabled';
		});
	});
	watch(contributedPluginIds, (current, previous) => {
		const records = installedById.value;
		// 清单可以先于前端撤销到达。撤销后再读取一次，确认当前的安装状态。
		if (
			startupSettled.value &&
			records &&
			[...previous].some((id) => !current.has(id) && records.get(id)?.enabled !== true)
		)
			void refreshMarketplace();
	});
	onScopeDispose(() => request.abort());
	watch(
		() => state,
		(client, _, onCleanup) => {
			if (client) onCleanup(marketplace.connect(client));
		},
		{ immediate: true },
	);
	watch(marketplace.operations, (operations, previous) => {
		const previousById = new Map(previous.map((operation) => [operation.id, operation]));
		if (
			operations.some(({ id, state, change, committed }) => {
				const prior = previousById.get(id);
				if ((state === 'succeeded' || state === 'failed') && prior?.state !== state) return true;
				return (
					committed && !prior?.committed && (change.action === 'set-enabled' || change.action === 'uninstall')
				);
			})
		)
			void refreshMarketplace();
	});
	onMounted(() => {
		void refreshMarketplace(initialInstalled);
	});

	async function refreshMarketplace(initial?: Promise<readonly MarketplacePlugin[] | undefined>): Promise<void> {
		if (request.signal.aborted) return;

		// 多个插件连续完成时，以最后一次读取为准。
		installedRead?.abort();
		const read = new AbortController();
		installedRead = read;
		const signal = AbortSignal.any([request.signal, read.signal]);
		loading.value = true;

		try {
			const readSignal = initialReadSettled.value ? signal : AbortSignal.any([signal, initialReadDeadline]);
			const items = await (initial ?? readMarketplaceInstalled(readSignal));
			if (items && !readSignal.aborted) installed.value = items;
		} catch {
			if (!signal.aborted)
				log.report({ source: 'marketplace', level: 'warn', code: 'MARKETPLACE_PLUGINS_READ_FAILED' });
		} finally {
			if (installedRead === read) {
				installedRead = undefined;
				loading.value = false;
				if (!request.signal.aborted) initialReadSettled.value = true;
			}
		}
	}
</script>

<template>
	<DesktopShell
		v-if="ready"
		:desktop="desktop"
		:builtins="builtins"
		:contributions="contributions"
		:blocked-plugins="blockedPlugins"
		:plugin-icons="pluginIcons"
		:pending-plugin-names="pendingPluginNames"
		:inventory-settled="initialReadSettled"
		:log="log"
		:escape-action="settings.escapeAction"
		:window-launcher="windowLauncher"
		@blocked-application="recoverDependency"
		:style="{
			'--ui-window-titlebar-height': WindowTitlebarHeights[settings.windowTitlebarSize] + 'px',
			'--ui-compact-window-titlebar-height': CompactWindowTitlebarHeights[settings.windowTitlebarSize] + 'px',
		}"
	>
		<template #tile="{ application, size, open }">
			<MarketplaceTile
				v-if="application.key === 'builtin:marketplace'"
				:size="size"
				:open="open"
				:count="installed?.length ?? preview?.count"
				:loading="loading"
			/>
			<SettingsTile
				v-else-if="application.key === 'builtin:settings'"
				:size="size"
				:open="open"
				:theme="settings.theme"
			/>
			<LogTile v-else-if="application.key === 'builtin:log'" :size="size" :open="open" :history="log.history" />
			<BackupTile v-else-if="application.key === 'builtin:backup'" :size="size" :open="open" />
		</template>

		<template #blocked-window="{ application, openApplication }">
			<UiEmptyState
				v-if="application.plugin"
				class="dependency-blocked-window"
				:icon="Puzzle"
				:title="dependencyMessage(application.plugin.context.self.id)"
			>
				<UiButton
					appearance="soft"
					tone="primary"
					@click="recoverDependency(application.plugin!.context.self.id, openApplication)"
				>
					{{
						t(
							'marketplace.dependency.action.' +
								(dependencyBlocks.get(application.plugin.context.self.id)?.[0]?.reason ?? 'disabled'),
						)
					}}
				</UiButton>
			</UiEmptyState>
		</template>

		<template #window="{ application, minimized, openApplication }">
			<LogApp v-if="application.key === 'builtin:log'" :history="log.history" :minimized="minimized" />
			<SettingsApp
				v-else-if="application.key === 'builtin:settings'"
				v-model:preview-speed="previewSpeed"
				:preferences="preferences"
				:auth="auth"
				:log="log"
				:minimized="minimized"
				:signing-out="signingOut"
				@logout="emit('logout')"
			/>
			<BackupApp v-else-if="application.key === 'builtin:backup'" :api="backup" :log="log" :state="state" />
			<MarketplaceApp
				v-else-if="application.key === 'builtin:marketplace'"
				ref="marketplaceWindow"
				:installed="installed"
				:dependency-blocks="dependencyBlocks"
				:loading="loading"
				:api="marketplace"
				:applications="marketplaceApplications"
				:plugin-runtime="pluginRuntime"
				:builtins="marketplaceBuiltins"
				:open-configuration-application="(key) => openApplication(key)?.pluginView?.scope.signal"
				@open-application="openApplication"
				@show-application="showApplication"
				:minimized="minimized"
				:log="log"
				@refresh="refreshMarketplace"
			/>
		</template>
	</DesktopShell>
</template>

<style scoped>
	.dependency-blocked-window {
		min-block-size: 100%;
	}
	.dependency-blocked-window :deep(h3) {
		overflow-wrap: anywhere;
	}
</style>
