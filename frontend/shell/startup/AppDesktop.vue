<script setup lang="ts">
	import { version as hostVersion } from '../../../package.json';
	import type { WindowLauncher } from '../window/window-plugin-api.js';
	import type { WindowApplication } from '../window/window-api.js';
	import { Archive, Logs, Settings, Store } from '@lucide/vue';
	import { computed, nextTick, onScopeDispose, ref, watch, watchPostEffect } from 'vue';
	import { useI18n } from 'vue-i18n';
	import type { StateClient } from '../../platform/state/state-api.js';
	import { BackupApi, BackupApp, BackupTile } from '../../app/backup/backup-api.js';
	import { DesktopApi, DesktopShell } from '../desktop/desktop-api.js';
	import { LogApp, LogTile } from '../../app/log/log-history-api.js';
	import type { LogApi } from '../../platform/log/log-api.js';
	import {
		MarketplaceApp,
		MarketplaceBlockedWindow,
		MarketplaceDesktopApi,
		MarketplaceTile,
		marketplaceInstalledName,
	} from '../../app/marketplace/marketplace-desktop-api.js';
	import {
		useMarketplaceInventoryUpdates,
		type MarketplaceInventoryApi,
	} from '../../app/marketplace/marketplace-inventory-api.js';
	import {
		resolveApplicationLabel,
		resolvePluginIconAppearance,
		type PluginContributionList,
	} from '../../plugin/runtime/plugin-browser-api.js';
	import { PluginStatus } from '../../plugin/runtime/plugin-state-types.js';
	import type { PluginStatuses } from '../../plugin/runtime/plugin-status-api.js';
	import { SettingsApp, SettingsTile } from '../../app/settings/settings-api.js';
	import type { SettingsPreferencesApi } from '../../app/settings/settings-preferences-api.js';
	import { CompactWindowTitlebarHeights, WindowTitlebarHeights } from '../../app/settings/settings-types.js';
	import type { AuthApi } from '../../platform/auth/auth-api.js';

	import type { DesktopLayoutSnapshot } from '../layout/desktop-layout-types.js';
	import { pruneDesktopPlugins } from './desktop-plugins.js';
	import { saveDesktopPreview, type DesktopPreview } from './desktop-preview.js';

	const {
		contributions,
		log,
		signingOut,
		state,
		pluginStatuses,
		pluginsReady,
		inventory,
		initialLayout,
		startupPreview,
		preferences,
		auth,
		windowLauncher,
	} = defineProps<{
		contributions: PluginContributionList;
		log: LogApi;
		signingOut: boolean;
		state?: Pick<StateClient, 'subscribe'>;
		pluginStatuses: PluginStatuses;
		pluginsReady: boolean;
		inventory: MarketplaceInventoryApi;
		initialLayout: DesktopLayoutSnapshot | null;
		startupPreview?: DesktopPreview;
		preferences: SettingsPreferencesApi;
		auth: AuthApi;
		windowLauncher: Pick<WindowLauncher, 'attach'>;
	}>();
	const emit = defineEmits<{ ready: []; logout: [] }>();
	const previewSpeed = defineModel<number>('previewSpeed');
	const settings = preferences.value;
	const { t, locale } = useI18n({ useScope: 'global' });
	const desktop = new DesktopApi(log, preferences, initialLayout);
	const preview = desktop.hasSavedLayout ? startupPreview : undefined;
	const backup = new BackupApi();
	const builtins: readonly (WindowApplication & { description: () => string })[] = [
		{
			key: 'builtin:marketplace',

			label: () => t('marketplace.title'),

			description: () => t('marketplace.description'),

			icon: Store,
			scrollMode: 'window',
			color: 'var(--ui-app-rose)',
		},
		{
			key: 'builtin:settings',

			label: () => t('settings.title'),

			description: () => t('settings.description'),

			icon: Settings,
			color: 'var(--ui-app-violet)',
			minWidth: 400,
			scrollMode: 'content',

			get size() {
				return { width: 820, height: 524 + WindowTitlebarHeights[settings.value.windowTitlebarSize] };
			},
		},
		{
			key: 'builtin:log',

			label: () => t('logViewer.title'),

			description: () => t('logViewer.description'),

			icon: Logs,
			scrollMode: 'content',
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
			color: application.color,
			version: hostVersion,
			visible: desktop.isTileVisible(application.key),
			description: application.description(),
		})),
	);

	const request = new AbortController();
	const marketplace = new MarketplaceDesktopApi(request.signal, log);
	const marketplaceWindow = ref<InstanceType<typeof MarketplaceApp>>();
	const { installed, byId: installedById, loading, initialReadSettled, dependencyBlocks } = inventory;
	const blockedPlugins = computed<ReadonlySet<string>>((previous) => {
		const blocked = new Set<string>();
		for (const [id, info] of pluginStatuses) {
			if (info.status === PluginStatus.Blocked) blocked.add(id);
		}
		// 其余状态变化不需要重建窗口的依赖视图。
		return previous?.size === blocked.size && [...blocked].every((id) => previous.has(id)) ? previous : blocked;
	});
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
				.filter(({ pluginId }) => {
					const status = pluginStatuses.get(pluginId)?.status;
					return status !== PluginStatus.Disabled && status !== PluginStatus.Blocked;
				})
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
					(currentPreview.value ?? preview).plugins
						.filter(({ pluginId }) => {
							// 桌面在首次清单返回前尚不能显示真实入口，保留原位预览。
							if (!initialReadSettled.value) return true;
							const info = pluginStatuses.get(pluginId);
							return !info || (info.status === PluginStatus.Starting && !info.activated);
						})
						.map((item) => [item.pluginId, marketplaceInstalledName(item, locale.value)] as const),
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
						},
					]
				: [],
		),
	);

	function showApplication(key: string, visible: boolean): void {
		const builtin = builtins.find((item) => item.key === key);
		if (builtin) {
			desktop.setTileVisible(key, visible);
			return;
		}
		const application = marketplaceApplications.value.find((item) => item.key === key);
		if (application && !blockedPlugins.value.has(application.pluginId)) desktop.setTileVisible(key, visible);
	}

	async function recoverDependency(pluginId: string, open: (key: string) => unknown): Promise<void> {
		if (!inventory.primaryBlock(pluginId) || !open('builtin:marketplace')) return;
		await nextTick();
		const block = inventory.primaryBlock(pluginId);
		if (block) marketplaceWindow.value?.openDependency(block.pluginId);
	}

	const startupSettled = computed(() => pluginsReady && initialReadSettled.value);
	const ready = computed(() => !!preview || startupSettled.value);
	useMarketplaceInventoryUpdates(inventory, marketplace.operations, contributedPluginIds, startupSettled);

	watchPostEffect(() => {
		if (ready.value) emit('ready');
	});
	watch(
		[startupSettled, currentPreview],
		([settled, current]) => {
			if (settled && current) saveDesktopPreview(current);
		},
		{ flush: 'post', immediate: true },
	);
	watch(
		[startupSettled, installedById, () => pluginStatuses, preferences.initialized],
		([isReady, records, states]) => {
			if (!isReady || !records) return;
			pruneDesktopPlugins(desktop, states, new Set(contributions.value.map(({ key }) => key)));
		},
		{ immediate: true },
	);
	onScopeDispose(() => request.abort());
	watch(
		() => state,
		(client, _, onCleanup) => {
			if (client) onCleanup(marketplace.connect(client));
		},
		{ immediate: true },
	);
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
			<MarketplaceBlockedWindow
				v-if="application.plugin"
				:inventory="inventory"
				:plugin-id="application.plugin.context.self.id"
				@recover="recoverDependency($event, openApplication)"
			/>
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
				:plugin-statuses="pluginStatuses"
				:builtins="marketplaceBuiltins"
				:open-configuration-application="(key) => openApplication(key)?.pluginView?.scope.signal"
				@open-application="openApplication"
				@show-application="showApplication"
				:minimized="minimized"
				:log="log"
				@refresh="inventory.refresh()"
			/>
		</template>
	</DesktopShell>
</template>
