import { flushPromises, mount } from '@vue/test-utils';
import { markRaw } from 'vue';
import { createI18n } from 'vue-i18n';
import type { UiDialog } from '../../../frontend/ui/ui-components-api.js';
import { expect, it, vi } from 'vitest';
import { appMessages } from '../../../frontend/shell/startup/app-messages.js';
import { MarketplaceInventoryApi } from '../../../frontend/app/marketplace/marketplace-inventory-api.js';
import {
	MarketplaceApp,
	MarketplaceDesktopApi,
	MarketplaceBlockedWindow,
} from '../../../frontend/app/marketplace/marketplace-desktop-api.js';
import MarketplacePluginDialog from '../../../frontend/app/marketplace/MarketplacePluginDialog.vue';
import { MarketplaceInstallPlanSchema } from '../../../frontend/app/marketplace/marketplace-install-types.js';

const repository = {
	id: '00000000-0000-4000-8000-000000000001',
	label: 'Fixture',
	url: 'https://fixture.example/catalog',
	official: false,
};

function render() {
	const report = vi.fn();
	const api = markRaw(new MarketplaceDesktopApi(new AbortController().signal, { report }));
	const refresh = vi.spyOn(api, 'refreshCatalog').mockResolvedValue();
	vi.spyOn(api, 'readRetained').mockResolvedValue([]);
	vi.spyOn(api, 'readAttempts').mockResolvedValue([]);
	vi.spyOn(api, 'readOperations').mockResolvedValue([]);
	vi.spyOn(api, 'readCleanup').mockResolvedValue();
	const wrapper = mount(MarketplaceApp, {
		props: {
			api,
			minimized: false,
			installed: [],
			loading: false,
			dependencyBlocks: new Map(),
			applications: [],
			builtins: [],
			log: { report },

			openConfigurationApplication: () => undefined,
		},
		global: {
			plugins: [createI18n({ legacy: false, locale: 'en', messages: appMessages })],
			stubs: { MarketplacePluginDialog: true, UiDialog: true },
		},
	});
	return { wrapper, api, refresh, report };
}

it('切换市场页只复位最近的滚动容器，不要求窗口使用特定类名', async () => {
	const { wrapper } = render();
	const outer = document.createElement('section');
	const viewport = document.createElement('div');
	outer.style.overflow = viewport.style.overflow = 'auto';
	outer.scrollTo = vi.fn();
	viewport.scrollTo = vi.fn();
	document.body.append(outer);
	outer.append(viewport);
	viewport.append(wrapper.element);
	try {
		await wrapper.findAll('.marketplace-nav__item')[1].trigger('click');
		expect(viewport.scrollTo).toHaveBeenCalledExactlyOnceWith(0, 0);
		expect(outer.scrollTo).not.toHaveBeenCalled();
	} finally {
		wrapper.unmount();
		outer.remove();
	}
});

it.each(['discover', 'closed', 'response-lost'] as const)('仓库提交完成时只刷新仍打开的市场窗口 (%s)', async (view) => {
	const { wrapper, api, refresh, report } = render();
	const saving = Promise.withResolvers<typeof repository>();
	const save = vi.spyOn(api, 'saveRepository').mockReturnValue(saving.promise);
	try {
		await flushPromises();
		refresh.mockClear();
		const [discover, manage] = wrapper.findAll('.marketplace-nav__item');
		await manage.trigger('click');
		await wrapper.get('.repository-add input').setValue(repository.url);
		await wrapper.get('.repository-add').trigger('submit');
		expect(save).toHaveBeenCalledOnce();
		await discover.trigger('click');
		expect(wrapper.find('.repository-add').exists()).toBe(false);
		if (view === 'closed') wrapper.unmount();
		if (view === 'response-lost') {
			await manage.trigger('click');
			expect(wrapper.get('.repository-add input').attributes('disabled')).toBeDefined();
			saving.reject(new TypeError('response lost'));
		} else saving.resolve(repository);
		await flushPromises();
		if (view === 'closed') {
			expect(refresh).not.toHaveBeenCalled();
			expect(report).not.toHaveBeenCalled();
		} else {
			expect(refresh).toHaveBeenCalledExactlyOnceWith(false, expect.any(AbortSignal));
			expect(save).toHaveBeenCalledOnce();
			const code = view === 'response-lost' ? 'MARKETPLACE_REQUEST_FAILED' : 'MARKETPLACE_REPOSITORY_SAVED';
			expect(report).toHaveBeenCalledWith(expect.objectContaining({ code, userVisible: true }));
		}
	} finally {
		saving.resolve(repository);
		if (wrapper.exists()) wrapper.unmount();
	}
});

it('首次安装预览发现另一个窗口已安装新版本时，更新列表且不提交降级', async () => {
	const { wrapper, api, report } = render();
	const target = { kind: 'repository', repositoryId: repository.id, pluginId: '@test/plugin', version: '1.0.0' };
	const preview = vi.spyOn(api, 'previewInstall').mockResolvedValue(
		MarketplaceInstallPlanSchema.parse({
			target,
			revision: 'b'.repeat(64),
			blockers: [],
			steps: [
				{
					package: {
						name: target.pluginId,
						version: target.version,
						type: 'module',
						peerDependencies: { 'nexus-terminal': '>=0.0.2' },
						nexus: { kind: 'application', entry: { frontend: 'index.js' } },
					},
					action: 'update',
					source: target,
					enabled: true,
					previous: {
						source: { ...target, version: '1.1.0' },
						version: '1.1.0',
						enabled: true,
						revision: 'a'.repeat(64),
					},
				},
			],
		}),
	);
	const submit = vi.spyOn(api, 'submit').mockRejectedValue(new Error('unexpected downgrade'));
	try {
		wrapper.getComponent(MarketplacePluginDialog).vm.$emit('install', target);
		await flushPromises();
		expect(preview).toHaveBeenCalledOnce();
		expect(submit).not.toHaveBeenCalled();
		expect(wrapper.emitted('refresh')).toHaveLength(1);
		expect(report).toHaveBeenCalledWith(
			expect.objectContaining({ code: 'MARKETPLACE_INSTALL_PLAN_CHANGED', userVisible: true }),
		);
	} finally {
		wrapper.unmount();
	}
});

it('清空搜索保留输入框，刷新保留查询，收起后只清除本页条件', async () => {
	const { wrapper, refresh } = render();
	document.body.append(wrapper.element);
	try {
		await flushPromises();
		const toggle = wrapper.get('.marketplace-search-toggle');
		expect(toggle.attributes('aria-expanded')).toBe('false');
		await toggle.trigger('click');
		const input = wrapper.get<HTMLInputElement>('input[type="search"]');
		await input.setValue('workspace');
		refresh.mockClear();
		await wrapper.get('.marketplace-refresh').trigger('click');
		await flushPromises();
		expect(refresh).toHaveBeenCalledExactlyOnceWith(true, expect.any(AbortSignal));
		expect(input.element.value).toBe('workspace');
		await wrapper.get('.marketplace-search-clear').trigger('click');
		expect(input.element.value).toBe('');
		expect(document.activeElement).toBe(input.element);
		await input.setValue('workspace');
		await toggle.trigger('click');
		expect(toggle.attributes('aria-expanded')).toBe('false');
		expect(document.activeElement).toBe(toggle.element);
		expect(wrapper.find('input[type="search"]').exists()).toBe(false);
		await toggle.trigger('click');
		const fresh = wrapper.get<HTMLInputElement>('input[type="search"]');
		expect(fresh.element.value).toBe('');
		await fresh.trigger('keydown', { key: 'Escape' });
		expect(toggle.attributes('aria-expanded')).toBe('false');
		expect(document.activeElement).toBe(toggle.element);
	} finally {
		wrapper.unmount();
	}
});

it('两页的搜索和滚动独立，键盘切页后保留仓库草稿，安装完成不丢失已安装筛选', async () => {
	const { wrapper } = render();
	const viewport = document.createElement('div');
	viewport.style.overflow = 'auto';
	Object.defineProperty(viewport, 'scrollTo', {
		value: (_x: number, y: number) => {
			viewport.scrollTop = y;
		},
	});
	document.body.append(viewport);
	viewport.append(wrapper.element);
	try {
		const [discover, manage] = wrapper.findAll('.marketplace-nav__item');
		const toggle = wrapper.get('.marketplace-search-toggle');
		expect(wrapper.find('input[type="search"]').exists()).toBe(false);
		await toggle.trigger('click');
		const query = wrapper.get<HTMLInputElement>('input[type="search"]');
		expect(document.activeElement).toBe(query.element);
		expect(toggle.attributes('aria-controls')).toBe(query.attributes('id'));
		expect(query.attributes('placeholder')).toBe('Search marketplace');
		await query.setValue('source');
		viewport.scrollTop = 246;
		await discover.trigger('keydown', { key: 'ArrowRight' });
		expect(document.activeElement).toBe(manage.element);
		expect(viewport.scrollTop).toBe(0);
		expect(query.element.value).toBe('');
		expect(query.attributes('placeholder')).toBe('Search installed plugins');
		await query.setValue('installed');
		await wrapper.get('.repository-add input').setValue(repository.url);
		viewport.scrollTop = 86;
		await manage.trigger('keydown', { key: 'Home' });
		expect(query.element.value).toBe('source');
		expect(viewport.scrollTop).toBe(246);
		wrapper.getComponent(MarketplacePluginDialog).vm.$emit('finish');
		await flushPromises();
		expect(query.element.value).toBe('installed');
		expect(viewport.scrollTop).toBe(86);
		expect(wrapper.get<HTMLInputElement>('.repository-add input').element.value).toBe(repository.url);
		await query.trigger('keydown', { key: 'Escape', isComposing: true });
		expect(query.element.value).toBe('installed');
		expect(toggle.attributes('aria-expanded')).toBe('true');
		await query.trigger('keydown', { key: 'Escape' });
		expect(wrapper.find('input[type="search"]').exists()).toBe(false);
		expect(document.activeElement).toBe(toggle.element);
		expect(viewport.scrollTop).toBe(0);
		await manage.trigger('keydown', { key: 'Home' });
		expect(toggle.attributes('aria-expanded')).toBe('true');
		expect(wrapper.get<HTMLInputElement>('input[type="search"]').element.value).toBe('source');
		expect(document.activeElement).toBe(discover.element);
		expect(viewport.scrollTop).toBe(246);
		await manage.trigger('click');
		expect(wrapper.get<HTMLInputElement>('input[type="search"]').element.value).toBe('');
	} finally {
		wrapper.unmount();
		viewport.remove();
	}
});

it('更新图标标注目标版本，取消预览后恢复触发按钮且忽略迟到结果', async () => {
	const { wrapper, api, refresh, report } = render();
	const pluginId = '@test/plugin';
	const source = { kind: 'repository', pluginId, repositoryId: repository.id, version: '1.0.0' } as const;
	const item = {
		pluginId,
		version: source.version,
		displayName: 'Fixture',
		enabled: false,
		source,
		kind: 'application',
		runtime: null,
		issue: null,
		hasBackend: false,
		dependsOn: {},
	} as const;
	const pack = {
		name: pluginId,
		version: '1.2.3',
		type: 'module',
		peerDependencies: { 'nexus-terminal': '>=0.0.2' },
		nexus: { kind: 'application', entry: { frontend: 'index.js' } },
	};
	const preview = Promise.withResolvers<ReturnType<typeof MarketplaceInstallPlanSchema.parse>>();
	const plan = vi.spyOn(api, 'previewInstall').mockReturnValue(preview.promise);
	const submit = vi.spyOn(api, 'submit');
	document.body.append(wrapper.element);
	try {
		refresh.mockRestore();
		vi.stubGlobal(
			'fetch',
			vi.fn<typeof fetch>(async (path) =>
				Response.json({
					items: String(path).endsWith('/repositories')
						? [repository]
						: [
								{
									id: pluginId,
									versions: [{ package: pack, repositoryId: repository.id, distributions: [] }],
								},
							],
				}),
			),
		);
		await api.refreshCatalog(false, new AbortController().signal);
		await wrapper.setProps({ installed: [item] });
		await wrapper.findAll('.marketplace-nav__item')[1].trigger('click');
		expect(wrapper.get('.installed-card').attributes('data-status')).toBe('disabled');
		await wrapper.setProps({ installed: [{ ...item, enabled: true }] });
		expect(wrapper.get('.installed-card').attributes('data-status')).not.toBe('disabled');
		expect(wrapper.get('.installed-card__version').text()).toBe('v1.0.0');
		const update = wrapper.get('.installed-card__update');
		expect(update.attributes('aria-label')).toContain('1.2.3');
		await update.trigger('click');
		expect(plan).toHaveBeenCalledExactlyOnceWith({ ...source, version: pack.version }, expect.any(AbortSignal));
		const dialog = wrapper.getComponent(MarketplacePluginDialog);
		dialog.vm.$emit('update:open', false);
		await flushPromises();
		expect(plan.mock.calls[0][1].aborted).toBe(true);
		dialog.vm.$emit('closeAutoFocus', new Event('closeAutoFocus', { cancelable: true }));
		expect(document.activeElement).toBe(update.element);
		preview.reject(new Error('late'));
		await flushPromises();
		expect(submit).not.toHaveBeenCalled();
		expect(report).not.toHaveBeenCalled();
	} finally {
		wrapper.unmount();
		vi.unstubAllGlobals();
	}
});

it('依赖跳转关闭后按插件身份恢复管理按钮焦点，不依赖卡片类名', async () => {
	const { wrapper } = render();
	const pluginId = '@test/plugin';
	const item = {
		pluginId,
		version: '1.0.0',
		kind: 'application',
		enabled: false,
		source: { kind: 'local' },
		runtime: null,
		issue: null,
		hasBackend: false,
		dependsOn: {},
	} as const;
	document.body.append(wrapper.element);
	try {
		await wrapper.setProps({ installed: [item] });
		wrapper.vm.openDependency(pluginId);
		await flushPromises();
		const button = wrapper.get<HTMLButtonElement>('[data-marketplace-plugin] button[aria-label]').element;
		button.className = 'alternative';
		const dialog = wrapper.getComponent<typeof UiDialog>('.marketplace-management-dialog');
		dialog.vm.$emit('update:open', false);
		await flushPromises();
		const event = new Event('closeAutoFocus', { cancelable: true });
		dialog.vm.$emit('closeAutoFocus', event);
		expect(event.defaultPrevented).toBe(true);
		expect(document.activeElement).toBe(button);
	} finally {
		wrapper.unmount();
	}
});

it('受阻窗口随清单切换停用和缺失提示，恢复请求保留调用方身份', async () => {
	const session = new AbortController();
	const inventory = markRaw(new MarketplaceInventoryApi(session.signal, { report: vi.fn() }));
	const provider = {
		pluginId: '@test/provider',
		displayName: 'Provider',
		version: '1.0.0',
		kind: 'extension',
		hasBackend: false,
		dependsOn: {},
		enabled: false,
		source: { kind: 'local' },
		runtime: null,
		issue: null,
	};
	const consumer = {
		...provider,
		pluginId: '@test/consumer',
		enabled: true,
		dependsOn: { [provider.pluginId]: '^1.0.0' },
	};
	vi.stubGlobal(
		'fetch',
		vi
			.fn()
			.mockResolvedValueOnce(Response.json({ items: [consumer, provider] }))
			.mockResolvedValueOnce(Response.json({ items: [consumer] })),
	);
	const wrapper = mount(MarketplaceBlockedWindow, {
		props: { inventory, pluginId: consumer.pluginId },
		global: { plugins: [createI18n({ legacy: false, locale: 'en', messages: appMessages })] },
	});
	try {
		await inventory.refresh();
		expect(wrapper.text()).toContain('Provider is disabled');
		expect(wrapper.get('button').text()).toBe('Enable');
		await inventory.refresh();
		expect(wrapper.text()).toContain('@test/provider is missing');
		expect(wrapper.get('button').text()).toBe('Find plugin');
		await wrapper.get('button').trigger('click');
		expect(wrapper.emitted('recover')).toEqual([[consumer.pluginId]]);
	} finally {
		wrapper.unmount();
		session.abort();
		vi.unstubAllGlobals();
	}
});
