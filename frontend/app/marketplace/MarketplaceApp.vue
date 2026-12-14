<script setup lang="ts">
	import { getOverflowAncestors } from '@floating-ui/vue';
	import {
		AppWindow,
		Blocks,
		CircleHelp,
		Database,
		LayoutGrid,
		Package,
		Puzzle,
		RotateCw,
		Search,
		SquareCheck,
		Trash2,
		X,
	} from '@lucide/vue';
	import {
		computed,
		nextTick,
		onScopeDispose,
		ref,
		shallowRef,
		useId,
		useTemplateRef,
		watch,
		type Component,
	} from 'vue';
	import gt from 'semver/functions/gt.js';
	import satisfies from 'semver/functions/satisfies.js';
	import { useI18n } from 'vue-i18n';
	import type { LogApi } from '../../platform/log/log-api.js';
	import type { z } from 'zod';
	import type {
		MarketplaceRetainedDataListSchema,
		MarketplacePlanInstall,
		MarketplaceUninstallPlanSchema,
		MarketplaceRuntimeImpactSchema,
	} from './marketplace-http-types.js';
	import type { MarketplaceDesktopApi } from './marketplace-desktop-api.js';
	import { CodedError } from '../../platform/errors/error-api.js';
	import type {
		MarketplaceDependencyBlock,
		MarketplaceInstallAttempt,
		MarketplaceOperation,
		MarketplacePlugin,
	} from './marketplace-types.js';
	import type { PluginManifest } from '../../plugin/runtime/plugin-manifest-types.js';
	import type { PluginReadiness, PluginRuntimeInfo } from '../../plugin/runtime/plugin-state-types.js';
	import { resolvePluginIcon, resolvePluginIconAppearance } from '../../plugin/runtime/plugin-browser-api.js';
	import type { MarketplaceInstallPlan, MarketplaceRepositorySource } from './marketplace-install-types.js';
	import {
		UiButton,
		UiDialog,
		UiEmptyState,
		UiInput,
		UiList,
		UiListItem,
		UiSection,
		UiToolbar,
		UiSwitch,
		vToastBoundary,
	} from '../../ui/ui-components-api.js';
	import { useUiMotion } from '../../ui/ui-motion-api.js';

	import MarketplaceNotice from './MarketplaceNotice.vue';
	import MarketplaceActionDialog from './MarketplaceActionDialog.vue';
	import MarketplaceDependencyResult from './MarketplaceDependencyResult.vue';
	import MarketplaceDependencyTable from './MarketplaceDependencyTable.vue';
	import MarketplaceDiscover from './MarketplaceDiscover.vue';
	import MarketplaceInstalledCard from './MarketplaceInstalledCard.vue';
	import MarketplaceOperationButton from './MarketplaceOperationButton.vue';
	import MarketplaceOperationDetails from './MarketplaceOperationDetails.vue';
	import MarketplacePluginDialog from './MarketplacePluginDialog.vue';
	import MarketplaceRepositories from './MarketplaceRepositories.vue';
	import type { MarketplaceInstallDialogState } from './marketplace-install-dialog-types.js';
	import {
		isMarketplaceUpdate,
		marketplaceInstalledDescription,
		marketplaceInstalledPresentation,
		marketplaceInstalledName,
		marketplaceLabel,
		marketplacePackageName,
	} from './marketplace-presentation.js';

	const {
		installed,
		loading,
		api,
		minimized,
		log,
		applications,
		dependencyBlocks,
		pluginRuntime,
		builtins,
		openConfigurationApplication,
	} = defineProps<{
		installed?: readonly MarketplacePlugin[];
		loading: boolean;
		dependencyBlocks: ReadonlyMap<string, readonly MarketplaceDependencyBlock[]>;
		api: MarketplaceDesktopApi;
		minimized: boolean;
		applications: readonly {
			key: string;
			id: string;
			pluginId: string;
			label: string;
			icon?: Component;
			visible: boolean;
			readiness: PluginReadiness;
		}[];
		pluginRuntime?: ReadonlyMap<string, PluginRuntimeInfo>;
		builtins: readonly {
			key: string;
			label: string;
			description: string;
			icon?: Component;
			color?: string;
			visible: boolean;
			version: string;
		}[];
		log: Pick<LogApi, 'report'>;
		openConfigurationApplication(key: string): AbortSignal | undefined;
	}>();
	const emit = defineEmits<{
		refresh: [];
		showApplication: [key: string, visible: boolean];
		openApplication: [key: string];
	}>();
	const { t, n, locale } = useI18n({ useScope: 'global' });
	const root = ref<HTMLElement>();
	const installedCards = useTemplateRef<InstanceType<typeof MarketplaceInstalledCard>[]>('installedCards');
	const content = useTemplateRef<HTMLElement>('content');
	const searchOpen = ref(false);
	const searchId = useId();
	const searchToggle = useTemplateRef<InstanceType<typeof UiButton>>('searchToggle');
	const searchInput = useTemplateRef<InstanceType<typeof UiInput>>('searchInput');
	const { fadeIn } = useUiMotion();
	const { catalog, repositories } = api;
	const catalogById = computed(() => new Map(catalog.value?.map((plugin) => [plugin.id, plugin])));
	const installedById = computed(() => new Map(installed?.map((plugin) => [plugin.pluginId, plugin])));
	const selectedId = ref<string>();
	const pluginDialogOpen = ref(false);
	let pluginTrigger: HTMLButtonElement | undefined;
	const plan = shallowRef<MarketplaceInstallPlan>();
	const installTarget = shallowRef<MarketplacePlanInstall>();
	const manualConfirmation = ref(false);
	const targetPackage = computed(() => {
		const target = installTarget.value;
		if (!target) return;
		return catalogById.value
			.get(target.pluginId)
			?.versions.find(
				({ package: item, repositoryId }) =>
					item.version === target.version && repositoryId === target.repositoryId,
			)?.package;
	});
	const optionalPackages = computed(() => {
		const packages = new Map<string, PluginManifest>();
		for (const { pluginId } of plan.value?.options ?? []) {
			const versions = catalogById.value.get(pluginId)?.versions;
			const range = targetPackage.value?.nexus.optionalServices?.[pluginId];
			const pack =
				plan.value?.steps.find((step) => step.package.name === pluginId)?.package ??
				versions?.find((entry) => range && satisfies(entry.package.version, range))?.package ??
				versions?.[0]?.package;
			if (pack) packages.set(pluginId, pack);
		}
		return packages;
	});
	const nativeSteps = computed(() => plan.value?.steps.filter((step) => !!step.package.nexus.entry.backend) ?? []);
	const requireInstallConfirmation = computed(() => manualConfirmation.value || nativeSteps.value.length > 0);
	const installOperation = shallowRef<MarketplaceOperation>();
	const installSubmissionFailed = ref(false);
	const planning = ref(false);
	const submittingIds = ref(new Set<string>());
	const dismissing = ref<string>();
	const attempts = shallowRef<readonly MarketplaceInstallAttempt[]>([]);
	let managementRead: AbortController | undefined;
	const managedId = ref<string>();
	const managedOpen = ref(false);
	let managedFocusId: string | undefined;
	const managed = computed(() => (managedId.value ? installedById.value.get(managedId.value) : undefined));
	const managedBlocks = computed(() => dependencyBlocks.get(managedId.value ?? '') ?? []);
	const applicationsByPlugin = computed(() => {
		const groups = new Map<string, (typeof applications)[number][]>();
		for (const application of applications) {
			const entries = groups.get(application.pluginId);
			if (entries) entries.push(application);
			else groups.set(application.pluginId, [application]);
		}
		return groups;
	});
	const presentations = computed(
		() =>
			new Map(
				installed?.map((item) => [
					item.pluginId,
					marketplaceInstalledPresentation(
						item,
						pluginRuntime?.get(item.pluginId),
						applicationsByPlugin.value.get(item.pluginId) ?? [],
						dependencyBlocks.has(item.pluginId),
					),
				]),
			),
	);
	const managedEntries = computed(() => (managedId.value && applicationsByPlugin.value.get(managedId.value)) || []);
	const managedConfiguration = computed(() => presentations.value.get(managedId.value ?? '')?.configuration);
	const managedName = computed(() =>
		managed.value ? marketplaceInstalledName(managed.value, locale.value, managedEntries.value[0]?.label) : '',
	);
	const managedIcon = computed(() => resolvePluginIcon(managed.value?.icon) ?? managedEntries.value[0]?.icon);
	const managedBuiltinKey = ref<string>();
	const managedBuiltin = computed(() => builtins.find(({ key }) => key === managedBuiltinKey.value));
	const builtinOpen = ref(false);
	const builtinResults = computed(() => {
		const filter = query.value.trim().toLowerCase();
		return builtins.filter(({ label, key }) =>
			`${label} ${key} ${t('marketplace.builtin')}`.toLowerCase().includes(filter),
		);
	});
	const uninstallPlan = shallowRef<z.infer<typeof MarketplaceUninstallPlanSchema>>();
	const confirmingUninstall = ref(false);
	const uninstallLoading = ref(false);
	const uninstallError = ref<string>();
	const uninstallSubmitting = computed(() => !!managed.value && submittingIds.value.has(managed.value.pluginId));
	const clearOnUninstall = ref(true);
	const uninstallDataId = useId();
	const uninstallTrigger = ref<InstanceType<typeof UiButton>>();
	const managedDetails = ref<InstanceType<typeof MarketplaceOperationDetails>>();
	const managedDependencyTable = ref<InstanceType<typeof MarketplaceDependencyTable>>();
	const currentUninstallPlan = computed(() =>
		uninstallPlan.value?.pluginId === managed.value?.pluginId &&
		uninstallPlan.value?.version === managed.value?.version
			? uninstallPlan.value
			: undefined,
	);
	const retryUninstall = computed(() => !uninstallLoading.value && !currentUninstallPlan.value);
	const uninstallFailure = computed(() => {
		if (currentUninstallPlan.value?.required) return 'MARKETPLACE_PLUGIN_REQUIRED';
		if (!retryUninstall.value) return;
		return (
			uninstallError.value ??
			(uninstallPlan.value ? 'MARKETPLACE_INSTALL_PLAN_CHANGED' : 'MARKETPLACE_REQUEST_FAILED')
		);
	});
	const runtimeChange = shallowRef<{ action: 'set-enabled'; pluginId: string; enabled: false }>();
	const runtimeChangeOpen = ref(false);
	const runtimeImpact = shallowRef<z.infer<typeof MarketplaceRuntimeImpactSchema>>();
	const runtimeImpactLoading = ref(false);
	const runtimeImpactError = ref<string>();
	const runtimeSubmitting = computed(
		() => !!runtimeChange.value && submittingIds.value.has(runtimeChange.value.pluginId),
	);
	let runtimeImpactRequest: AbortController | undefined;
	watch(
		runtimeChangeOpen,
		(open) => {
			if (!open) runtimeImpactRequest?.abort();
		},
		{ flush: 'sync' },
	);
	let runtimeChangeTrigger: HTMLElement | undefined;
	const runtimeImpactMatches = computed(
		() =>
			runtimeImpact.value?.pluginId === managed.value?.pluginId &&
			runtimeImpact.value?.version === managed.value?.version &&
			!!runtimeImpact.value,
	);
	const retryRuntimeChange = computed(() => !runtimeImpactLoading.value && !runtimeImpactMatches.value);
	const runtimeFailure = computed(() => {
		if (!retryRuntimeChange.value) return;
		return (
			runtimeImpactError.value ??
			(runtimeImpact.value ? 'MARKETPLACE_INSTALL_PLAN_CHANGED' : 'MARKETPLACE_REQUEST_FAILED')
		);
	});
	const runtimeChangeAllowed = computed(
		() =>
			!!runtimeChange.value &&
			managedOpen.value &&
			managed.value?.pluginId === runtimeChange.value.pluginId &&
			managed.value.enabled &&
			runtimeImpactMatches.value &&
			!runtimeImpactLoading.value &&
			!activeIds.value.has(runtimeChange.value.pluginId),
	);

	const clearTarget = shallowRef<z.infer<typeof MarketplaceRetainedDataListSchema>['items'][number]>();
	const clearPackage = computed(() => {
		const target = clearTarget.value;
		const versions = target && catalogById.value.get(target.pluginId)?.versions;
		return (versions?.find(({ package: item }) => item.version === target?.version) ?? versions?.[0])?.package;
	});
	const clearOpen = ref(false);
	const retained = shallowRef<z.infer<typeof MarketplaceRetainedDataListSchema>['items']>([]);
	const operations = api.operations;
	watch(operations, (items) => {
		const current = items.find(({ id }) => id === installOperation.value?.id);
		if (current) installOperation.value = current;
	});
	const activeIds = computed(() => {
		const ids = new Set(submittingIds.value);
		for (const { change, state } of operations.value)
			if (state === 'queued' || state === 'running') ids.add(change.pluginId);
		return ids;
	});
	let planRequest: AbortController | undefined;
	let configuration: AbortController | undefined;
	let uninstallRequest: AbortController | undefined;
	const selected = computed(() => (selectedId.value ? catalogById.value.get(selectedId.value) : undefined));
	const selectedInstalled = computed(() =>
		selectedId.value ? installedById.value.get(selectedId.value) : undefined,
	);
	const installation = computed<MarketplaceInstallDialogState | undefined>(() => {
		const target = installTarget.value;
		if (!target) return;
		return {
			target,
			targetPackage: targetPackage.value,
			optionalPackages: optionalPackages.value,
			selectedOptionalServices: target.optionalServices,
			plan: plan.value,
			operation: installOperation.value,
			submissionFailed: installSubmissionFailed.value,
			planning: planning.value,
			requireConfirmation: requireInstallConfirmation.value,
			nativeSteps: nativeSteps.value,
			submitting: submittingIds.value.has(target.pluginId),
			busy: activeIds.value.has(target.pluginId),
			installed,
			loadingInstalled: loading,
			presentations: presentations.value,
		};
	});
	const updates = computed(() => {
		const targets = new Map<string, MarketplaceRepositorySource>();
		for (const item of installed ?? []) {
			const next = catalogById.value
				.get(item.pluginId)
				?.versions.find((candidate) => isMarketplaceUpdate(item, candidate));
			if (next)
				targets.set(item.pluginId, {
					kind: 'repository',
					repositoryId: next.repositoryId,
					pluginId: item.pluginId,
					version: next.package.version,
				});
		}
		return targets;
	});
	const managing = ref(false);
	const discoverPage = ref({ query: '', scrollTop: 0 });
	const installedPage = ref({ query: '', scrollTop: 0 });
	// 搜索时临时展开命中组，不覆盖浏览时的折叠状态。
	const expandedGroups = { application: true, extension: true, unknown: true, builtin: true };
	const browseGroups = ref({ ...expandedGroups });
	const searchGroups = ref({ ...expandedGroups });
	const installedGroupOpen = computed(() =>
		installedPage.value.query.trim() ? searchGroups.value : browseGroups.value,
	);
	const page = computed(() => (managing.value ? installedPage.value : discoverPage.value));
	const query = computed({
		get: () => page.value.query,

		set(value: string) {
			if (value === page.value.query) return;
			if (managing.value) searchGroups.value = { ...expandedGroups };
			page.value.query = value;
			page.value.scrollTop = 0;
			const viewport = scrollViewport();
			if (viewport?.scrollTop) viewport.scrollTo(0, 0);
		},
	});
	const searchLabel = computed(() =>
		t(managing.value ? 'marketplace.tile.searchInstalled' : 'marketplace.tile.search'),
	);
	// 依赖跳转和切回之前筛选的页面也要显示查询条件，但不把焦点从卡片或对话框抢走。
	watch(query, (value) => {
		if (value) searchOpen.value = true;
	});
	const repositoriesOpen = ref(true);
	const repositoryUrl = ref('');
	const refreshing = ref(false);
	const pendingRepository = ref<string>();
	const scope = new AbortController();
	let catalogRead: AbortController | undefined;
	const results = computed(() => {
		const filter = query.value.trim().toLowerCase();
		return installed?.flatMap((item) => {
			const entries = applicationsByPlugin.value.get(item.pluginId) ?? [];
			const name = marketplaceInstalledName(item, locale.value, entries[0]?.label);
			const kind = t('marketplace.kind.' + (item.kind ?? 'unknown'));
			if (!`${name} ${item.pluginId} ${kind}`.toLowerCase().includes(filter)) return [];
			const { status, configuration } = presentations.value.get(item.pluginId)!;
			const launch =
				configuration ??
				(status === 'available' && item.kind === 'application' && entries.length === 1
					? entries[0]
					: undefined);
			const blocks = dependencyBlocks.get(item.pluginId) ?? [];
			const appearance = resolvePluginIconAppearance(item.icon);
			const block = blocks[0];
			return [
				{
					item,
					name,
					icon: appearance?.component ?? entries[0]?.icon,
					color: appearance?.color,
					status,
					launch,
					update: updates.value.get(item.pluginId),
					recovery: block && {
						kind: blocks.length > 1 ? ('multiple' as const) : block.reason,
						block: blocks.length === 1 ? block : undefined,
						pending:
							blocks.length === 1 && block.reason === 'disabled' && activeIds.value.has(block.pluginId),
					},
				},
			];
		});
	});

	function dependencyName(pluginId: string): string | undefined {
		const item = installedById.value.get(pluginId);
		if (item)
			return marketplaceInstalledName(item, locale.value, applicationsByPlugin.value.get(pluginId)?.[0]?.label);
		const pack = catalogById.value.get(pluginId)?.versions[0]?.package;
		return pack && marketplacePackageName(pack, locale.value);
	}

	const installedGroups = computed(() =>
		(
			[
				{ kind: 'application', icon: AppWindow },
				{ kind: 'extension', icon: Puzzle },
				{ kind: null, icon: CircleHelp },
			] as const
		).map(({ kind, icon }) => ({
			kind,
			icon,
			items: results.value?.filter(({ item }) => item.kind === kind) ?? [],
		})),
	);
	watch(
		() => minimized,
		(hidden) => {
			if (hidden) {
				managedOpen.value = false;
				builtinOpen.value = false;
				dismissPluginDialog();
				runtimeChangeOpen.value = false;
				clearOpen.value = false;
			} else if (!catalogRead) void discover(true);
		},
	);
	onScopeDispose(() => scope.abort());
	void discover(true);

	watch(operations, (next, previous) => {
		if (
			managing.value &&
			next.some(
				(item) =>
					(item.state === 'failed' || item.state === 'succeeded') &&
					!previous.some((old) => old.id === item.id && old.state === item.state),
			)
		)
			void readManagement();
	});

	async function readManagement(): Promise<void> {
		managementRead?.abort();
		const request = new AbortController();
		managementRead = request;
		const signal = AbortSignal.any([scope.signal, request.signal]);
		const [data, pending, cleanup] = await Promise.allSettled([
			api.readRetained(signal),
			api.readAttempts(signal),
			api.readCleanup(signal),
		]);
		if (signal.aborted) return;
		if (data.status === 'fulfilled') retained.value = data.value;
		if (pending.status === 'fulfilled') attempts.value = pending.value;
		if (data.status === 'rejected' || pending.status === 'rejected' || cleanup.status === 'rejected')
			log.report({ source: 'marketplace', code: 'MARKETPLACE_MANAGEMENT_READ_FAILED', level: 'warn' });
	}

	async function dismissAttempt(pluginId: string): Promise<void> {
		if (dismissing.value) return;
		dismissing.value = pluginId;
		try {
			await api.dismissAttempt(pluginId);
		} catch (cause) {
			reportFailure(cause);
		} finally {
			if (!scope.signal.aborted) {
				dismissing.value = undefined;
				void readManagement();
			}
		}
	}

	async function discover(refreshOfficial = false, showProgress = catalog.value === undefined): Promise<void> {
		// 仓库变更可能在读取期间提交，此时旧快照不能覆盖新目录。
		catalogRead?.abort();
		const request = new AbortController();
		catalogRead = request;
		const signal = AbortSignal.any([scope.signal, request.signal]);
		refreshing.value = showProgress;
		try {
			await api.refreshCatalog(refreshOfficial, signal);
		} catch {
			if (!signal.aborted)
				log.report({ source: 'marketplace', code: 'MARKETPLACE_CATALOG_READ_FAILED', level: 'warn' });
		} finally {
			if (catalogRead === request) {
				catalogRead = undefined;
				if (!scope.signal.aborted) refreshing.value = false;
			}
		}
	}

	// 切换到发现页会卸载仓库表单，提交状态和目录刷新由市场窗口持有。
	async function changeRepository(action: string, operation: () => Promise<unknown>): Promise<boolean> {
		if (scope.signal.aborted || pendingRepository.value) return false;
		pendingRepository.value = action;
		try {
			await operation();
			if (scope.signal.aborted) return false;
			if (action === 'add') repositoryUrl.value = '';
			log.report({
				source: 'marketplace',
				code: 'MARKETPLACE_REPOSITORY_SAVED',
				level: 'info',
				userVisible: true,
			});
			return true;
		} catch (cause) {
			reportFailure(cause);
			return false;
		} finally {
			// 响应不确定时也核对仓库和缓存，不重复提交变更。
			if (!scope.signal.aborted) {
				pendingRepository.value = undefined;
				void discover();
			}
		}
	}

	function inspect(pluginId: string, trigger?: HTMLButtonElement): void {
		pluginTrigger = trigger;
		selectedId.value = pluginId;
		pluginDialogOpen.value = true;
	}

	function restorePluginFocus(event: Event): void {
		if (pluginDialogOpen.value) return;
		const trigger = pluginTrigger;
		if (!configuration) pluginTrigger = undefined;
		if (configuration || managedOpen.value || minimized || scope.signal.aborted) return;
		if (!trigger?.isConnected || trigger.disabled) return;
		event.preventDefault();
		trigger.focus({ preventScroll: true });
	}

	function manage(pluginId: string): void {
		dismissPluginDialog();
		managing.value = true;
		query.value = pluginId;
		emit('refresh');
		inspectInstalled(pluginId);
		managedFocusId = pluginId;
		void readManagement();
		void api.readOperations().catch(() => undefined);
	}

	function inspectInstalled(pluginId: string): void {
		if (managedId.value !== pluginId) {
			resetUninstall();
			runtimeChangeOpen.value = false;
		}
		managedFocusId = undefined;
		managedId.value = pluginId;
		managedOpen.value = true;
	}

	function openDependency(pluginId: string): void {
		if (installedById.value.has(pluginId)) {
			if (managedOpen.value) {
				const focusId = managedFocusId ?? managedId.value;
				inspectInstalled(pluginId);
				managedFocusId = focusId;
				void nextTick(() => {
					if (managedOpen.value && managedId.value === pluginId) managedDetails.value?.focus();
				});
			} else manage(pluginId);
			return;
		}
		managedOpen.value = false;
		dismissPluginDialog();
		setManaging(false);
		query.value = pluginId;
		if (catalogById.value.has(pluginId)) inspect(pluginId);
	}

	function recoverInstalled(pluginId: string, selected: MarketplaceDependencyBlock | undefined): void {
		const blocks = dependencyBlocks.get(pluginId) ?? [];
		const block = blocks[0];
		if (!block) return;
		if (
			!selected ||
			blocks.length !== 1 ||
			block.pluginId !== selected.pluginId ||
			block.reason !== selected.reason
		) {
			inspectInstalled(pluginId);
			void nextTick(() => {
				if (managedOpen.value && managedId.value === pluginId) managedDependencyTable.value?.focus();
			});
			return;
		}
		if (block.reason === 'missing') openDependency(block.pluginId);
		else if (installedById.value.get(block.pluginId)?.enabled === false)
			void submit({ action: 'set-enabled', pluginId: block.pluginId, enabled: true });
	}

	defineExpose({ openDependency });

	function restoreManagedFocus(event: Event): void {
		if (!managedFocusId || managedOpen.value) return;
		const id = managedFocusId;
		managedFocusId = undefined;
		if (minimized || !managing.value || scope.signal.aborted) return;
		const card = installedCards.value?.find((item) => item.pluginId === id);
		if (card?.focusManage()) event.preventDefault();
	}

	async function startInstallation(
		source: MarketplacePlanInstall,
		{
			requireConfirmation = false,
			trigger,
			retry = false,
		}: { requireConfirmation?: boolean; trigger?: HTMLButtonElement; retry?: boolean } = {},
	): Promise<void> {
		if (planning.value || activeIds.value.has(source.pluginId)) return;
		if (!pluginDialogOpen.value) pluginTrigger = trigger;
		resetInstallation();
		selectedId.value = source.pluginId;
		installTarget.value = source;
		manualConfirmation.value = requireConfirmation;
		managedOpen.value = false;
		pluginDialogOpen.value = true;
		const recommend =
			!retry &&
			!source.retry &&
			!requireConfirmation &&
			!installedById.value.has(source.pluginId) &&
			Object.keys(targetPackage.value?.nexus.optionalServices ?? {}).length > 0;
		await readInstallationPlan(recommend ? { ...source, recommendOptional: true } : source);
	}

	function selectOptional(pluginId: string, checked: boolean): void {
		const target = installTarget.value;
		const option = plan.value?.options?.find((item) => item.pluginId === pluginId);
		if (
			!target ||
			!option ||
			option.issue ||
			!pluginDialogOpen.value ||
			installOperation.value ||
			installSubmissionFailed.value ||
			activeIds.value.has(target.pluginId)
		)
			return;
		const selected = new Set(target.optionalServices);
		if (selected.has(pluginId) === checked) return;
		if (checked) selected.add(pluginId);
		else selected.delete(pluginId);
		installTarget.value = { ...target, optionalServices: [...selected] };
		void readInstallationPlan(installTarget.value);
	}

	async function readInstallationPlan(source: MarketplacePlanInstall): Promise<void> {
		planRequest?.abort();
		const request = new AbortController();
		planRequest = request;
		const signal = AbortSignal.any([request.signal, scope.signal]);
		planning.value = true;
		let result: MarketplaceInstallPlan;
		try {
			result = await api.previewInstall(source, signal);
			if (signal.aborted) return;
			if (
				result.target.pluginId !== source.pluginId ||
				result.target.repositoryId !== source.repositoryId ||
				result.target.version !== source.version
			)
				throw new CodedError('MARKETPLACE_INSTALL_PLAN_CHANGED');
			// 首次安装与重试都以本次预览为准，避免旧窗口将另一窗口已更新的插件降级。
			const previous = result.steps.find((step) => step.package.name === source.pluginId)?.previous;
			if (previous && !gt(source.version, previous.version))
				throw new CodedError('MARKETPLACE_INSTALL_PLAN_CHANGED');
			if (!result.blockers.length) {
				const selected = new Set(result.optionalServices);
				if (
					!result.steps.length ||
					(source.optionalServices &&
						(selected.size !== source.optionalServices.length ||
							source.optionalServices.some((id) => !selected.has(id)))) ||
					(selected.size && !result.options?.length)
				)
					throw new CodedError('MARKETPLACE_INSTALL_PLAN_FAILED');
			}
		} catch (error) {
			if (!signal.aborted && error instanceof CodedError && error.code === 'MARKETPLACE_INSTALL_PLAN_CHANGED') {
				reportFailure(error);
				dismissPluginDialog();
				emit('refresh');
				void readManagement();
				return;
			}
			if (signal.aborted) return;
			plan.value = undefined;
			log.report({
				source: 'marketplace',
				code: 'MARKETPLACE_INSTALL_PLAN_FAILED',
				level: 'error',
				userVisible: true,
			});
			return;
		} finally {
			if (planRequest === request) {
				planRequest = undefined;
				if (!scope.signal.aborted) planning.value = false;
			}
		}
		if (signal.aborted || minimized || !pluginDialogOpen.value) return;
		// 用户看过选择页后，即便重新预览时所有可选项已消失，也必须显式确认。
		if (result.options?.length) {
			manualConfirmation.value = true;
			installTarget.value = { ...installTarget.value!, optionalServices: result.optionalServices ?? [] };
		}
		plan.value = result;
		if (!requireInstallConfirmation.value && result.steps.length && !result.blockers.length)
			await submit({ action: 'install', plan: result });
	}

	function retryInstallation(clearOptional = false): void {
		const target = installTarget.value;
		if (!target) return;
		// 下载或注册失败已有持久化记录，重试前也须防止另一窗口已完成升级。
		const phase = installOperation.value?.step?.phase;
		const source = phase === 'download' || phase === 'register' ? { ...target, retry: true } : target;
		void startInstallation(clearOptional ? { ...source, optionalServices: [] } : source, {
			requireConfirmation: manualConfirmation.value,
			retry: true,
		});
	}

	function confirmInstall(): void {
		const candidate = plan.value;
		if (
			!pluginDialogOpen.value ||
			!requireInstallConfirmation.value ||
			planning.value ||
			installSubmissionFailed.value ||
			!candidate?.steps.length ||
			candidate.blockers.length ||
			installOperation.value ||
			activeIds.value.has(candidate.target.pluginId)
		)
			return;
		void submit({ action: 'install', plan: candidate });
	}

	function openConfiguration(key: string): void {
		if (configuration || !pluginDialogOpen.value || scope.signal.aborted) return;
		const closed = openConfigurationApplication(key);
		if (!closed || closed.aborted) return;
		const request = new AbortController();
		configuration = request;
		pluginDialogOpen.value = false;
		closed.addEventListener(
			'abort',
			() => {
				configuration = undefined;
				pluginDialogOpen.value = true;
				emit('refresh');
			},
			{ once: true, signal: AbortSignal.any([request.signal, scope.signal]) },
		);
	}

	function resetInstallation(): void {
		planRequest?.abort();
		planRequest = undefined;
		configuration?.abort();
		configuration = undefined;
		planning.value = false;
		installOperation.value = undefined;
		installSubmissionFailed.value = false;
		installTarget.value = undefined;
		manualConfirmation.value = false;
		plan.value = undefined;
	}

	function dismissPluginDialog(): void {
		pluginDialogOpen.value = false;
		resetInstallation();
	}

	function scrollViewport(): HTMLElement | undefined {
		if (!root.value) return;
		const [viewport] = getOverflowAncestors(root.value);
		if (viewport instanceof HTMLElement) return viewport;
	}

	function finishInstallation(): void {
		dismissPluginDialog();
		managing.value = true;
		void readManagement();
	}

	function reportFailure(cause: unknown): void {
		if (!scope.signal.aborted)
			log.report({
				source: 'marketplace',
				code: cause instanceof CodedError ? cause.code : 'MARKETPLACE_REQUEST_FAILED',
				level: 'error',
				userVisible: true,
			});
	}

	async function submit(
		command: Parameters<MarketplaceDesktopApi['submit']>[0],
	): Promise<MarketplaceOperation | undefined> {
		const pluginId =
			command.action === 'install'
				? command.plan.target.pluginId
				: command.action === 'uninstall'
					? command.plan.pluginId
					: command.pluginId;
		if (activeIds.value.has(pluginId)) {
			if (command.action === 'install' && plan.value === command.plan) {
				installSubmissionFailed.value = true;
				reportFailure(new CodedError('MARKETPLACE_OPERATION_FAILED'));
			}
			return;
		}

		submittingIds.value.add(pluginId);
		try {
			const operation = await api.submit(command);
			if (scope.signal.aborted || command.action === 'set-enabled') return operation;

			// 等待受理时用户可能已切换目标，只关闭仍属于本次操作的界面。
			if (command.action === 'install') {
				if (plan.value === command.plan) installOperation.value = operation;
				return operation;
			}
			if (command.action === 'uninstall') {
				if (uninstallPlan.value !== command.plan) return operation;
				managedOpen.value = false;
			}
			if (command.action === 'clear-data' && clearTarget.value?.pluginId === pluginId) clearOpen.value = false;

			if (managing.value) void readManagement();
			return operation;
		} catch (cause) {
			if (scope.signal.aborted) return;
			const code = cause instanceof CodedError ? cause.code : 'MARKETPLACE_REQUEST_FAILED';
			const currentInstallation = command.action === 'install' && plan.value === command.plan;
			const currentUninstall = command.action === 'uninstall' && uninstallPlan.value === command.plan;
			const currentRuntimeChange =
				runtimeChangeOpen.value &&
				runtimeChange.value?.pluginId === pluginId &&
				runtimeChange.value.action === command.action;
			if (currentInstallation) installSubmissionFailed.value = true;
			if (currentUninstall) {
				uninstallPlan.value = undefined;
				uninstallError.value = code;
			}
			if (currentRuntimeChange) runtimeImpactError.value = code;
			reportFailure(cause);
		} finally {
			if (!scope.signal.aborted) submittingIds.value.delete(pluginId);
		}
	}

	function prepareDisable(item: MarketplacePlugin): void {
		if (!item.enabled || activeIds.value.has(item.pluginId) || runtimeChangeOpen.value) return;
		runtimeChangeTrigger = document.activeElement instanceof HTMLElement ? document.activeElement : undefined;
		runtimeChange.value = { action: 'set-enabled', pluginId: item.pluginId, enabled: false };
		runtimeChangeOpen.value = true;
		void readRuntimeImpact();
	}

	async function readRuntimeImpact(): Promise<void> {
		const command = runtimeChange.value;
		if (!command || !runtimeChangeOpen.value || runtimeSubmitting.value) return;
		runtimeImpactRequest?.abort();
		const request = new AbortController();
		runtimeImpactRequest = request;
		const signal = AbortSignal.any([request.signal, scope.signal]);
		runtimeImpact.value = undefined;
		runtimeImpactError.value = undefined;
		runtimeImpactLoading.value = true;
		try {
			const impact = await api.previewRuntimeImpact(command.pluginId, signal);
			if (signal.aborted || !runtimeChangeOpen.value || runtimeChange.value !== command) return;
			if (impact.pluginId !== command.pluginId || impact.version !== managed.value?.version)
				throw new CodedError('MARKETPLACE_INSTALL_PLAN_CHANGED');
			runtimeImpact.value = impact;
		} catch (cause) {
			if (!signal.aborted) {
				runtimeImpactError.value = cause instanceof CodedError ? cause.code : 'MARKETPLACE_REQUEST_FAILED';
				reportFailure(cause);
			}
		} finally {
			if (runtimeImpactRequest === request) {
				runtimeImpactRequest = undefined;
				if (!scope.signal.aborted) runtimeImpactLoading.value = false;
			}
		}
	}

	function restoreRuntimeChangeFocus(event: Event): void {
		if (runtimeChangeOpen.value) {
			event.preventDefault();
			return;
		}
		const trigger = runtimeChangeTrigger;
		runtimeChangeTrigger = undefined;
		if (
			!managedOpen.value ||
			minimized ||
			scope.signal.aborted ||
			!trigger?.isConnected ||
			trigger.matches(':disabled')
		)
			return;
		event.preventDefault();
		trigger.focus();
	}

	async function confirmRuntimeChange(): Promise<void> {
		const command = runtimeChange.value;
		if (!command || runtimeImpactLoading.value || runtimeSubmitting.value) return;
		if (!runtimeImpactMatches.value) {
			await readRuntimeImpact();
			return;
		}
		if (!runtimeChangeAllowed.value || !runtimeImpact.value) return;
		const operation = await submit({ ...command, impactRevision: runtimeImpact.value.revision });
		if (scope.signal.aborted || !runtimeChangeOpen.value || runtimeChange.value !== command) return;
		if (operation) runtimeChangeOpen.value = false;
		else runtimeImpact.value = undefined;
	}

	async function prepareUninstall(item: MarketplacePlugin): Promise<void> {
		if (uninstallLoading.value || activeIds.value.has(item.pluginId)) return;
		if (!confirmingUninstall.value) {
			confirmingUninstall.value = true;
			void nextTick(() => managedDetails.value?.focus());
		}
		const request = new AbortController();
		uninstallRequest = request;
		const signal = AbortSignal.any([request.signal, scope.signal]);
		uninstallLoading.value = true;
		uninstallPlan.value = undefined;
		uninstallError.value = undefined;
		try {
			const result = await api.previewUninstall(item.pluginId, signal);
			if (signal.aborted || !managedOpen.value || !confirmingUninstall.value) return;
			uninstallPlan.value = result;
			if (result.required) reportFailure(new CodedError('MARKETPLACE_PLUGIN_REQUIRED'));
		} catch (cause) {
			if (!signal.aborted) {
				uninstallError.value = cause instanceof CodedError ? cause.code : 'MARKETPLACE_REQUEST_FAILED';
				reportFailure(cause);
			}
		} finally {
			if (uninstallRequest === request) {
				uninstallRequest = undefined;
				if (!scope.signal.aborted) uninstallLoading.value = false;
			}
		}
	}

	function resetUninstall(): void {
		uninstallRequest?.abort();
		uninstallRequest = undefined;
		uninstallLoading.value = false;
		uninstallPlan.value = undefined;
		uninstallError.value = undefined;
		confirmingUninstall.value = false;
		clearOnUninstall.value = true;
	}

	function cancelUninstall(event?: KeyboardEvent): void {
		if (!confirmingUninstall.value || uninstallSubmitting.value) return;
		event?.preventDefault();
		resetUninstall();
		void nextTick(() => uninstallTrigger.value?.focus());
	}

	function confirmUninstall(): void {
		const item = managed.value;
		if (!item || uninstallLoading.value || activeIds.value.has(item.pluginId)) return;
		const result = currentUninstallPlan.value;
		if (!result) void prepareUninstall(item);
		else if (!result.required)
			void submit({ action: 'uninstall', plan: result, data: clearOnUninstall.value ? 'clear' : 'keep' });
	}

	watch(managedOpen, (open) => {
		if (!open) {
			resetUninstall();
			runtimeChangeOpen.value = false;
		}
	});

	function refreshManagement(): void {
		emit('refresh');
		void readManagement();
		void api.readOperations().catch(() => undefined);
	}

	function refresh(): void {
		void discover(true, true);
		if (managing.value) refreshManagement();
		else if (installed === undefined) emit('refresh');
	}

	function setManaging(next: boolean): void {
		if (managing.value === next) return;
		managing.value = next;
		if (next) refreshManagement();
	}

	function navigate(event: KeyboardEvent): void {
		if (event.altKey || event.metaKey || event.ctrlKey || event.isComposing) return;
		if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return;
		const buttons = (event.currentTarget as HTMLElement).querySelectorAll('button');
		const next = event.key !== 'Home' && (event.key === 'End' || event.target === buttons[0]);
		event.preventDefault();
		setManaging(next);
		buttons[next ? 1 : 0]?.focus({ preventScroll: true });
	}

	function clearSearch(): void {
		query.value = '';
		searchInput.value?.focus({ preventScroll: true });
	}

	function closeSearch(): void {
		query.value = '';
		searchOpen.value = false;
		searchToggle.value?.focus({ preventScroll: true });
	}

	function toggleSearch(): void {
		if (searchOpen.value) return closeSearch();
		searchOpen.value = true;
		void nextTick(() => searchInput.value?.focus({ preventScroll: true }));
	}

	function handleSearchEscape(event: KeyboardEvent): void {
		if (!searchOpen.value || event.defaultPrevented) return;
		event.stopPropagation();
		if (event.isComposing) return;
		event.preventDefault();
		closeSearch();
	}

	// 复用窗口的滚动区域。切换前记录旧列表，等新列表完成布局再恢复位置。
	watch(
		page,
		(_, previous) => {
			previous.scrollTop = scrollViewport()?.scrollTop ?? 0;
		},
		{ flush: 'sync' },
	);
	watch(
		page,
		(current) => {
			if (minimized) return;
			scrollViewport()?.scrollTo(0, current.scrollTop);
			if (content.value) fadeIn(content.value);
		},
		{ flush: 'post' },
	);
</script>

<template>
	<div ref="root" class="marketplace-app">
		<UiToolbar v-toast-boundary class="marketplace-toolbar" @keydown.esc="handleSearchEscape">
			<div class="marketplace-nav" role="group" @keydown="navigate" :aria-label="t('marketplace.title')">
				<button
					type="button"
					class="marketplace-nav__item"
					:data-ui-tooltip="t('marketplace.tile.discover')"
					:aria-pressed="!managing"
					@click="setManaging(false)"
				>
					<LayoutGrid :size="16" aria-hidden="true" />
					{{ t('marketplace.discover') }}
				</button>
				<button
					type="button"
					class="marketplace-nav__item"
					:aria-label="t('marketplace.tile.manage')"
					:data-ui-tooltip="t('marketplace.tile.manage')"
					:aria-pressed="managing"
					@click="setManaging(true)"
				>
					<SquareCheck :size="16" aria-hidden="true" />
					{{ t('marketplace.installed') }}
				</button>
			</div>
			<UiInput
				v-if="searchOpen"
				:id="searchId"
				ref="searchInput"
				v-model="query"
				type="search"
				enterkeyhint="search"
				autocapitalize="none"
				:spellcheck="false"
				:placeholder="searchLabel"
				:aria-label="searchLabel"
			>
				<template v-if="query" #trailing>
					<UiButton
						class="marketplace-search-clear"
						appearance="ghost"
						icon-only
						:aria-label="t('marketplace.clearSearch')"
						@click="clearSearch"
					>
						<X :size="16" aria-hidden="true" />
					</UiButton>
				</template>
			</UiInput>
			<div class="marketplace-tools">
				<UiButton
					ref="searchToggle"
					class="marketplace-search-toggle"
					appearance="ghost"
					icon-only
					:aria-label="t(searchOpen ? 'marketplace.closeSearch' : 'marketplace.search')"
					:aria-expanded="searchOpen"
					:aria-controls="searchOpen ? searchId : undefined"
					@click="toggleSearch"
				>
					<Search :size="18" aria-hidden="true" />
				</UiButton>
				<UiButton
					class="marketplace-refresh"
					appearance="ghost"
					icon-only
					:aria-label="t('marketplace.refresh')"
					:loading="refreshing || (managing && loading)"
					@click="refresh()"
				>
					<RotateCw :size="18" aria-hidden="true" />
				</UiButton>
			</div>
		</UiToolbar>
		<div ref="content" class="marketplace-content">
			<MarketplaceDiscover
				v-if="!managing"
				:plugins="catalog"
				:installed="installed"
				:query="query"
				:refreshing="refreshing || (loading && installed === undefined)"
				@clear-search="clearSearch()"
				@inspect="inspect"
			/>
			<template v-else>
				<MarketplaceNotice
					v-if="api.restartRequired"
					class="marketplace-cleanup"
					role="status"
					:notice="t('marketplace.restartCleanup')"
				/>
				<div>
					<UiEmptyState
						v-if="results?.length === 0 && !builtinResults.length"
						:icon="Package"
						:title="t(query.trim() ? 'marketplace.noMatchingPlugins' : 'marketplace.tile.empty')"
					>
						<template v-if="query.trim()" #default>
							<UiButton @click="clearSearch()">{{ t('marketplace.clearSearch') }}</UiButton>
						</template>
					</UiEmptyState>
					<template v-for="group in installedGroups" :key="group.kind ?? 'unknown'">
						<UiSection
							v-if="group.items.length"
							v-model:open="installedGroupOpen[group.kind ?? 'unknown']"
							class="marketplace-installed-group"
							:data-kind="group.kind ?? 'unknown'"
							:title="t('marketplace.installedGroup.' + (group.kind ?? 'unknown'))"
							:icon="group.icon"
							collapsible
						>
							<template #badge>
								<span class="ui-count">{{ n(group.items.length) }}</span>
							</template>
							<ul class="marketplace-installed-cards">
								<MarketplaceInstalledCard
									v-for="{ item, name, icon, status, launch, update, recovery } in group.items"
									:key="item.pluginId"
									ref="installedCards"
									:plugin-id="item.pluginId"
									:name="name"
									:description="marketplaceInstalledDescription(item, locale)"
									:icon="icon"
									:kind="item.kind"
									:version="item.version"
									:status="status"
									:recovery="recovery"
									:update-version="update?.version"
									:update-disabled="planning || activeIds.has(item.pluginId)"
									:openable="!!launch"
									@manage="inspectInstalled(item.pluginId)"
									@open="launch && emit('openApplication', launch.key)"
									@recover="recoverInstalled(item.pluginId, recovery?.block)"
									@update="
										update &&
										startInstallation(update, { requireConfirmation: true, trigger: $event })
									"
								/>
							</ul>
						</UiSection>
					</template>
					<UiSection
						v-if="builtinResults.length"
						v-model:open="installedGroupOpen.builtin"
						class="marketplace-installed-group"
						:title="t('marketplace.builtin')"
						:icon="Blocks"
						collapsible
					>
						<template #badge>
							<span class="ui-count">{{ n(builtinResults.length) }}</span>
						</template>
						<ul class="marketplace-installed-cards">
							<MarketplaceInstalledCard
								v-for="item in builtinResults"
								:key="item.key"
								:name="item.label"
								:description="item.description"
								:icon="item.icon"
								:version="item.version"
								kind="application"
								status="available"
								openable
								@manage="
									managedBuiltinKey = item.key;
									builtinOpen = true;
								"
								@open="emit('openApplication', item.key)"
							/>
						</ul>
					</UiSection>
				</div>
				<UiSection
					v-if="retained.length"
					class="marketplace-management-section"
					:title="t('marketplace.retainedData')"
					:icon="Database"
				>
					<UiList>
						<UiListItem
							v-for="item in retained"
							:key="item.pluginId"
							:title="item.pluginId"
							:description="item.version"
						>
							<template #actions>
								<UiButton
									appearance="ghost"
									tone="danger"
									:disabled="activeIds.has(item.pluginId)"
									@click="
										clearTarget = item;
										clearOpen = true;
									"
								>
									{{ t('marketplace.clearData') }}
								</UiButton>
							</template>
						</UiListItem>
					</UiList>
				</UiSection>
				<MarketplaceRepositories
					v-model:open="repositoriesOpen"
					v-model:url="repositoryUrl"
					:api="api"
					:repositories="repositories"
					:minimized="minimized"
					:log="log"
					:pending="pendingRepository"
					:change="changeRepository"
				/>
				<UiSection
					v-if="attempts.length"
					class="marketplace-management-section"
					:title="t('marketplace.installAttempts')"
				>
					<UiList>
						<UiListItem
							v-for="{ target, state } in attempts"
							:key="target.pluginId"
							:title="target.pluginId"
							:description="
								target.version +
								(state === 'installing' ? '' : ' · ' + t('marketplace.attemptState.' + state))
							"
						>
							<template #actions>
								<UiButton
									appearance="ghost"
									:disabled="state === 'installing' || planning || activeIds.has(target.pluginId)"
									:loading="state === 'installing'"
									:aria-label="
										state === 'installing' ? t('marketplace.attemptState.installing') : undefined
									"
									@click="
										startInstallation(
											{ ...target, retry: true },
											{ trigger: $event.currentTarget as HTMLButtonElement },
										)
									"
								>
									{{ t('marketplace.retryInstallation') }}
								</UiButton>
								<UiButton
									appearance="ghost"
									:disabled="state === 'installing' || !!dismissing"
									:loading="dismissing === target.pluginId"
									@click="dismissAttempt(target.pluginId)"
									>{{ t('marketplace.dismissAttempt') }}</UiButton
								>
							</template>
						</UiListItem>
					</UiList>
				</UiSection>
			</template>
		</div>
		<MarketplacePluginDialog
			:open="pluginDialogOpen"
			:plugin="selected"
			:repositories="repositories"
			:installed="selectedInstalled"
			:update="selectedId ? updates.get(selectedId) : undefined"
			:installing="planning || (!!selectedId && activeIds.has(selectedId))"
			:installation="installation"
			:dependency-name="dependencyName"
			@update:open="!$event && dismissPluginDialog()"
			@close-auto-focus="restorePluginFocus"
			@manage="manage"
			@install="startInstallation"
			@confirm-install="confirmInstall"
			@select-optional="selectOptional"
			@retry="retryInstallation()"
			@clear-optional="retryInstallation(true)"
			@configure="openConfiguration"
			@finish="finishInstallation"
		/>
		<UiDialog
			v-model:open="builtinOpen"
			:title="managedBuiltin?.label ?? ''"
			size="md"
			:close-label="t('closeApplication')"
		>
			<div v-if="managedBuiltin" class="marketplace-managed-summary">
				<span class="marketplace-managed-version">{{
					t('marketplace.installedVersion', { version: managedBuiltin.version })
				}}</span>
				<p>{{ managedBuiltin.description }}</p>
			</div>
			<UiList v-if="managedBuiltin">
				<UiListItem :title="t('marketplace.showOnHome')">
					<template #actions>
						<UiSwitch
							:model-value="managedBuiltin.visible"
							:aria-label="t('marketplace.showOnHome')"
							@update:model-value="
								(visible) => managedBuiltin && emit('showApplication', managedBuiltin.key, visible)
							"
						/>
					</template>
				</UiListItem>
			</UiList>
		</UiDialog>
		<UiDialog
			v-model:open="managedOpen"
			class="marketplace-operation-dialog marketplace-management-dialog"
			draggable
			transition-preset="fade"
			@close-auto-focus="restoreManagedFocus"
			@escape-key-down="cancelUninstall"
			:title="t(confirmingUninstall ? 'marketplace.uninstall' : 'marketplace.manageInstalled')"
			size="md"
			:close-label="t('closeApplication')"
		>
			<MarketplaceOperationDetails
				v-if="managed"
				ref="managedDetails"
				:name="managedName"
				:plugin-id="managed.pluginId"
				:version="managed.version"
				:icon="managedIcon"
				tabindex="-1"
			>
				<template v-if="confirmingUninstall">
					<label
						:for="uninstallDataId"
						class="marketplace-uninstall-data"
						:data-clear="clearOnUninstall || undefined"
					>
						<Trash2 :size="16" aria-hidden="true" />
						<span>{{ t('marketplace.clearOnUninstall') }}</span>
						<UiSwitch
							:id="uninstallDataId"
							v-model="clearOnUninstall"
							:disabled="!!currentUninstallPlan?.required || activeIds.has(managed.pluginId)"
						/>
					</label>
					<MarketplaceDependencyResult
						:pending="uninstallLoading"
						:dependents="currentUninstallPlan?.dependents"
						:error="uninstallFailure && t('notices.' + uninstallFailure)"
					/>
				</template>
				<UiList v-else>
					<UiListItem :title="t('marketplace.enablePlugin')">
						<template #actions>
							<UiSwitch
								:model-value="managed.enabled"
								:aria-label="t('marketplace.enablePlugin')"
								:disabled="activeIds.has(managed.pluginId)"
								@update:model-value="
									(enabled) =>
										managed &&
										(enabled
											? submit({
													action: 'set-enabled',
													pluginId: managed.pluginId,
													enabled: true,
												})
											: prepareDisable(managed))
								"
							/>
						</template>
					</UiListItem>
					<template v-if="managed.enabled && managedEntries.length">
						<UiListItem
							v-for="entry in managedEntries"
							:key="entry.key"
							:title="t('marketplace.showOnHome')"
							:description="managedEntries.length > 1 ? entry.label : undefined"
						>
							<template #actions>
								<UiSwitch
									:model-value="entry.visible"
									:disabled="managedBlocks.length > 0"
									:aria-label="
										managedEntries.length > 1
											? t('marketplace.showOnHomeNamed', { name: entry.label })
											: t('marketplace.showOnHome')
									"
									@update:model-value="(value) => emit('showApplication', entry.key, value)"
								/>
							</template>
						</UiListItem>
					</template>
					<UiListItem v-else-if="managed.kind === 'application'" :title="t('marketplace.showOnHome')">
						<template #actions>
							<UiSwitch :model-value="false" disabled :aria-label="t('marketplace.showOnHome')" />
						</template>
					</UiListItem>
				</UiList>
				<MarketplaceDependencyTable
					v-if="!confirmingUninstall && managedBlocks.length"
					ref="managedDependencyTable"
					:rows="managedBlocks"
					@recover="openDependency"
				/>
			</MarketplaceOperationDetails>
			<template v-if="managed" #footer>
				<template v-if="confirmingUninstall">
					<UiButton @click="uninstallSubmitting ? (managedOpen = false) : cancelUninstall()">
						{{ t(uninstallSubmitting ? 'marketplace.close' : 'marketplace.cancel') }}
					</UiButton>
					<MarketplaceOperationButton
						:tone="retryUninstall ? 'primary' : 'danger'"
						:pending="uninstallLoading || uninstallSubmitting"
						:disabled="
							!uninstallSubmitting &&
							(!!currentUninstallPlan?.required || activeIds.has(managed.pluginId))
						"
						@click="confirmUninstall"
					>
						{{ t(retryUninstall ? 'marketplace.retryImpact' : 'marketplace.confirm') }}
					</MarketplaceOperationButton>
				</template>
				<template v-else>
					<UiButton
						v-if="managedConfiguration"
						tone="primary"
						:disabled="activeIds.has(managed.pluginId)"
						@click="
							managedOpen = false;
							emit('openApplication', managedConfiguration.key);
						"
					>
						{{ t('marketplace.configureApplication') }}
					</UiButton>
					<UiButton
						ref="uninstallTrigger"
						tone="danger"
						:disabled="activeIds.has(managed.pluginId)"
						@click="prepareUninstall(managed)"
					>
						{{ t('marketplace.uninstall') }}
					</UiButton>
				</template>
			</template>
		</UiDialog>
		<MarketplaceActionDialog
			v-if="runtimeChange"
			v-model:open="runtimeChangeOpen"
			class="marketplace-management-dialog"
			:title="t('marketplace.disableConfirmTitle')"
			:name="managedName || marketplaceLabel(runtimeChange.pluginId)"
			:plugin-id="runtimeChange.pluginId"
			:version="managed?.version"
			:icon="managedIcon"
			:notice="t('marketplace.runtimeChangeWarning')"
			:notice-hint="t('marketplace.runtimeChangeSaveWork')"
			tone="warning"
			@close-auto-focus="restoreRuntimeChangeFocus"
		>
			<MarketplaceDependencyResult
				:pending="runtimeImpactLoading"
				:dependents="runtimeImpactMatches ? runtimeImpact?.dependents : undefined"
				:error="runtimeFailure && t('notices.' + runtimeFailure)"
			/>
			<template #footer>
				<UiButton @click="runtimeChangeOpen = false">{{
					t(runtimeSubmitting ? 'marketplace.close' : 'marketplace.cancel')
				}}</UiButton>
				<MarketplaceOperationButton
					appearance="soft"
					:tone="retryRuntimeChange ? 'primary' : 'danger'"
					:pending="runtimeImpactLoading || runtimeSubmitting"
					:disabled="runtimeImpactMatches && !runtimeSubmitting && !runtimeChangeAllowed"
					@click="confirmRuntimeChange"
				>
					{{ t(retryRuntimeChange ? 'marketplace.retryImpact' : 'marketplace.confirm') }}
				</MarketplaceOperationButton>
			</template>
		</MarketplaceActionDialog>
		<MarketplaceActionDialog
			v-if="clearTarget"
			v-model:open="clearOpen"
			compact
			:title="t('marketplace.clearData')"
			:name="clearPackage ? marketplacePackageName(clearPackage, locale) : marketplaceLabel(clearTarget.pluginId)"
			:plugin-id="clearTarget.pluginId"
			:version="clearTarget.version"
			:icon="resolvePluginIcon(clearPackage?.nexus.icon)"
			:notice="t('marketplace.clearConfirm')"
			:close-disabled="submittingIds.has(clearTarget.pluginId)"
			tone="danger"
		>
			<template #footer>
				<UiButton :disabled="submittingIds.has(clearTarget.pluginId)" @click="clearOpen = false">
					{{ t('marketplace.cancel') }}
				</UiButton>
				<UiButton
					appearance="solid"
					tone="danger"
					:loading="submittingIds.has(clearTarget.pluginId)"
					:disabled="activeIds.has(clearTarget.pluginId)"
					@click="submit({ action: 'clear-data', pluginId: clearTarget.pluginId })"
				>
					{{ t('marketplace.clearData') }}
				</UiButton>
			</template>
		</MarketplaceActionDialog>
	</div>
</template>
<style scoped>
	.marketplace-app {
		--marketplace-card-radius: var(--ui-card-radius, 12px);
		display: flex;
		flex-direction: column;
		min-height: 100%;
		container-type: inline-size;
	}
	.marketplace-toolbar {
		--ui-control-height: 40px;
		--ui-button-radius: 8px;
		--marketplace-active-color: color-mix(in srgb, var(--ui-primary) 78%, var(--ui-text));
		position: sticky;
		top: 0;
		z-index: 5;
		padding: 14px 28px 12px;
		background: color-mix(in srgb, var(--ui-surface) 92%, transparent);
		backdrop-filter: blur(16px);
	}
	.marketplace-toolbar :deep([data-ui-part='toolbar-content']) {
		display: grid;
		grid-template-columns: auto minmax(0, 1fr) auto;
		align-items: center;
		gap: 8px;
		padding: 5px 6px;
		border: 1px solid var(--ui-border);
		border-radius: 12px;
		background: color-mix(in srgb, var(--ui-surface) 36%, light-dark(white, var(--ui-surface)));
	}
	.marketplace-toolbar :deep([data-ui='input']) {
		grid-column: 2;
		grid-row: 1;
		justify-self: end;
		width: min(100%, 310px);
		padding-inline-end: 3px;
	}
	.marketplace-toolbar :deep(input[type='search']::-webkit-search-cancel-button) {
		appearance: none;
	}
	.marketplace-nav,
	.marketplace-tools {
		display: flex;
		align-items: center;
		gap: 4px;
	}
	.marketplace-tools {
		grid-column: 3;
		grid-row: 1;
		--ui-button-text: var(--ui-muted);
	}
	.marketplace-nav__item {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		gap: 6px;
		height: var(--ui-control-height);
		padding: 0 11px;
		border: 1px solid transparent;
		border-radius: var(--ui-button-radius);
		background: transparent;
		color: var(--ui-muted);
		font: inherit;
		font-size: 14px;
		font-weight: 550;
		white-space: nowrap;
		cursor: pointer;
		transition:
			background-color var(--ui-motion-duration, 140ms) ease,
			color var(--ui-motion-duration, 140ms) ease;
	}
	.marketplace-nav__item:hover:not([aria-pressed='true']) {
		background: color-mix(in srgb, var(--ui-text) 6%, transparent);
		color: var(--ui-text);
	}
	.marketplace-nav__item[aria-pressed='true'],
	.marketplace-search-toggle[aria-expanded='true'] {
		--ui-button-background: color-mix(in srgb, var(--ui-primary) 12%, var(--ui-surface));
		--ui-button-border: color-mix(in srgb, var(--ui-primary) 20%, var(--ui-surface));
		--ui-button-text: var(--marketplace-active-color);
	}
	.marketplace-nav__item[aria-pressed='true'] {
		background: var(--ui-button-background);
		border-color: var(--ui-button-border);
		color: var(--ui-button-text);
	}
	.marketplace-search-clear {
		--ui-button-height: calc(var(--ui-control-height) - 8px);
		--ui-button-text: var(--ui-muted);
	}
	.marketplace-content {
		display: flex;
		flex: 1;
		flex-direction: column;
		padding: 0 28px 34px;
	}
	.marketplace-cleanup {
		margin-block-end: 10px;
	}
	@container (max-width: 560px) {
		.marketplace-toolbar {
			--ui-control-height: 44px;
			padding: 11px 16px;
		}
		.marketplace-toolbar :deep([data-ui-part='toolbar-content']) {
			display: flex;
			flex-wrap: wrap;
			gap: 5px 7px;
		}
		.marketplace-nav,
		.marketplace-tools {
			flex: none;
		}
		.marketplace-tools {
			margin-inline-start: auto;
		}
		.marketplace-toolbar :deep([data-ui='input']) {
			order: 1;
			width: 100%;
		}
		.marketplace-content {
			padding: 0 16px 28px;
		}
	}
	@container (max-width: 359px) {
		.marketplace-toolbar :deep([data-ui-part='toolbar-content']) {
			padding-inline: 4px;
			column-gap: 4px;
		}
	}
	.marketplace-managed-summary {
		display: grid;
		gap: 8px;
		margin-bottom: 18px;
	}
	.marketplace-managed-summary p {
		margin: 0;
		overflow-wrap: anywhere;
		color: var(--ui-muted);
		font-size: 13px;
		line-height: 1.6;
	}
	.marketplace-managed-version {
		color: var(--ui-muted);
		font-size: 12px;
		font-weight: 400;
		font-variant-numeric: tabular-nums;
		overflow-wrap: anywhere;
	}
	.marketplace-management-section {
		margin-top: 28px;
	}
	:global(.marketplace-operation-dialog) {
		--ui-dialog-width: 680px;
		block-size: 560px;
	}
	:global(.marketplace-management-dialog),
	:global(.marketplace-management-dialog .marketplace-operation-details) {
		block-size: auto;
	}
	:global(.marketplace-management-dialog [data-empty] .impact-status) {
		min-block-size: calc(100% - 8px);
	}
	.marketplace-uninstall-data {
		--data-accent: var(--ui-muted);
		display: grid;
		grid-template-columns: auto minmax(0, 1fr) auto;
		align-items: center;
		gap: 10px;
		padding: 12px;
		border: 1px solid color-mix(in srgb, var(--data-accent) 28%, var(--ui-border));
		border-radius: 10px;
		background: color-mix(in srgb, var(--data-accent) 7%, var(--ui-surface));
		font-size: 13px;
		font-weight: 600;
		line-height: 1.4;
		cursor: pointer;
	}
	.marketplace-uninstall-data[data-clear] {
		--data-accent: var(--ui-danger);
	}
	.marketplace-uninstall-data > svg {
		color: var(--data-accent);
	}
	.marketplace-uninstall-data:has(:disabled) {
		cursor: default;
	}
	.marketplace-installed-group + .marketplace-installed-group {
		margin-top: 22px;
	}
	.marketplace-installed-group {
		--ui-layout-gap: 10px;
		--ui-section-icon-color: var(--ui-muted);
	}
	.marketplace-installed-group :deep([data-ui-part='section-trigger']) {
		padding-inline: 2px;
	}
	.marketplace-installed-group :deep([data-ui-part='section-trigger']:hover) {
		background: transparent;
	}
	.marketplace-installed-cards {
		display: grid;
		grid-template-columns: repeat(auto-fill, minmax(min(100%, 220px), 1fr));
		gap: 10px;
		margin: 0;
		padding: 0;
		list-style: none;
	}
</style>
