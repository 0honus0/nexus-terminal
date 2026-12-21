import type { BindApplication } from '../../hostapi/app-api.js';
import { Store } from '@lucide/vue';
import { h, computed, nextTick, onScopeDispose, ref } from 'vue';
import { resolveApplicationLabel } from '../../plugin/runtime/plugin-browser-api.js';
import MarketplaceApp from './MarketplaceApp.vue';
import MarketplaceBlockedWindow from './MarketplaceBlockedWindow.vue';
import MarketplaceTile from './MarketplaceTile.vue';
import { MarketplaceDesktopApi } from './marketplace-desktop-service.js';

const bind: BindApplication = (
	{ desktop, inventory, previewCount, icons: pluginIcons, blocked: blockedPlugins, hostVersion, builtins, key },
	register,
	{ app, host: { plugins, i18n } },
) => {
	const { log } = app;
	const { t, locale } = i18n.global;
	const { contributions } = plugins;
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
	const marketplace = new MarketplaceDesktopApi(request.signal, app.http, log);
	const marketplaceWindow = ref<InstanceType<typeof MarketplaceApp>>();
	const { installed, loading, dependencyBlocks } = inventory;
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
		if (!inventory.primaryBlock(pluginId) || !open(key)) return;
		await nextTick();
		const block = inventory.primaryBlock(pluginId);
		if (block) marketplaceWindow.value?.openDependency(block.pluginId);
	}

	onScopeDispose(() => request.abort());
	onScopeDispose(marketplace.connect(app.state));

	register({
		label: () => t('marketplace.title'),

		description: () => t('marketplace.description'),

		icon: Store,
		scrollMode: 'window',
		color: 'var(--ui-app-rose)',

		tile({ size, open }) {
			return h(MarketplaceTile, {
				size,
				open,
				count: installed.value?.length ?? previewCount,
				loading: loading.value,
			});
		},

		window({ minimized, openApplication }) {
			return h(MarketplaceApp, {
				ref: marketplaceWindow,
				installed: installed.value,
				dependencyBlocks: dependencyBlocks.value,
				loading: loading.value,
				api: marketplace,
				applications: marketplaceApplications.value,
				pluginStatuses: plugins.statuses,
				builtins: marketplaceBuiltins.value,

				openConfigurationApplication: (key: string) => openApplication(key)?.pluginView?.scope.signal,

				onOpenApplication: openApplication,
				onShowApplication: showApplication,
				minimized,
				log,

				onRefresh: () => inventory.refresh(),
			});
		},

		recovery: {
			open: recoverDependency,

			window({ pluginId, openApplication }) {
				return h(MarketplaceBlockedWindow, {
					inventory,
					pluginId,

					onRecover: (id: string) => recoverDependency(id, openApplication),
				});
			},
		},
	});
};

export default bind;
