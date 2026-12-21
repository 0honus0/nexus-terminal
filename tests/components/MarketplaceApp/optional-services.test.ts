import { flushPromises, mount } from '@vue/test-utils';
import { expect, it, vi } from 'vitest';
import { defineComponent, h, nextTick, onUnmounted, shallowRef, type Component } from 'vue';
import { PluginFrontendSource } from '../../../frontend/plugin/registry/plugin-source-api.js';
import { PluginFrontendsTopic, type PluginFrontend } from '../../../frontend/plugin/registry/registry-types.js';
import { LogApi } from '../../../frontend/system/log/log-api.js';
import { PluginRuntime, type PluginModuleApi } from '../../../frontend/plugin/runtime/plugin-browser-api.js';
import { AppLifecycle } from '../../../frontend/infra/lifecycle/page-lifecycle-api.js';
import { WindowLauncher } from '../../../frontend/desktop/window/window-launcher-api.js';

declare module 'nexus-terminal/browser' {
	interface PluginServicesApi {
		'test-panel': { panel: { component(): Component } };
	}
}

it('市场增删可选面板时保留已打开的页面，卸载组件后再释放提供方', async () => {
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
	const calls: string[] = [];
	const panel = shallowRef<Component>();
	const app = mount(() => h('main', [panel.value ? h(panel.value) : 'workspace']));
	const activate = vi.fn<PluginModuleApi['activate']>((ctx) => {
		ctx.use({ panel: ['test-panel', 'panel'] }, (scope) => {
			panel.value = scope.plugin.panel.component();
			return async () => {
				panel.value = undefined;
				await nextTick();
			};
		});
		ctx.self.readiness.set({ state: 'ready' });
	});
	const provider: PluginModuleApi = {
		activate(ctx) {
			const component = defineComponent({
				setup() {
					onUnmounted(() => calls.push('unmounted'));
					return () => h('aside', 'panel');
				},
			});
			ctx.provide('panel', { component: () => component });
			ctx.self.readiness.set({ state: 'ready' });
		},

		deactivate() {
			calls.push('deactivated');
		},
	};
	const source = new PluginFrontendSource({
		log,

		loadEntry: async (href) => (href.endsWith('/workspace.js') ? { activate } : provider),

		sync: (targets) => runtime.sync(targets),
	});
	const workspace = {
		pluginId: 'workspace',
		version: '1.0.0',
		dependsOn: {},
		optionalServices: { 'test-panel': '^1' },
		entryURL: '/api/registry/frontends/workspace/workspace.js',
		hasBackend: false,
	};
	const providerEntry = {
		pluginId: 'test-panel',
		version: '1.0.0',
		dependsOn: {},
		entryURL: '/api/registry/frontends/test-panel/panel.js',
		hasBackend: false,
	};
	let publish!: (installed: PluginFrontend[]) => void;
	try {
		source.connect(
			{
				subscribe(topic, schema, observer) {
					if (topic.name === PluginFrontendsTopic.name)
						publish = (value) => observer.updated(schema.parse(value));
					return () => {};
				},
			},
			vi.fn(),
		);
		publish([workspace]);
		await flushPromises();
		expect(activate).toHaveBeenCalledOnce();
		expect(app.text()).toBe('workspace');
		publish([workspace, { ...providerEntry, version: '2.0.0' }]);
		await flushPromises();
		expect(app.text()).toBe('workspace');
		publish([workspace, providerEntry]);
		await flushPromises();
		expect(app.text()).toBe('panel');
		publish([workspace]);
		await flushPromises();
		expect(app.text()).toBe('workspace');
		expect(calls).toEqual(['deactivated', 'unmounted', 'deactivated']);
		publish([providerEntry, workspace]);
		await flushPromises();
		expect(app.text()).toBe('panel');
		expect(activate).toHaveBeenCalledOnce();
		expect(log.history.entries.value).toEqual([]);
	} finally {
		await runtime.close();
		app.unmount();
		page.abort();
	}
});
