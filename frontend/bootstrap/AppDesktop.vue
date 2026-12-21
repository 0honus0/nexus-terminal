<script setup lang="ts">
	import { hostVersion, useAppContext } from './context.js';
	import { computed, watch, watchPostEffect } from 'vue';
	import { useI18n } from 'vue-i18n';
	import type { PluginInventoryApi } from '../plugin/registry/plugin-inventory-api.js';
	import { installedPluginName } from '../plugin/registry/plugin-label-api.js';
	import { DesktopApi, DesktopHome } from '../desktop/home/desktop-api.js';
	import { resolvePluginIconAppearance } from '../plugin/runtime/plugin-browser-api.js';
	import { PluginStatus } from '../plugin/services/plugin-state-types.js';
	import { CompactWindowTitlebarHeights, WindowTitlebarHeights } from '../system/preferences/settings-types.js';
	import type { DesktopLayoutSnapshot } from '../system/layout/desktop-layout-types.js';
	import { pruneDesktopPlugins } from './desktop-plugins.js';
	import { saveDesktopPreview, type DesktopPreview } from './desktop-preview.js';

	const { inventory, initialLayout, startupPreview } = defineProps<{
		inventory: PluginInventoryApi;
		initialLayout: DesktopLayoutSnapshot | null;
		startupPreview?: DesktopPreview;
	}>();
	const emit = defineEmits<{ ready: [] }>();
	const { plugins, preferences, log, session, windows, applications } = useAppContext();
	const { contributions } = plugins;
	const { locale } = useI18n({ useScope: 'global' });
	const settings = preferences.value;
	const { installed, byId: installedById, initialReadSettled } = inventory;
	const desktop = new DesktopApi(log, preferences, initialLayout);
	const preview = desktop.hasSavedLayout ? startupPreview : undefined;
	const blockedPlugins = computed<ReadonlySet<string>>((previous) => {
		const blocked = new Set<string>();
		for (const [id, info] of plugins.statuses) {
			if (info.status === PluginStatus.Blocked) blocked.add(id);
		}
		// 其余状态变化不需要重建窗口的依赖视图。
		return previous?.size === blocked.size && [...blocked].every((id) => previous.has(id)) ? previous : blocked;
	});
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
					const status = plugins.statuses.get(pluginId)?.status;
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
							const info = plugins.statuses.get(pluginId);
							return !info || (info.status === PluginStatus.Starting && !info.activated);
						})
						.map((item) => [item.pluginId, installedPluginName(item, locale.value)] as const),
			),
	);

	const startupSettled = computed(() => session.desktopPluginsReady && initialReadSettled.value);
	const ready = computed(() => !!preview || startupSettled.value);
	const { keys, builtins, entries, recovery } = applications.bind({
		desktop,
		inventory,
		previewCount: preview?.count,
		icons: pluginIcons,
		blocked: blockedPlugins,
		hostVersion,
	});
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
		[startupSettled, installedById, () => plugins.statuses, preferences.initialized],
		([isReady, records, states]) => {
			if (!isReady || !records) return;
			pruneDesktopPlugins(desktop, states, new Set(contributions.value.map(({ key }) => key)));
		},
		{ immediate: true },
	);
</script>
<template>
	<DesktopHome
		v-if="ready"
		:desktop="desktop"
		:builtin-keys="keys"
		:builtins="builtins"
		:contributions="plugins.contributions"
		:blocked-plugins="blockedPlugins"
		:plugin-icons="pluginIcons"
		:pending-plugin-names="pendingPluginNames"
		:inventory-settled="initialReadSettled"
		:log="log"
		:escape-action="settings.escapeAction"
		:window-launcher="windows"
		@blocked-application="recovery?.open"
		:style="{
			'--ui-window-titlebar-height': WindowTitlebarHeights[settings.windowTitlebarSize] + 'px',
			'--ui-compact-window-titlebar-height': CompactWindowTitlebarHeights[settings.windowTitlebarSize] + 'px',
		}"
	>
		<template #tile="{ application, size, open }">
			<component :is="entries.get(application.key)?.tile" :size="size" :open="open" />
		</template>
		<template #blocked-window="{ application, openApplication }">
			<component
				v-if="recovery && application.plugin"
				:is="recovery.window"
				:pluginId="application.plugin.context.self.id"
				:openApplication="openApplication"
			/>
		</template>
		<template #window="{ application, minimized, openApplication }">
			<component
				:is="entries.get(application.key)?.window"
				:minimized="minimized"
				:openApplication="openApplication"
			/>
		</template>
	</DesktopHome>
</template>
