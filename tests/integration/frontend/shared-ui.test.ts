import { mount } from '@vue/test-utils';
import { expect, it, vi } from 'vitest';
import { defineComponent, h, nextTick, onUnmounted, shallowRef, type Component } from 'vue';
import { AppLifecycle } from '../../../frontend/shell/startup/app-lifecycle-api.js';
import { LogApi } from '../../../frontend/platform/log/log-api.js';
import { PluginViewScope } from '../../../frontend/plugin/runtime/plugin-view-api.js';
import {
	PluginRuntime,
	type BrowserPluginTarget,
	type PluginContextApi,
	type PluginModuleApi,
} from '../../../frontend/plugin/runtime/plugin-browser-api.js';
import { UiBadge } from '../../../frontend/plugin/sdk/ui-api.js';
import { WindowLauncher } from '../../../frontend/shell/window/window-plugin-api.js';

type VersionBadge = Component<{ version: string }>;

declare module 'nexus-terminal/browser' {
	interface PluginServicesApi {
		'@test/shared-ui': { components: { getVersionBadge(): VersionBadge } };
	}
}

it('按清单替换共享控件，停用时释放组件，版本不匹配时保持未绑定', async () => {
	const page = new AbortController();
	const log = new LogApi({ write: vi.fn() });
	const runtime = new PluginRuntime({
		services: {
			lifecycle: new AppLifecycle(window, page.signal),
			log,

			state: () => undefined,

			windows: new WindowLauncher(),
		},
	});
	const unmounted = vi.fn();
	const initial = defineComponent({
		props: { version: { type: String, required: true } },

		setup(props) {
			onUnmounted(unmounted);
			return () => h(UiBadge, { tone: 'neutral' }, () => props.version);
		},
	});
	const updated = defineComponent({
		props: { version: { type: String, required: true } },

		setup(props) {
			onUnmounted(unmounted);
			return () => h(UiBadge, { tone: 'primary' }, () => props.version);
		},
	});
	const provider: BrowserPluginTarget = {
		id: '@test/shared-ui',
		version: '1.0.0',
		enabled: true,
		dependsOn: {},

		load: async () => ({
			stylesheet: '/fixtures/test-ui.css',

			activate(ctx: PluginContextApi) {
				ctx.provide('components', { getVersionBadge: () => initial });
				ctx.self.readiness.set({ state: 'ready' });
			},
		}),
	};
	const upgrade: BrowserPluginTarget = {
		...provider,
		version: '1.1.0',

		load: async () => ({
			stylesheet: '/fixtures/test-ui.css',

			activate(ctx: PluginContextApi) {
				ctx.provide('components', { getVersionBadge: () => updated });
				ctx.self.readiness.set({ state: 'ready' });
			},
		}),
	};
	const activate = vi.fn<PluginModuleApi['activate']>((ctx) => {
		const badge = shallowRef<VersionBadge>();
		ctx.use({ ui: ['@test/shared-ui', 'components'] }, (scope) => {
			badge.value = scope.plugin.ui.getVersionBadge();
			scope.onDispose(async () => {
				badge.value = undefined;
				await nextTick();
			});
		});
		ctx.contribute({
			applications: [
				{
					id: 'catalog',
					label: 'Catalog',

					component: () => (badge.value ? h(badge.value, { version: '3.2.1' }) : null),
				},
			],
		});
		ctx.self.readiness.set({ state: 'ready' });
	});
	const consumer: BrowserPluginTarget = {
		id: '@test/catalog',
		version: '3.2.1',
		enabled: true,
		dependsOn: { '@test/shared-ui': '^1.0.0' },

		load: async () => ({ activate }),
	};
	try {
		const styles = () => document.head.querySelectorAll('link[rel="stylesheet"][href="/fixtures/test-ui.css"]');

		await runtime.sync([consumer, provider]);
		expect(styles()).toHaveLength(1);
		const entry = runtime.contributions.value[0];
		if (entry?.kind !== 'applications') throw new Error('Missing application');
		const view = new PluginViewScope(entry, log, vi.fn());
		const app = mount(entry.component, { props: { context: entry.context, view: view.api } });
		try {
			const badge = '[data-ui="badge"]';
			expect(app.get(badge).text()).toBe('3.2.1');
			expect(app.get(badge).attributes('data-tone')).toBe('neutral');

			await runtime.sync([consumer, upgrade]);
			expect(styles()).toHaveLength(1);
			await nextTick();
			expect(app.get(badge).attributes('data-tone')).toBe('primary');
			expect(unmounted).toHaveBeenCalledTimes(1);

			await runtime.sync([consumer, { ...upgrade, enabled: false }]);
			expect(styles()).toHaveLength(0);
			expect(app.find(badge).exists()).toBe(false);
			expect(unmounted).toHaveBeenCalledTimes(2);

			await runtime.sync([consumer, { ...upgrade, version: '2.0.0' }]);
			await nextTick();
			expect(app.find(badge).exists()).toBe(false);

			await runtime.sync([consumer, upgrade]);
			expect(styles()).toHaveLength(1);
			await nextTick();
			expect(app.get(badge).text()).toBe('3.2.1');
			expect(activate).toHaveBeenCalledOnce();
			expect(log.history.entries.value).toEqual([]);
		} finally {
			app.unmount();
			await view.close();
		}
	} finally {
		await runtime.close();
		page.abort();
	}
});
