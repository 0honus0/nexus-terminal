import { MarketplaceInventory } from '../../../frontend/app/marketplace/inventory-provider.js';
import { PluginHttpClient } from '../../../frontend/plugin/services/plugin-http-client-api.js';
import { MarketplacePluginId } from '../../../frontend/app/marketplace/marketplace-types.js';
import { PluginStatus } from '../../../frontend/plugin/services/plugin-state-types.js';
import { flushPromises, mount } from '@vue/test-utils';
import { markRaw } from 'vue';
import { createI18n } from 'vue-i18n';
import { expect, it, vi } from 'vitest';
import { appMessages } from '../../fixtures/app-messages.js';
import { PluginInventoryApi } from '../../../frontend/plugin/registry/plugin-inventory-api.js';
import MarketplaceApp from '../../../frontend/app/marketplace/MarketplaceApp.vue';
import { MarketplaceDesktopApi } from '../../../frontend/app/marketplace/marketplace-desktop-service.js';
import MarketplaceBlockedWindow from '../../../frontend/app/marketplace/MarketplaceBlockedWindow.vue';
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
	const signal = new AbortController().signal;
	const api = markRaw(
		new MarketplaceDesktopApi(signal, new PluginHttpClient(MarketplacePluginId, signal), { report }),
	);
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
			pluginStatuses: new Map(),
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
		const [discover, , repos] = wrapper.findAll('.marketplace-nav__item');
		await repos.trigger('click');
		await wrapper.get('.repository-add input').setValue(repository.url);
		await wrapper.get('.repository-add').trigger('submit');
		expect(save).toHaveBeenCalledOnce();
		await discover.trigger('click');
		expect(wrapper.find('.repository-add').exists()).toBe(false);
		if (view === 'closed') wrapper.unmount();
		if (view === 'response-lost') {
			await repos.trigger('click');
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

it('新装推荐可选功能，连续改选、预览失败和重试后只确认最后一份计划', async () => {
	const { wrapper, api, refresh, report } = render();
	const target = {
		kind: 'repository',
		repositoryId: repository.id,
		pluginId: '@test/plugin',
		version: '1.0.0',
	} as const;
	const pluginId = '@test/panel';
	const pack = {
		name: target.pluginId,
		version: target.version,
		type: 'module',
		peerDependencies: { 'nexus-terminal': '>=0.0.1' },
		nexus: { kind: 'application', entry: { frontend: 'index.js' }, optionalServices: { [pluginId]: '^1' } },
	};
	const panel = {
		...pack,
		name: pluginId,
		description: 'Edit files',
		nexus: { kind: 'extension', entry: { frontend: 'panel.js' } },
	};
	const catalog = [pack, panel].map((item) => ({
		id: item.name,
		versions: [{ package: item, repositoryId: repository.id, distributions: [] }],
	}));
	const plan = MarketplaceInstallPlanSchema.parse({
		target,
		revision: 'a'.repeat(64),
		options: [{ pluginId }],
		optionalServices: [pluginId],
		blockers: [],
		steps: [panel, pack].map((item) => ({
			package: item,
			source: { ...target, pluginId: item.name },
			action: 'install',
			enabled: true,
		})),
	});
	const withoutPanel = { ...plan, steps: plan.steps.slice(1), revision: 'b'.repeat(64), optionalServices: undefined };
	const stale = Promise.withResolvers<typeof plan>();
	const latest = Promise.withResolvers<typeof plan>();
	const preview = vi
		.spyOn(api, 'previewInstall')
		.mockResolvedValueOnce(plan)
		.mockReturnValueOnce(stale.promise)
		.mockReturnValueOnce(latest.promise)
		.mockRejectedValueOnce(new TypeError('offline'))
		.mockResolvedValueOnce(withoutPanel)
		.mockResolvedValueOnce({ ...plan, revision: 'c'.repeat(64) });
	const submissions: unknown[] = [];
	const submit = vi.spyOn(api, 'submit');
	try {
		refresh.mockRestore();
		vi.stubGlobal(
			'fetch',
			vi.fn<typeof fetch>(async (path, options) => {
				if (String(path).endsWith('/install')) {
					const body = JSON.parse(String(options?.body));
					submissions.push(body);
					return Response.json({
						id: '00000000-0000-4000-8000-000000000002',
						observationId: body.observationId,
						change: {
							action: 'install',
							pluginId: target.pluginId,
							target,
							revision: body.revision,
							optionalServices: body.optionalServices,
						},
						state: 'queued',
						createdAt: '2026-12-14T00:00:00Z',
						committed: false,
					});
				}
				return Response.json({ items: String(path).endsWith('/repositories') ? [repository] : catalog });
			}),
		);
		await api.refreshCatalog(false, new AbortController().signal);
		const dialog = wrapper.getComponent(MarketplacePluginDialog);
		dialog.vm.$emit('install', target);
		await flushPromises();
		expect(preview.mock.calls[0][0]).toEqual({ ...target, recommendOptional: true });
		expect(dialog.props('installation')?.requireConfirmation).toBe(true);
		expect(dialog.props('installation')?.selectedOptionalServices).toEqual([pluginId]);
		dialog.vm.$emit('selectOptional', pluginId, false);
		dialog.vm.$emit('selectOptional', pluginId, true);
		dialog.vm.$emit('confirmInstall');
		expect(preview.mock.calls[1][0]).toEqual({ ...target, optionalServices: [] });
		expect(preview.mock.calls[1][1].aborted).toBe(true);
		expect(preview.mock.calls[2][0]).toEqual({ ...target, optionalServices: [pluginId] });
		latest.resolve(plan);
		await flushPromises();
		stale.resolve(withoutPanel);
		await flushPromises();
		expect(dialog.props('installation')?.plan?.revision).toBe(plan.revision);
		dialog.vm.$emit('selectOptional', pluginId, false);
		await flushPromises();
		dialog.vm.$emit('confirmInstall');
		expect(dialog.props('installation')?.plan).toBeUndefined();
		expect(report).toHaveBeenCalledWith(expect.objectContaining({ code: 'MARKETPLACE_INSTALL_PLAN_FAILED' }));
		dialog.vm.$emit('retry');
		await flushPromises();
		expect(preview.mock.calls[4][0]).toEqual({ ...target, optionalServices: [] });
		expect(dialog.props('installation')?.optionalPackages?.get(pluginId)?.description).toBe(panel.description);
		expect(submit).not.toHaveBeenCalled();
		dialog.vm.$emit('selectOptional', pluginId, true);
		await flushPromises();
		dialog.vm.$emit('confirmInstall');
		dialog.vm.$emit('confirmInstall');
		await flushPromises();
		expect(submit).toHaveBeenCalledOnce();
		expect(submissions).toEqual([
			{ target, revision: 'c'.repeat(64), optionalServices: [pluginId], observationId: expect.any(String) },
		]);
		expect(dialog.props('installation')?.operation?.state).toBe('queued');
	} finally {
		wrapper.unmount();
		vi.unstubAllGlobals();
	}
});

it('清空失效的可选项后预览不再接受推荐，全部选项消失仍须用户确认', async () => {
	const { wrapper, api } = render();
	const target = {
		kind: 'repository',
		repositoryId: repository.id,
		pluginId: '@test/viewer',
		version: '1.0.0',
	} as const;
	const pluginId = '@test/panel';
	const base = MarketplaceInstallPlanSchema.parse({
		target,
		revision: 'a'.repeat(64),
		blockers: [],
		steps: [
			{
				package: {
					name: target.pluginId,
					version: target.version,
					type: 'module',
					peerDependencies: { 'nexus-terminal': '*' },
					nexus: {
						kind: 'application',
						entry: { frontend: 'app.js' },
						optionalServices: { [pluginId]: '*' },
					},
				},
				source: target,
				action: 'install',
				enabled: true,
			},
		],
	});
	const preview = vi
		.spyOn(api, 'previewInstall')
		.mockResolvedValueOnce({ ...base, options: [{ pluginId }] })
		.mockResolvedValueOnce({ ...base, steps: [], blockers: [{ pluginId, code: 'PLUGIN_DEPENDENCY_MISSING' }] })
		.mockResolvedValueOnce(base);
	const submit = vi.spyOn(api, 'submit').mockRejectedValue(new Error('unexpected submission'));
	try {
		const dialog = wrapper.getComponent(MarketplacePluginDialog);
		dialog.vm.$emit('install', target);
		await flushPromises();
		dialog.vm.$emit('selectOptional', pluginId, true);
		await flushPromises();
		expect(dialog.props('installation')?.selectedOptionalServices).toEqual([pluginId]);
		dialog.vm.$emit('clearOptional');
		await flushPromises();
		expect(preview.mock.calls[2][0]).toEqual({ ...target, optionalServices: [] });
		expect(dialog.props('installation')?.requireConfirmation).toBe(true);
		expect(dialog.props('installation')?.plan).toEqual(base);
		expect(submit).not.toHaveBeenCalled();
	} finally {
		wrapper.unmount();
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
						peerDependencies: { 'nexus-terminal': '>=0.0.1' },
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

it('清空搜索保留输入框，刷新保留查询，按 Esc 清除本页条件', async () => {
	const { wrapper, refresh } = render();
	document.body.append(wrapper.element);
	try {
		await flushPromises();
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
		await input.trigger('keydown', { key: 'Escape' });
		expect(input.element.value).toBe('');
		expect(document.activeElement).toBe(input.element);
	} finally {
		wrapper.unmount();
	}
});

it('三页签的搜索和滚动独立，键盘切页后保留仓库草稿，安装完成返回发现列表并保留筛选', async () => {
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
		const [discover, manage, repos] = wrapper.findAll('.marketplace-nav__item');
		const query = wrapper.get<HTMLInputElement>('input[type="search"]');
		expect(query.attributes('aria-label')).toBe('Search marketplace');
		await query.setValue('source');
		viewport.scrollTop = 246;
		await discover.trigger('keydown', { key: 'ArrowRight' });
		expect(document.activeElement).toBe(manage.element);
		expect(viewport.scrollTop).toBe(0);
		expect(wrapper.get<HTMLInputElement>('input[type="search"]').element.value).toBe('');
		expect(wrapper.get<HTMLInputElement>('input[type="search"]').attributes('aria-label')).toBe(
			'Search installed plugins',
		);
		await wrapper.get<HTMLInputElement>('input[type="search"]').setValue('installed');
		viewport.scrollTop = 86;
		await manage.trigger('keydown', { key: 'ArrowRight' });
		expect(document.activeElement).toBe(repos.element);
		await wrapper.get('.repository-add input').setValue(repository.url);
		await repos.trigger('keydown', { key: 'Home' });
		expect(document.activeElement).toBe(discover.element);
		expect(wrapper.get<HTMLInputElement>('input[type="search"]').element.value).toBe('source');
		expect(viewport.scrollTop).toBe(246);
		await discover.trigger('keydown', { key: 'ArrowRight' });
		expect(wrapper.get<HTMLInputElement>('input[type="search"]').element.value).toBe('installed');
		expect(viewport.scrollTop).toBe(86);
		wrapper.getComponent(MarketplacePluginDialog).vm.$emit('finish');
		await flushPromises();
		expect(wrapper.get<HTMLInputElement>('input[type="search"]').element.value).toBe('source');
		expect(viewport.scrollTop).toBe(246);
		await discover.trigger('keydown', { key: 'ArrowRight' });
		expect(wrapper.get<HTMLInputElement>('input[type="search"]').element.value).toBe('installed');
		expect(viewport.scrollTop).toBe(86);
		await manage.trigger('keydown', { key: 'End' });
		expect(wrapper.get<HTMLInputElement>('.repository-add input').element.value).toBe(repository.url);
	} finally {
		wrapper.unmount();
		viewport.remove();
	}
});

it('更新胶囊标注目标版本，取消预览后恢复触发按钮且忽略迟到结果', async () => {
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
		peerDependencies: { 'nexus-terminal': '>=0.0.1' },
		nexus: { kind: 'application', entry: { frontend: 'index.js' }, optionalServices: { panel: '*' } },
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
		await wrapper.setProps({
			installed: [item],
			pluginStatuses: new Map([
				[pluginId, { version: item.version, status: PluginStatus.Disabled, activated: false }],
			]),
		});
		await wrapper.findAll('.marketplace-nav__item')[1].trigger('click');
		expect(wrapper.get('.installed-card').attributes('data-status')).toBe('disabled');
		await wrapper.setProps({
			installed: [{ ...item, enabled: true }],
			pluginStatuses: new Map([
				[pluginId, { version: item.version, status: PluginStatus.Starting, activated: false }],
			]),
		});
		expect(wrapper.get('.installed-card').attributes('data-status')).not.toBe('disabled');
		expect(wrapper.get('.installed-card__badge').text()).toContain('1.2.3');
		const update = wrapper.get('.installed-card__action');
		expect(update.attributes('aria-label')).toContain('1.2.3');
		await update.trigger('click');
		expect(plan).toHaveBeenCalledExactlyOnceWith({ ...source, version: pack.version }, expect.any(AbortSignal));
		const dialog = wrapper.getComponent(MarketplacePluginDialog);
		dialog.vm.$emit('update:open', false);
		await flushPromises();
		expect(plan.mock.calls[0][1].aborted).toBe(true);
		preview.reject(new Error('late'));
		await flushPromises();
		expect(submit).not.toHaveBeenCalled();
		expect(report).not.toHaveBeenCalled();
	} finally {
		wrapper.unmount();
		vi.unstubAllGlobals();
	}
});

it('依赖跳转返回列表后按插件身份恢复行焦点', async () => {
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
		await wrapper.setProps({
			installed: [item],
			pluginStatuses: new Map([
				[pluginId, { version: item.version, status: PluginStatus.Disabled, activated: false }],
			]),
		});
		wrapper.vm.openDependency(pluginId);
		await flushPromises();
		await wrapper.get('.manage-back-link').trigger('click');
		await flushPromises();
		const button = wrapper.get<HTMLButtonElement>('[data-marketplace-plugin] .installed-card__hit').element;
		expect(document.activeElement).toBe(button);
	} finally {
		wrapper.unmount();
	}
});

it('受阻窗口随清单切换停用和缺失提示，恢复请求保留调用方身份', async () => {
	const session = new AbortController();
	const inventory = markRaw(
		new PluginInventoryApi(
			session.signal,
			{ report: vi.fn() },
			new MarketplaceInventory(new PluginHttpClient(MarketplacePluginId, session.signal), {
				subscribe: () => () => {},
			}),
		),
	);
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
			.mockResolvedValueOnce(Response.json({ revision: 'initial', items: [consumer, provider] }))
			.mockResolvedValueOnce(Response.json({ revision: 'initial', items: [consumer] })),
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
