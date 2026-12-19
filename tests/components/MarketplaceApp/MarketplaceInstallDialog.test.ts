import { PluginStatus } from '../../../frontend/plugin/runtime/plugin-state-types.js';
import { mount } from '@vue/test-utils';
import { createI18n } from 'vue-i18n';
import { expect, it, vi } from 'vitest';
import { appMessages } from '../../../frontend/shell/startup/app-messages.js';
import MarketplaceDependencyResult from '../../../frontend/app/marketplace/MarketplaceDependencyResult.vue';
import MarketplaceInstallDialog from '../../../frontend/app/marketplace/MarketplaceInstallDialog.vue';
import type { MarketplaceInstallDialogState } from '../../../frontend/app/marketplace/marketplace-install-dialog-types.js';
import { MarketplaceInstallPlanSchema } from '../../../frontend/app/marketplace/marketplace-install-types.js';

const target = {
	kind: 'repository',
	repositoryId: '00000000-0000-4000-8000-000000000001',
	pluginId: '@nexus-terminal/workspace',
	version: '0.0.2',
} as const;

const plan = MarketplaceInstallPlanSchema.parse({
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
				nexus: { kind: 'application', entry: { backend: 'native/backend.so' } },
			},
			source: target,
			distribution: {
				tarball: 'https://fixture.example/workspace.tgz',
				platform: { os: 'linux', arch: 'amd64', libc: 'glibc', abi: '1' },
			},
			action: 'install',
			enabled: true,
		},
	],
});

const base: MarketplaceInstallDialogState = {
	target,
	targetPackage: plan.steps[0].package,
	planning: false,
	requireConfirmation: false,
	nativeSteps: [],
	submissionFailed: false,
	submitting: false,
	busy: false,
	loadingInstalled: false,
	pluginStatuses: new Map(),
};

const ready = { ...base, plan, nativeSteps: plan.steps, requireConfirmation: true };
const blocked = {
	...ready,
	plan: {
		...plan,
		blockers: [{ pluginId: '@test/missing', code: 'PLUGIN_DEPENDENCY_MISSING' as const }],
	},
};

function render(installation: MarketplaceInstallDialogState) {
	return mount(MarketplaceInstallDialog, {
		props: { open: true, installation },
		global: {
			plugins: [createI18n({ legacy: false, locale: 'en', messages: appMessages })],
			stubs: {
				UiDialog: { template: '<div><slot name="body" /><footer><slot name="footer" /></footer></div>' },
				UiTransition: { props: ['preset', 'appear', 'mode'], template: '<slot />' },
				UiScrollArea: { template: '<div><slot /></div>', methods: { scrollTop: vi.fn() } },
			},
		},
	});
}

it('可选项使用提供方的本地化名称和用途，整行可选，缺失项不妨碍确认', async () => {
	const id = '@test/panel';
	const missing = '@test/missing';
	const panel = {
		...plan.steps[0].package,
		name: id,
		displayName: 'Panel',
		description: 'Edit files',
		nexus: {
			...plan.steps[0].package.nexus,
			i18n: { 'zh-CN': { displayName: '文件面板', description: '编辑文件' } },
		},
	};
	const options = [
		{ pluginId: id },
		{ pluginId: missing, issue: { pluginId: missing, code: 'PLUGIN_DEPENDENCY_MISSING' as const } },
	];
	const installation = {
		...ready,
		plan: {
			...plan,
			options,
			optionalServices: [id],
			steps: [...plan.steps, { ...plan.steps[0], package: panel }],
		},
	};
	const wrapper = render(installation);
	document.body.append(wrapper.element);
	try {
		const [available, unavailable] = wrapper.findAll('.install-option');
		const input = available.get<HTMLInputElement>('input');
		expect(input.element.checked).toBe(true);
		expect(input.attributes('aria-label')).toBe('Panel');
		expect(available.text()).toContain('Edit files');
		expect(unavailable.get('input').attributes('disabled')).toBeDefined();
		expect(unavailable.text()).toContain(missing);
		expect(unavailable.text()).toContain(appMessages.en.marketplace.installFlow.optionalMissing);
		expect(wrapper.findAll('.install-plan-row')).toHaveLength(1);
		await available.get('strong').trigger('click');
		expect(wrapper.emitted('selectOptional')).toEqual([[id, false]]);
		await wrapper.setProps({ installation: { ...installation, selectedOptionalServices: [], planning: true } });
		expect(wrapper.get('.install-option input').element).toBe(input.element);
		expect(input.element.checked).toBe(false);
		await wrapper.get('.install-primary').trigger('click');
		expect(wrapper.emitted('confirmInstall')).toBeUndefined();
		await wrapper.setProps({
			installation: { ...ready, plan: { ...plan, options }, optionalPackages: new Map([[id, panel]]) },
		});
		wrapper.vm.$i18n.locale = 'zh';
		await wrapper.vm.$nextTick();
		expect(available.text()).toContain('文件面板');
		expect(available.text()).toContain('编辑文件');
		expect(unavailable.text()).toContain(appMessages.zh.marketplace.installFlow.optionalMissing);
		await wrapper.get('.install-primary').trigger('click');
		expect(wrapper.emitted('confirmInstall')).toHaveLength(1);
	} finally {
		wrapper.unmount();
	}
});

it('已选的可选功能失效时，允许同窗清空选择，但不会直接安装', async () => {
	const wrapper = render({ ...blocked, selectedOptionalServices: ['@test/missing'] });
	try {
		await wrapper.get('.install-required-only').trigger('click');
		expect(wrapper.emitted('clearOptional')).toHaveLength(1);
		expect(wrapper.emitted('confirmInstall')).toBeUndefined();
		await wrapper.setProps({ installation: ready });
		expect(wrapper.find('.install-required-only').exists()).toBe(false);
		expect(wrapper.emitted('confirmInstall')).toBeUndefined();
	} finally {
		wrapper.unmount();
	}
});

it('首次解析无计划，连续重试保持错误区和操作位；仅新计划可确认，提交时不闪回骨架', async () => {
	vi.useFakeTimers();
	const wrapper = render({ ...base, planning: true });
	try {
		await wrapper.setProps({ installation: base });
		const error = wrapper.get('.resolution-hint').element;
		const result = wrapper.get('.install-plan').element;
		const action = wrapper.get('.install-retry');
		const view = wrapper.get('.install-stage-view').element;
		expect(wrapper.text()).toContain(appMessages.en.notices.MARKETPLACE_INSTALL_PLAN_FAILED);
		for (let attempt = 1; attempt <= 2; attempt++) {
			await action.trigger('click');
			expect(wrapper.emitted('retry')).toHaveLength(attempt);
			await wrapper.setProps({ installation: { ...base, planning: true } });
			await vi.advanceTimersByTimeAsync(500);
			expect(wrapper.get('.install-stage-view').element).toBe(view);
			expect(wrapper.get('.resolution-hint').element).toBe(error);
			expect(wrapper.get('.install-plan').element).toBe(result);
			expect(wrapper.text()).toContain(appMessages.en.notices.MARKETPLACE_INSTALL_PLAN_FAILED);
			expect(wrapper.find('.impact-placeholder').exists()).toBe(false);
			expect(wrapper.get('.install-retry').element).toBe(action.element);
			expect(action.attributes('aria-busy')).toBe('true');
			await action.trigger('click');
			expect(wrapper.emitted('retry')).toHaveLength(attempt);
			expect(wrapper.emitted('confirmInstall')).toBeUndefined();
			await wrapper.setProps({ installation: attempt === 1 ? base : ready });
		}
		const list = wrapper.get('.install-plan').element;
		expect(list).toBe(result);
		expect(wrapper.get('.native-packages').text()).toContain('fixture.example');
		expect(wrapper.findComponent(MarketplaceDependencyResult).exists()).toBe(false);
		await wrapper.get('.install-primary').trigger('click');
		expect(wrapper.emitted('confirmInstall')).toHaveLength(1);
		await wrapper.setProps({ installation: { ...ready, submitting: true, busy: true } });
		await vi.advanceTimersByTimeAsync(200);
		expect(wrapper.get('.install-plan').element).toBe(list);
		await vi.advanceTimersByTimeAsync(200);
		expect(wrapper.find('.install-progress').exists()).toBe(true);
	} finally {
		wrapper.unmount();
		vi.useRealTimers();
	}
});

it.each([{ pluginId: '@test/other' }, { version: '0.0.3' }, { repositoryId: '00000000-0000-4000-8000-000000000002' }])(
	'阻断计划仅在原目标重试时只读保留，切换 %o 清除旧内容',
	async (change) => {
		const wrapper = render(blocked);
		try {
			const list = wrapper.get('.install-plan').element;
			await wrapper.get('.install-retry').trigger('click');
			await wrapper.setProps({ installation: { ...base, planning: true } });
			expect(wrapper.get('.install-plan').element).toBe(list);
			expect(wrapper.find('.install-blocker').exists()).toBe(true);
			await wrapper.get('.install-primary').trigger('click');
			expect(wrapper.emitted('confirmInstall')).toBeUndefined();
			expect(wrapper.emitted('retry')).toHaveLength(1);
			await wrapper.setProps({ installation: { ...base, planning: true, target: { ...target, ...change } } });
			expect(wrapper.find('.install-plan').exists()).toBe(false);
			expect(wrapper.find('.install-blocker').exists()).toBe(false);
		} finally {
			wrapper.unmount();
		}
	},
);

it('不兼容平台和正常计划复用标题、提示、清单和操作栏，阻断只允许重试', async () => {
	const unavailable = {
		...base,
		plan: {
			...plan,
			steps: [],
			blockers: [{ pluginId: target.pluginId, code: 'PLUGIN_ARTIFACT_UNAVAILABLE' as const }],
		},
	};
	const wrapper = render(unavailable);
	try {
		await wrapper.setProps({ repositoryLabel: 'Nexus Terminal' });
		const same = [
			'.install-stage-view h3',
			'.marketplace-action-notice',
			'.install-plan',
			'.install-plan-row',
			'.install-plan-action',
			'.install-primary',
		];
		const nodes = same.map((selector) => wrapper.get(selector).element);
		expect(wrapper.get('.marketplace-action-notice').text()).toContain(
			appMessages.en.marketplace.blocker.PLUGIN_ARTIFACT_UNAVAILABLE,
		);
		expect(wrapper.get('.resolution-hint').text()).toBe(
			appMessages.en.marketplace.blockerAction.PLUGIN_ARTIFACT_UNAVAILABLE,
		);
		const issue = wrapper.get('.install-blocker');
		expect(issue.text()).toContain('Nexus Terminal');
		expect(issue.text()).toContain(target.pluginId);
		expect(issue.get('dd').text()).toBe(target.version);
		expect(issue.get('.install-plan-action').text()).toBe(appMessages.en.marketplace.planAction.blocked);
		await wrapper.get('.install-retry').trigger('click');
		expect(wrapper.emitted('retry')).toHaveLength(1);
		await wrapper.setProps({ installation: { ...base, planning: true } });
		expect(wrapper.get('.install-blocker').element).toBe(issue.element);
		await wrapper.get('.install-primary').trigger('click');
		expect(wrapper.emitted('confirmInstall')).toBeUndefined();
		await wrapper.setProps({ installation: ready });
		same.forEach((selector, index) => expect(wrapper.get(selector).element).toBe(nodes[index]));
		expect(wrapper.find('.install-blocker').exists()).toBe(false);
		expect(wrapper.find('.native-packages').exists()).toBe(true);
		expect(wrapper.get('.install-plan-action').text()).toBe(appMessages.en.marketplace.planAction.install);
	} finally {
		wrapper.unmount();
	}
});

it('同类阻断只提示一次，保留每项名称、包名、版本和可展开路径', async () => {
	const blockers = ['credentials', 'remote-tools'].map((id) => ({
		code: 'PLUGIN_DEPENDENCY_VERSION_MISMATCH' as const,
		pluginId: '@nexus-terminal/' + id,
		required: '^0.0.1',
		actual: '0.0.2',
		path: [target.pluginId, '@nexus-terminal/' + id],
	}));
	const wrapper = render({ ...base, plan: { ...plan, steps: [], blockers } });
	try {
		await wrapper.setProps({
			dependencyName: (id: string) => (id.endsWith('/credentials') ? 'Credentials' : undefined),
		});
		expect(wrapper.findAll('.marketplace-action-notice')).toHaveLength(1);
		const rows = wrapper.findAll('.install-blocker');
		expect(rows).toHaveLength(2);
		expect(rows[0].text()).toContain('Credentials');
		for (const [index, row] of rows.entries()) {
			expect(row.text()).toContain(blockers[index].pluginId);
			expect(row.findAll('dd').map((item) => item.text())).toEqual(['^0.0.1', '0.0.2']);
			expect(row.get('details').attributes('open')).toBeUndefined();
			expect(row.get('details').text()).toContain(blockers[index].path.join(' → '));
		}
	} finally {
		wrapper.unmount();
	}
});

it('安装完成后保留 100% 进度视图，主按钮变为打开应用并可直接触发打开', async () => {
	const succeededOperation = {
		id: '00000000-0000-4000-8000-000000000099',
		observationId: '00000000-0000-4000-8000-000000000098',
		change: { action: 'install' as const, pluginId: target.pluginId, target, revision: plan.revision },
		state: 'succeeded' as const,
		createdAt: '2026-12-19T00:00:00Z',
		committed: true,
		completedPackages: [target.pluginId],
	};
	const installation: MarketplaceInstallDialogState = {
		...ready,
		operation: succeededOperation,
		installed: [
			{
				pluginId: target.pluginId,
				version: target.version,
				kind: 'application',
				enabled: true,
				source: target,
				runtime: null,
				issue: null,
				hasBackend: false,
				dependsOn: {},
			},
		],
		pluginStatuses: new Map([
			[
				target.pluginId,
				{ status: PluginStatus.Available, activated: true, version: target.version, entryKey: 'app:workspace' },
			],
		]),
	};
	const wrapper = render({
		...installation,
		pluginStatuses: new Map([
			[
				target.pluginId,
				{ version: '0.0.1', status: PluginStatus.Configuration, activated: true, entryKey: 'app:old' },
			],
		]),
	});
	try {
		expect(wrapper.get('.install-progress-title').text()).toContain(
			appMessages.en.marketplace.installFlow.completedStartingTitle,
		);
		await wrapper.setProps({ installation });
		expect(wrapper.find('.install-progress').exists()).toBe(true);
		expect(wrapper.get('.install-progress-pct').text()).toBe('100%');
		expect(wrapper.get('.install-progress-title').text()).toContain(
			appMessages.en.marketplace.installFlow.completedTitle,
		);
		const primary = wrapper.get('.install-primary');
		expect(primary.text()).toBe(appMessages.en.marketplace.openApp);
		await primary.trigger('click');
		expect(wrapper.emitted('openApplication')).toEqual([['app:workspace']]);
	} finally {
		wrapper.unmount();
	}
});
