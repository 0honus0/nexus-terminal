<script setup lang="ts">
	import { getOverflowAncestors } from '@floating-ui/vue';
	import {
		AppWindow,
		Blocks,
		ChevronDown,
		ChevronLeft,
		CircleHelp,
		Database,
		Package,
		Puzzle,
		RotateCw,
		Search,
		ShieldAlert,
		SlidersHorizontal,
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
		UiEmptyState,
		UiInput,
		UiList,
		UiListItem,
		UiSection,
		UiSwitch,
		UiToolbar,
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
		marketplacePluginAccent,
	} from './marketplace-presentation.js';

	type MarketplaceTab = 'discover' | 'installed' | 'repositories';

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
	const { t, locale } = useI18n({ useScope: 'global' });
	const root = ref<HTMLElement>();
	const installedCards = useTemplateRef<InstanceType<typeof MarketplaceInstalledCard>[]>('installedCards');
	const content = useTemplateRef<HTMLElement>('content');
	const searchId = useId();
	const searchInput = useTemplateRef<InstanceType<typeof UiInput>>('searchInput');
	const { fadeIn } = useUiMotion();
	const { catalog, repositories } = api;
	const catalogById = computed(() => new Map(catalog.value?.map((plugin) => [plugin.id, plugin])));
	const installedById = computed(() => new Map(installed?.map((plugin) => [plugin.pluginId, plugin])));
	const installedIdSet = computed(() => new Set(installed?.map((plugin) => plugin.pluginId)));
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
	const managedPresentation = computed(() =>
		managedId.value ? presentations.value.get(managedId.value) : undefined,
	);
	const managedConfiguration = computed(() => managedPresentation.value?.configuration);
	const managedLaunch = computed(() => {
		if (!managed.value) return undefined;
		if (managedConfiguration.value) return managedConfiguration.value;
		if (
			managedPresentation.value?.status === 'available' &&
			managed.value.kind === 'application' &&
			managedEntries.value.length === 1
		)
			return managedEntries.value[0];
		return undefined;
	});
	const managedUpdate = computed(() => (managedId.value ? updates.value.get(managedId.value) : undefined));
	const managedName = computed(() =>
		managed.value ? marketplaceInstalledName(managed.value, locale.value, managedEntries.value[0]?.label) : '',
	);
	const managedDescription = computed(() =>
		managed.value ? marketplaceInstalledDescription(managed.value, locale.value) : undefined,
	);
	const managedIcon = computed(
		() =>
			resolvePluginIcon(managed.value?.icon) ??
			managedEntries.value[0]?.icon ??
			(managed.value?.kind === 'application'
				? AppWindow
				: managed.value?.kind === 'extension'
					? Puzzle
					: Package),
	);
	const managedColor = computed(() => {
		if (!managed.value) return undefined;
		const appearance = resolvePluginIconAppearance(managed.value.icon);
		return marketplacePluginAccent(managed.value.icon, managed.value.kind, appearance?.color);
	});
	const clearColor = computed(() => {
		const pack = clearPackage.value;
		const appearance = resolvePluginIconAppearance(pack?.nexus.icon);
		return marketplacePluginAccent(pack?.nexus.icon, pack?.nexus.kind, appearance?.color);
	});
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
	const installLaunchKey = computed(() => {
		const target = installTarget.value;
		if (!target) return undefined;
		const item = installedById.value.get(target.pluginId);
		const presentation = presentations.value.get(target.pluginId);
		if (!item || presentation?.status !== 'available' || item.kind !== 'application') return undefined;
		const entries = applicationsByPlugin.value.get(target.pluginId) ?? [];
		return entries.length === 1 ? entries[0].key : undefined;
	});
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
			launchKey: installLaunchKey.value,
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

	const tabs: readonly MarketplaceTab[] = ['discover', 'installed', 'repositories'];
	const activeTab = ref<MarketplaceTab>('discover');
	const managing = computed(() => activeTab.value === 'installed');
	const discoverPage = ref({ query: '', scrollTop: 0 });
	const installedPage = ref({ query: '', scrollTop: 0 });
	const repositoriesPage = ref({ query: '', scrollTop: 0 });
	const page = computed(() =>
		activeTab.value === 'installed'
			? installedPage.value
			: activeTab.value === 'repositories'
				? repositoriesPage.value
				: discoverPage.value,
	);
	const inDetailView = computed(() => pluginDialogOpen.value || managedOpen.value || builtinOpen.value);
	const query = computed({
		get: () => page.value.query,

		set(value: string) {
			if (value === page.value.query) return;
			page.value.query = value;
			page.value.scrollTop = 0;
			const viewport = scrollViewport();
			if (viewport?.scrollTop) viewport.scrollTo(0, 0);
		},
	});
	const searchLabel = computed(() =>
		t(managing.value ? 'marketplace.tile.searchInstalled' : 'marketplace.tile.search'),
	);
	const detailBackLabel = computed(() =>
		t(activeTab.value === 'installed' ? 'marketplace.installed' : 'marketplace.discover'),
	);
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
					color: marketplacePluginAccent(item.icon, item.kind, appearance?.color),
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
	const collapsedInstalled = ref<Record<string, boolean>>({});

	function isInstalledCollapsed(key: string): boolean {
		return !query.value.trim() && !!collapsedInstalled.value[key];
	}

	function toggleInstalledGroup(key: string): void {
		collapsedInstalled.value[key] = !isInstalledCollapsed(key);
	}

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
			if (!scope.signal.aborted) {
				pendingRepository.value = undefined;
				void discover();
			}
		}
	}

	function inspect(pluginId: string, trigger?: HTMLButtonElement): void {
		page.value.scrollTop = scrollViewport()?.scrollTop ?? 0;
		pluginTrigger = trigger;
		selectedId.value = pluginId;
		managedOpen.value = false;
		builtinOpen.value = false;
		pluginDialogOpen.value = true;
		void nextTick(() => scrollViewport()?.scrollTo(0, 0));
	}

	function restorePluginFocus(): void {
		if (pluginDialogOpen.value) return;
		const trigger = pluginTrigger;
		if (!configuration) pluginTrigger = undefined;
		if (configuration || managedOpen.value || minimized || scope.signal.aborted) return;
		if (!trigger?.isConnected || trigger.disabled) return;
		trigger.focus({ preventScroll: true });
	}

	function manage(pluginId: string): void {
		dismissPluginDialog();
		activeTab.value = 'installed';
		query.value = pluginId;
		emit('refresh');
		inspectInstalled(pluginId);
		managedFocusId = pluginId;
		void readManagement();
		void api.readOperations().catch(() => undefined);
	}

	function inspectInstalled(pluginId: string): void {
		page.value.scrollTop = scrollViewport()?.scrollTop ?? 0;
		if (managedId.value !== pluginId) {
			resetUninstall();
			runtimeChangeOpen.value = false;
		}
		managedFocusId = pluginId;
		managedId.value = pluginId;
		builtinOpen.value = false;
		pluginDialogOpen.value = false;
		managedOpen.value = true;
		void nextTick(() => scrollViewport()?.scrollTo(0, 0));
	}

	function inspectBuiltin(key: string): void {
		page.value.scrollTop = scrollViewport()?.scrollTop ?? 0;
		managedOpen.value = false;
		pluginDialogOpen.value = false;
		managedBuiltinKey.value = key;
		builtinOpen.value = true;
		void nextTick(() => scrollViewport()?.scrollTo(0, 0));
	}

	function closeManagedView(): void {
		const id = managedFocusId;
		managedOpen.value = false;
		builtinOpen.value = false;
		void nextTick(() => {
			scrollViewport()?.scrollTo(0, page.value.scrollTop);
			if (id && activeTab.value === 'installed' && !minimized && !scope.signal.aborted) {
				const card = installedCards.value?.find((item) => item.pluginId === id);
				card?.focusManage();
			}
		});
	}

	function openDependency(pluginId: string): void {
		if (installedById.value.has(pluginId)) {
			if (managedOpen.value) {
				const focusId = managedFocusId ?? managedId.value;
				inspectInstalled(pluginId);
				managedFocusId = focusId;
			} else manage(pluginId);
			return;
		}
		managedOpen.value = false;
		dismissPluginDialog();
		setTab('discover');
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

	async function startInstallation(
		source: MarketplacePlanInstall,
		{
			requireConfirmation = false,
			trigger,
			retry = false,
		}: { requireConfirmation?: boolean; trigger?: HTMLButtonElement; retry?: boolean } = {},
	): Promise<void> {
		if (planning.value || activeIds.value.has(source.pluginId)) return;
		if (!pluginDialogOpen.value) {
			page.value.scrollTop = scrollViewport()?.scrollTop ?? 0;
			pluginTrigger = trigger;
		}
		resetInstallation();
		selectedId.value = source.pluginId;
		planning.value = true;
		installTarget.value = source;
		manualConfirmation.value = requireConfirmation;
		managedOpen.value = false;
		builtinOpen.value = false;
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
			if (!signal.aborted && !minimized && pluginDialogOpen.value) {
				if (result.options?.length) {
					manualConfirmation.value = true;
					installTarget.value = { ...installTarget.value!, optionalServices: result.optionalServices ?? [] };
				}
				plan.value = result;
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
		if (!requireInstallConfirmation.value && result.steps.length && !result.blockers.length)
			await submit({ action: 'install', plan: result });
	}

	function retryInstallation(clearOptional = false): void {
		const target = installTarget.value;
		if (!target) return;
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
		if (!pluginDialogOpen.value || scope.signal.aborted) return;
		const closed = openConfigurationApplication(key);
		if (!closed || closed.aborted || configuration) return;
		const request = new AbortController();
		configuration = request;
		closed.addEventListener(
			'abort',
			() => {
				configuration = undefined;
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
		void nextTick(() => {
			scrollViewport()?.scrollTo(0, page.value.scrollTop);
			restorePluginFocus();
		});
	}

	function scrollViewport(): HTMLElement | undefined {
		if (!root.value) return;
		const [viewport] = getOverflowAncestors(root.value);
		if (viewport instanceof HTMLElement) return viewport;
	}

	function finishInstallation(): void {
		dismissPluginDialog();
		setTab('discover');
		void readManagement();
	}

	function openInstalledFromProgress(key: string): void {
		emit('openApplication', key);
		finishInstallation();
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
		confirmingUninstall.value = true;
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

	function setTab(next: MarketplaceTab): void {
		if (activeTab.value === next) return;
		activeTab.value = next;
		if (next === 'installed') refreshManagement();
	}

	function navigate(event: KeyboardEvent): void {
		if (event.altKey || event.metaKey || event.ctrlKey || event.isComposing) return;
		if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return;
		const buttons = [...(event.currentTarget as HTMLElement).querySelectorAll('button')];
		const current = tabs.indexOf(activeTab.value);
		const nextIndex =
			event.key === 'Home'
				? 0
				: event.key === 'End'
					? tabs.length - 1
					: event.key === 'ArrowRight'
						? (current + 1) % tabs.length
						: (current - 1 + tabs.length) % tabs.length;
		event.preventDefault();
		setTab(tabs[nextIndex]);
		buttons[nextIndex]?.focus({ preventScroll: true });
	}

	function clearSearch(): void {
		query.value = '';
		searchInput.value?.focus({ preventScroll: true });
	}

	function handleSearchEscape(event: KeyboardEvent): void {
		if (!query.value || event.defaultPrevented || event.isComposing) return;
		event.stopPropagation();
		event.preventDefault();
		clearSearch();
	}

	function handleViewEscape(event: KeyboardEvent): void {
		if (event.defaultPrevented || event.isComposing || runtimeChangeOpen.value || clearOpen.value) return;
		if (confirmingUninstall.value) {
			cancelUninstall(event);
			return;
		}
		if (managedOpen.value || builtinOpen.value) {
			event.preventDefault();
			closeManagedView();
		} else if (pluginDialogOpen.value && !installOperation.value) {
			event.preventDefault();
			dismissPluginDialog();
		}
	}

	// 复用窗口的滚动区域。切换前记录旧列表，等新列表完成布局再恢复位置。
	watch(
		page,
		(_, previous) => {
			if (!inDetailView.value) previous.scrollTop = scrollViewport()?.scrollTop ?? 0;
		},
		{ flush: 'sync' },
	);
	watch(
		page,
		(current) => {
			if (minimized || inDetailView.value) return;
			scrollViewport()?.scrollTo(0, current.scrollTop);
			if (content.value) fadeIn(content.value);
		},
		{ flush: 'post' },
	);
</script>

<template>
	<div ref="root" class="marketplace-app" @keydown.esc="handleViewEscape">
		<UiToolbar v-if="!inDetailView" v-toast-boundary class="marketplace-toolbar" @keydown.esc="handleSearchEscape">
			<div class="marketplace-toolbar__inner" :class="{ 'is-no-search': activeTab === 'repositories' }">
				<div class="marketplace-nav" role="group" :aria-label="t('marketplace.title')" @keydown="navigate">
					<button
						type="button"
						class="marketplace-nav__item"
						:aria-pressed="activeTab === 'discover'"
						@click="setTab('discover')"
					>
						{{ t('marketplace.discover') }}
					</button>
					<button
						type="button"
						class="marketplace-nav__item"
						:aria-label="t('marketplace.tile.manage')"
						:aria-pressed="activeTab === 'installed'"
						@click="setTab('installed')"
					>
						{{ t('marketplace.installed') }}
					</button>
					<button
						type="button"
						class="marketplace-nav__item"
						:aria-label="t('marketplace.repositories')"
						:aria-pressed="activeTab === 'repositories'"
						@click="setTab('repositories')"
					>
						{{ t('marketplace.repositoriesTab') }}
					</button>
				</div>

				<div class="marketplace-tools" :class="{ 'is-refresh-only': activeTab === 'repositories' }">
					<UiInput
						v-if="activeTab !== 'repositories'"
						:id="searchId"
						ref="searchInput"
						v-model="query"
						type="search"
						enterkeyhint="search"
						autocapitalize="none"
						:spellcheck="false"
						:placeholder="t('marketplace.searchPlaceholder')"
						:aria-label="searchLabel"
					>
						<template #leading>
							<Search :size="15" :stroke-width="2" aria-hidden="true" />
						</template>
						<template v-if="query" #trailing>
							<UiButton
								class="marketplace-search-clear"
								appearance="ghost"
								icon-only
								:aria-label="t('marketplace.clearSearch')"
								@click="clearSearch"
							>
								<X :size="14" aria-hidden="true" />
							</UiButton>
						</template>
					</UiInput>
					<UiButton
						class="marketplace-refresh"
						appearance="ghost"
						icon-only
						:aria-label="t('marketplace.refresh')"
						:loading="refreshing || (managing && loading)"
						@click="refresh()"
					>
						<RotateCw :size="16" aria-hidden="true" />
					</UiButton>
				</div>
			</div>
		</UiToolbar>

		<div ref="content" class="marketplace-content">
			<div class="marketplace-content__inner">
				<!-- 窗口内插件详情与安装视图 -->
				<MarketplacePluginDialog
					v-show="pluginDialogOpen"
					:open="pluginDialogOpen"
					:plugin="selected"
					:catalog="catalog"
					:repositories="repositories"
					:installed="selectedInstalled"
					:installed-ids="installedIdSet"
					:update="selectedId ? updates.get(selectedId) : undefined"
					:installing="planning || (!!selectedId && activeIds.has(selectedId))"
					:installation="installation"
					:back-label="detailBackLabel"
					:dependency-name="dependencyName"
					@update:open="!$event && dismissPluginDialog()"
					@manage="manage"
					@install="startInstallation"
					@confirm-install="confirmInstall"
					@select-optional="selectOptional"
					@retry="retryInstallation()"
					@clear-optional="retryInstallation(true)"
					@configure="openConfiguration"
					@open-application="openInstalledFromProgress"
					@back-to-details="resetInstallation()"
					@finish="finishInstallation"
				/>

				<!-- 窗口内已安装插件管理视图 -->
				<div
					v-if="managedOpen && managed"
					class="manage-view"
					role="region"
					:aria-label="managedName || t('marketplace.manageInstalled')"
				>
					<div class="manage-view__inner">
						<button type="button" class="manage-back-link" @click="closeManagedView">
							<ChevronLeft :size="16" :stroke-width="2" aria-hidden="true" />
							<span>{{ t('marketplace.installed') }}</span>
						</button>

						<header
							class="manage-hero"
							:class="{ 'is-disabled': !managed.enabled }"
							:style="managedColor ? { '--_manage-accent': managedColor } : undefined"
						>
							<span
								class="manage-hero__icon"
								:class="{ 'is-disabled': !managed.enabled }"
								aria-hidden="true"
							>
								<component :is="managedIcon" :size="32" :stroke-width="1.8" />
							</span>
							<div class="manage-hero__body" data-ui-selection="text">
								<div class="manage-hero__title">
									<h2>{{ managedName }}</h2>
									<span v-if="managed.kind" class="manage-hero__chip">
										{{ t('marketplace.kind.' + managed.kind) }}
									</span>
									<span class="manage-hero__ver">v{{ managed.version }}</span>
									<span
										class="manage-hero__state"
										:class="managed.enabled ? 'is-active' : 'is-disabled'"
									>
										{{
											t(
												managed.enabled
													? 'marketplace.statusRunning'
													: 'marketplace.status.disabled',
											)
										}}
									</span>
								</div>
								<p v-if="managedDescription" class="manage-hero__desc">{{ managedDescription }}</p>
								<div class="manage-hero__meta">{{ managed.pluginId }}</div>
							</div>
							<div
								v-if="!confirmingUninstall && (managedUpdate || managedLaunch)"
								class="manage-hero__actions"
							>
								<UiButton
									v-if="managedUpdate"
									class="manage-hero__primary"
									tone="primary"
									appearance="solid"
									:disabled="planning || activeIds.has(managed.pluginId)"
									@click="
										startInstallation(managedUpdate, {
											requireConfirmation: true,
											trigger: $event.currentTarget as HTMLButtonElement,
										})
									"
								>
									{{ t('marketplace.updateVersion', { version: managedUpdate.version }) }}
								</UiButton>
								<UiButton
									v-if="managedLaunch"
									class="manage-hero__open"
									appearance="soft"
									:disabled="activeIds.has(managed.pluginId)"
									@click="emit('openApplication', managedLaunch.key)"
								>
									{{
										t(
											managedConfiguration
												? 'marketplace.configureApplication'
												: 'marketplace.openApp',
										)
									}}
								</UiButton>
							</div>
						</header>

						<!-- 卸载确认卡片 -->
						<section v-if="confirmingUninstall" class="manage-card manage-card--danger">
							<div class="manage-card__head">
								<div class="manage-card__title">
									<span class="manage-card__icon manage-card__icon--danger" aria-hidden="true">
										<ShieldAlert :size="16" :stroke-width="2" />
									</span>
									<h3>{{ t('marketplace.uninstall') }}</h3>
								</div>
							</div>
							<div class="manage-card__body manage-uninstall-body">
								<label
									:for="uninstallDataId"
									class="marketplace-uninstall-data"
									:data-clear="clearOnUninstall || undefined"
									:data-disabled="
										!!currentUninstallPlan?.required || activeIds.has(managed.pluginId) || undefined
									"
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
							</div>
							<footer class="manage-card__footer">
								<UiButton @click="uninstallSubmitting ? closeManagedView() : cancelUninstall()">
									{{ t(uninstallSubmitting ? 'marketplace.close' : 'marketplace.cancel') }}
								</UiButton>
								<MarketplaceOperationButton
									:tone="retryUninstall ? 'primary' : 'danger'"
									appearance="solid"
									:pending="uninstallLoading || uninstallSubmitting"
									:disabled="
										!uninstallSubmitting &&
										(!!currentUninstallPlan?.required || activeIds.has(managed.pluginId))
									"
									@click="confirmUninstall"
								>
									{{ t(retryUninstall ? 'marketplace.retryImpact' : 'marketplace.confirm') }}
								</MarketplaceOperationButton>
							</footer>
						</section>

						<!-- 常规双卡控制中心 -->
						<div
							v-else
							class="manage-grid"
							:style="managedColor ? { '--_manage-accent': managedColor } : undefined"
						>
							<!-- 左卡：运行与展示 -->
							<section class="manage-card">
								<div class="manage-card__head">
									<div class="manage-card__title">
										<span class="manage-card__icon" aria-hidden="true">
											<SlidersHorizontal :size="16" :stroke-width="2" />
										</span>
										<h3>{{ t('marketplace.controlsSection') }}</h3>
									</div>
								</div>
								<div class="manage-card__rows">
									<div class="manage-panel__row">
										<div class="manage-panel__label">
											<strong>{{ t('marketplace.enablePlugin') }}</strong>
											<span>{{ t('marketplace.enablePluginHint') }}</span>
										</div>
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
									</div>

									<template v-if="managed.enabled && managedEntries.length">
										<div
											v-for="entry in managedEntries"
											:key="entry.key"
											class="manage-panel__row"
											:class="{ 'is-disabled': managedBlocks.length > 0 }"
										>
											<div class="manage-panel__label">
												<strong>{{ t('marketplace.showOnHome') }}</strong>
												<span>{{
													managedEntries.length > 1
														? entry.label
														: t('marketplace.showOnHomeHint')
												}}</span>
											</div>
											<UiSwitch
												:model-value="entry.visible"
												:disabled="managedBlocks.length > 0"
												:aria-label="
													managedEntries.length > 1
														? t('marketplace.showOnHomeNamed', { name: entry.label })
														: t('marketplace.showOnHome')
												"
												@update:model-value="
													(value) => emit('showApplication', entry.key, value)
												"
											/>
										</div>
									</template>
									<div v-else class="manage-panel__row is-disabled">
										<div class="manage-panel__label">
											<strong>{{ t('marketplace.showOnHome') }}</strong>
											<span>{{
												t(
													!managed.enabled && managed.kind === 'application'
														? 'marketplace.showOnHomeHint'
														: 'marketplace.showOnHomeUnavailable',
												)
											}}</span>
										</div>
										<UiSwitch
											:model-value="false"
											disabled
											:aria-label="t('marketplace.showOnHome')"
										/>
									</div>
								</div>
							</section>

							<!-- 右卡：版本与维护 -->
							<section class="manage-card">
								<div class="manage-card__head">
									<div class="manage-card__title">
										<span class="manage-card__icon" aria-hidden="true">
											<Package :size="16" :stroke-width="2" />
										</span>
										<h3>{{ t('marketplace.maintenanceSection') }}</h3>
									</div>
								</div>
								<div class="manage-card__body manage-maint-body">
									<dl class="manage-specs">
										<div class="manage-spec">
											<dt>{{ t('marketplace.currentVersionLabel') }}</dt>
											<dd>v{{ managed.version }}</dd>
										</div>
										<div class="manage-spec">
											<dt>{{ t('marketplace.statusLabel') }}</dt>
											<dd>
												{{
													t(
														managed.enabled
															? 'marketplace.statusRunning'
															: 'marketplace.status.disabled',
													)
												}}
											</dd>
										</div>
										<div v-if="managed.kind" class="manage-spec">
											<dt>{{ t('marketplace.pluginType') }}</dt>
											<dd>{{ t('marketplace.kind.' + managed.kind) }}</dd>
										</div>
									</dl>

									<div v-if="managedUpdate" class="manage-update-callout">
										<div class="manage-panel__label">
											<strong>{{ t('marketplace.updateAvailable') }}</strong>
											<span>{{
												t('marketplace.updateAvailableHint', { version: managedUpdate.version })
											}}</span>
										</div>
										<UiButton
											class="manage-panel__pill"
											appearance="soft"
											tone="primary"
											density="compact"
											:disabled="planning || activeIds.has(managed.pluginId)"
											@click="
												startInstallation(managedUpdate, {
													requireConfirmation: true,
													trigger: $event.currentTarget as HTMLButtonElement,
												})
											"
										>
											{{ t('marketplace.confirmUpdate') }}
										</UiButton>
									</div>

									<div class="manage-danger-row">
										<div class="manage-panel__label">
											<strong>{{ t('marketplace.uninstall') }}</strong>
											<span>{{ t('marketplace.uninstallHint') }}</span>
										</div>
										<UiButton
											ref="uninstallTrigger"
											class="manage-panel__pill manage-panel__pill--danger"
											appearance="soft"
											tone="danger"
											density="compact"
											:disabled="activeIds.has(managed.pluginId)"
											@click="prepareUninstall(managed)"
										>
											{{ t('marketplace.uninstall') }}
										</UiButton>
									</div>
								</div>
							</section>
						</div>

						<MarketplaceDependencyTable
							v-if="!confirmingUninstall && managedBlocks.length"
							ref="managedDependencyTable"
							:rows="managedBlocks"
							@recover="openDependency"
						/>
					</div>
				</div>

				<!-- 窗口内本体内置应用管理视图 -->
				<div
					v-else-if="builtinOpen && managedBuiltin"
					class="manage-view"
					role="region"
					:aria-label="managedBuiltin.label"
				>
					<div class="manage-view__inner">
						<button type="button" class="manage-back-link" @click="closeManagedView">
							<ChevronLeft :size="16" :stroke-width="2" aria-hidden="true" />
							<span>{{ t('marketplace.installed') }}</span>
						</button>

						<header
							class="manage-hero"
							:style="managedBuiltin.color ? { '--_manage-accent': managedBuiltin.color } : undefined"
						>
							<span class="manage-hero__icon" aria-hidden="true">
								<component :is="managedBuiltin.icon ?? Blocks" :size="32" :stroke-width="1.8" />
							</span>
							<div class="manage-hero__body" data-ui-selection="text">
								<div class="manage-hero__title">
									<h2>{{ managedBuiltin.label }}</h2>
									<span class="manage-hero__chip">{{ t('marketplace.builtin') }}</span>
									<span class="manage-hero__ver">v{{ managedBuiltin.version }}</span>
								</div>
								<p class="manage-hero__desc">{{ managedBuiltin.description }}</p>
							</div>
							<div class="manage-hero__actions">
								<UiButton
									class="manage-hero__open"
									appearance="soft"
									@click="emit('openApplication', managedBuiltin.key)"
								>
									{{ t('marketplace.openApp') }}
								</UiButton>
							</div>
						</header>

						<section
							class="manage-card"
							:style="managedBuiltin.color ? { '--_manage-accent': managedBuiltin.color } : undefined"
						>
							<div class="manage-card__head">
								<div class="manage-card__title">
									<span class="manage-card__icon" aria-hidden="true">
										<SlidersHorizontal :size="16" :stroke-width="2" />
									</span>
									<h3>{{ t('marketplace.controlsSection') }}</h3>
								</div>
							</div>
							<div class="manage-card__rows">
								<div class="manage-panel__row">
									<div class="manage-panel__label">
										<strong>{{ t('marketplace.showOnHome') }}</strong>
										<span>{{ t('marketplace.showOnHomeHint') }}</span>
									</div>
									<UiSwitch
										:model-value="managedBuiltin.visible"
										:aria-label="t('marketplace.showOnHome')"
										@update:model-value="
											(visible) =>
												managedBuiltin && emit('showApplication', managedBuiltin.key, visible)
										"
									/>
								</div>
							</div>
						</section>
					</div>
				</div>

				<!-- 列表态：发现 / 已安装 / 仓库 -->
				<template v-else-if="!pluginDialogOpen">
					<MarketplaceDiscover
						v-if="activeTab === 'discover'"
						:plugins="catalog"
						:installed="installed"
						:repositories="repositories"
						:query="query"
						:refreshing="refreshing || (loading && installed === undefined)"
						@clear-search="clearSearch()"
						@inspect="inspect"
					/>

					<template v-else-if="activeTab === 'installed'">
						<MarketplaceNotice
							v-if="api.restartRequired"
							class="marketplace-cleanup"
							role="status"
							:notice="t('marketplace.restartCleanup')"
						/>
						<UiEmptyState
							v-if="results?.length === 0 && !builtinResults.length"
							:icon="Package"
							:title="t(query.trim() ? 'marketplace.noMatchingPlugins' : 'marketplace.tile.empty')"
						>
							<template v-if="query.trim()" #default>
								<UiButton @click="clearSearch()">{{ t('marketplace.clearSearch') }}</UiButton>
							</template>
						</UiEmptyState>
						<template v-else>
							<section
								v-for="group in installedGroups"
								v-show="group.items.length"
								:key="group.kind ?? 'unknown'"
								class="marketplace-installed-group"
								:data-kind="group.kind ?? 'unknown'"
							>
								<h2 class="marketplace-group-heading">
									<button
										type="button"
										class="marketplace-group-toggle"
										:aria-expanded="!isInstalledCollapsed(group.kind ?? 'unknown')"
										@click="toggleInstalledGroup(group.kind ?? 'unknown')"
									>
										<span class="marketplace-group-toggle__label">
											{{ t('marketplace.installedGroup.' + (group.kind ?? 'unknown')) }}
										</span>
										<span class="marketplace-group-toggle__meta" aria-hidden="true">
											<span class="marketplace-group-toggle__count">{{
												group.items.length
											}}</span>
											<ChevronDown
												class="marketplace-group-toggle__chevron"
												:size="15"
												:stroke-width="2"
											/>
										</span>
									</button>
								</h2>
								<ul
									v-if="!isInstalledCollapsed(group.kind ?? 'unknown')"
									class="marketplace-installed-cards"
								>
									<MarketplaceInstalledCard
										v-for="{
											item,
											name,
											icon,
											color,
											status,
											launch,
											update,
											recovery,
										} in group.items"
										:key="item.pluginId"
										ref="installedCards"
										:plugin-id="item.pluginId"
										:name="name"
										:description="marketplaceInstalledDescription(item, locale)"
										:icon="icon"
										:color="color"
										:kind="item.kind"
										:version="item.version"
										:status="status"
										:recovery="recovery"
										:update-version="update?.version"
										:update-disabled="planning || activeIds.has(item.pluginId)"
										:action-busy="activeIds.has(item.pluginId)"
										:openable="!!launch"
										@manage="inspectInstalled(item.pluginId)"
										@open="launch && emit('openApplication', launch.key)"
										@enable="
											submit({ action: 'set-enabled', pluginId: item.pluginId, enabled: true })
										"
										@recover="recoverInstalled(item.pluginId, recovery?.block)"
										@update="
											update &&
											startInstallation(update, { requireConfirmation: true, trigger: $event })
										"
									/>
								</ul>
							</section>

							<section v-if="builtinResults.length" class="marketplace-installed-group">
								<h2 class="marketplace-group-heading">
									<button
										type="button"
										class="marketplace-group-toggle"
										:aria-expanded="!isInstalledCollapsed('builtin')"
										@click="toggleInstalledGroup('builtin')"
									>
										<span class="marketplace-group-toggle__label">{{
											t('marketplace.builtin')
										}}</span>
										<span class="marketplace-group-toggle__meta" aria-hidden="true">
											<span class="marketplace-group-toggle__count">{{
												builtinResults.length
											}}</span>
											<ChevronDown
												class="marketplace-group-toggle__chevron"
												:size="15"
												:stroke-width="2"
											/>
										</span>
									</button>
								</h2>
								<ul v-if="!isInstalledCollapsed('builtin')" class="marketplace-installed-cards">
									<MarketplaceInstalledCard
										v-for="item in builtinResults"
										:key="item.key"
										:name="item.label"
										:description="item.description"
										:icon="item.icon"
										:color="item.color"
										:version="item.version"
										kind="application"
										status="available"
										builtin
										openable
										@manage="inspectBuiltin(item.key)"
										@open="emit('openApplication', item.key)"
									/>
								</ul>
							</section>
						</template>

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
											:disabled="
												state === 'installing' || planning || activeIds.has(target.pluginId)
											"
											:loading="state === 'installing'"
											:aria-label="
												state === 'installing'
													? t('marketplace.attemptState.installing')
													: undefined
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
										>
											{{ t('marketplace.dismissAttempt') }}
										</UiButton>
									</template>
								</UiListItem>
							</UiList>
						</UiSection>
					</template>

					<MarketplaceRepositories
						v-else
						v-model:url="repositoryUrl"
						:api="api"
						:repositories="repositories"
						:minimized="minimized"
						:log="log"
						:pending="pendingRepository"
						:change="changeRepository"
					/>
				</template>
			</div>
		</div>

		<!-- 安全确认弹窗（停用影响确认 & 永久清除保留数据） -->
		<MarketplaceActionDialog
			v-if="runtimeChange"
			v-model:open="runtimeChangeOpen"
			class="marketplace-management-dialog"
			:title="t('marketplace.disableConfirmTitle')"
			:name="managedName || marketplaceLabel(runtimeChange.pluginId)"
			:plugin-id="runtimeChange.pluginId"
			:version="managed?.version"
			:icon="managedIcon"
			:color="managedColor"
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
				<UiButton @click="runtimeChangeOpen = false">
					{{ t(runtimeSubmitting ? 'marketplace.close' : 'marketplace.cancel') }}
				</UiButton>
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
			:color="clearColor"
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
		--marketplace-stream-width: 1360px;
		--_market-bg-top: light-dark(
			color-mix(in srgb, var(--ui-primary) 4.5%, #faf9fd),
			color-mix(in srgb, var(--ui-primary) 7%, #1c1926)
		);
		--_market-bg-bottom: light-dark(
			color-mix(in srgb, var(--ui-primary) 2.5%, #f2f3f9),
			color-mix(in srgb, var(--ui-primary) 4%, #15131e)
		);
		position: relative;
		isolation: isolate;
		display: flex;
		flex: 1 0 auto;
		flex-direction: column;
		min-height: 100%;
		container-type: inline-size;
		background:
			radial-gradient(
				ellipse 68% 44% at 10% 0%,
				light-dark(
					color-mix(in srgb, var(--ui-primary) 12%, transparent),
					color-mix(in srgb, var(--ui-primary) 18%, transparent)
				),
				transparent 64%
			),
			radial-gradient(
				ellipse 58% 42% at 92% 4%,
				light-dark(rgba(138, 198, 240, 0.16), rgba(44, 120, 168, 0.14)),
				transparent 60%
			),
			radial-gradient(
				ellipse 54% 46% at 84% 92%,
				light-dark(rgba(232, 168, 206, 0.14), rgba(146, 62, 112, 0.11)),
				transparent 64%
			),
			radial-gradient(
					circle,
					light-dark(rgba(96, 82, 134, 0.065), rgba(206, 194, 236, 0.06)) 1px,
					transparent 1px
				)
				0 0 / 26px 26px,
			linear-gradient(180deg, var(--_market-bg-top) 0%, var(--_market-bg-bottom) 100%);
		background-attachment: local;
	}

	/* 顶部悬浮磨砂胶囊导航（去通栏底边框，避免与窗口顶栏形成双层割裂） */
	.marketplace-toolbar {
		--ui-control-height: 36px;
		--ui-button-radius: 999px;
		position: sticky;
		top: 0;
		z-index: 10;
		padding: 14px 28px 12px;
		background: linear-gradient(
			180deg,
			color-mix(in srgb, var(--_market-bg-top) 92%, transparent) 0%,
			color-mix(in srgb, var(--_market-bg-top) 74%, transparent) 72%,
			transparent 100%
		);
		backdrop-filter: blur(10px);
		-webkit-backdrop-filter: blur(10px);
		border-bottom: 0;
	}
	.marketplace-toolbar :deep([data-ui-part='toolbar-content']) {
		display: block;
		padding: 0;
		border: 0;
		border-radius: 0;
		background: transparent;
		box-shadow: none;
	}
	.marketplace-toolbar__inner {
		width: 100%;
		max-width: var(--marketplace-stream-width);
		margin: 0 auto;
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 10px 14px;
	}
	.marketplace-nav {
		display: inline-flex;
		align-items: center;
		gap: 2px;
		padding: 3px;
		border-radius: 999px;
		background: light-dark(rgba(255, 255, 255, 0.78), rgba(38, 34, 54, 0.8));
		border: 1px solid light-dark(rgba(255, 255, 255, 0.94), rgba(255, 255, 255, 0.1));
		box-shadow:
			0 6px 18px -8px light-dark(rgba(48, 36, 84, 0.15), rgba(0, 0, 0, 0.44)),
			0 1px 2px light-dark(rgba(48, 36, 84, 0.05), rgba(0, 0, 0, 0.24)),
			inset 0 1px 0 light-dark(rgba(255, 255, 255, 0.98), rgba(255, 255, 255, 0.08));
		flex: none;
	}
	.marketplace-nav__item {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		height: 30px;
		padding: 0 15px;
		border: 0;
		border-radius: 999px;
		background: transparent;
		color: var(--ui-muted);
		font: inherit;
		font-size: 13px;
		font-weight: 560;
		white-space: nowrap;
		cursor: pointer;
		transition:
			background-color 150ms ease,
			color 150ms ease,
			box-shadow 150ms ease;
	}
	.marketplace-nav__item:hover:not([aria-pressed='true']) {
		color: var(--ui-text);
	}
	.marketplace-nav__item[aria-pressed='true'] {
		background: light-dark(
			color-mix(in srgb, var(--ui-primary) 13%, #ffffff),
			color-mix(in srgb, var(--ui-primary) 26%, var(--ui-surface))
		);
		color: var(--ui-primary);
		font-weight: 660;
		box-shadow: 0 2px 6px -2px color-mix(in srgb, var(--ui-primary) 26%, transparent);
	}
	.marketplace-tools {
		display: flex;
		align-items: center;
		justify-content: flex-end;
		gap: 8px;
		flex: 0 1 260px;
		min-inline-size: 0;
		--ui-button-text: var(--ui-muted);
	}
	.marketplace-toolbar :deep([data-ui='input']) {
		--ui-control-height: 36px;
		--ui-control-radius: 999px;
		--ui-control-padding-inline: 11px;
		flex: 1 1 0;
		width: 214px;
		min-inline-size: 96px;
		max-inline-size: 214px;
		border-radius: 999px;
		border-color: light-dark(rgba(255, 255, 255, 0.94), rgba(255, 255, 255, 0.1));
		background: light-dark(rgba(255, 255, 255, 0.78), rgba(38, 34, 54, 0.8));
		box-shadow:
			0 6px 18px -8px light-dark(rgba(48, 36, 84, 0.14), rgba(0, 0, 0, 0.44)),
			0 1px 2px light-dark(rgba(48, 36, 84, 0.05), rgba(0, 0, 0, 0.24)),
			inset 0 1px 0 light-dark(rgba(255, 255, 255, 0.98), rgba(255, 255, 255, 0.08));
		padding-inline: 12px 6px;
		transition:
			background-color 150ms ease,
			border-color 150ms ease,
			box-shadow 150ms ease;
	}
	.marketplace-toolbar :deep([data-ui='input']:focus-within) {
		background: light-dark(#ffffff, var(--ui-surface));
		border-color: color-mix(in srgb, var(--ui-primary) 46%, var(--ui-border));
		box-shadow:
			0 0 0 3px color-mix(in srgb, var(--ui-primary) 14%, transparent),
			0 6px 18px -8px light-dark(rgba(48, 36, 84, 0.16), rgba(0, 0, 0, 0.48));
	}
	.marketplace-toolbar :deep(input[type='search']::-webkit-search-cancel-button) {
		appearance: none;
	}
	.marketplace-search-clear {
		--ui-button-height: 24px;
		--ui-button-text: var(--ui-muted);
	}
	.marketplace-refresh {
		--ui-button-height: 36px;
		--ui-button-radius: 999px;
		--ui-button-background: light-dark(rgba(255, 255, 255, 0.78), rgba(38, 34, 54, 0.8));
		--ui-button-border: light-dark(rgba(255, 255, 255, 0.94), rgba(255, 255, 255, 0.1));
		--ui-button-shadow:
			0 6px 18px -8px light-dark(rgba(48, 36, 84, 0.14), rgba(0, 0, 0, 0.44)),
			0 1px 2px light-dark(rgba(48, 36, 84, 0.05), rgba(0, 0, 0, 0.24)),
			inset 0 1px 0 light-dark(rgba(255, 255, 255, 0.98), rgba(255, 255, 255, 0.08));
		--ui-button-hover-background: light-dark(#ffffff, color-mix(in srgb, var(--ui-primary) 14%, var(--ui-surface)));
		--ui-button-hover-border: color-mix(in srgb, var(--ui-primary) 26%, transparent);
		--ui-button-hover-text: var(--ui-primary);
		flex: none;
	}

	/* 单列居中主内容区 */
	.marketplace-content {
		display: flex;
		flex: 1;
		flex-direction: column;
		padding: 12px 28px 36px;
	}
	.marketplace-content__inner {
		width: 100%;
		max-width: var(--marketplace-stream-width);
		margin: 0 auto;
		display: flex;
		flex: 1;
		flex-direction: column;
	}
	.marketplace-cleanup {
		margin-block: 4px 10px;
	}
	.marketplace-installed-group + .marketplace-installed-group {
		margin-top: 4px;
	}
	.marketplace-group-heading {
		margin: 0;
		line-height: 1;
	}
	.marketplace-group-toggle {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 10px;
		width: calc(100% + 16px);
		margin: 0 -8px;
		padding: 6px 8px;
		border: 0;
		border-radius: 10px;
		background: transparent;
		color: var(--ui-text);
		font: inherit;
		text-align: start;
		cursor: pointer;
		transition: background-color 140ms ease;
	}
	.marketplace-group-toggle:hover {
		background: color-mix(in srgb, var(--ui-text) 4.5%, transparent);
	}
	.marketplace-group-toggle:focus-visible {
		outline: 2px solid color-mix(in srgb, var(--ui-primary) 55%, transparent);
		outline-offset: -2px;
	}
	.marketplace-group-toggle__label {
		font-size: 13.5px;
		font-weight: 680;
		letter-spacing: -0.012em;
		line-height: 1.3;
	}
	.marketplace-group-toggle__meta {
		display: inline-flex;
		align-items: center;
		gap: 5px;
		color: var(--ui-muted);
		flex: none;
	}
	.marketplace-group-toggle__count {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		min-inline-size: 20px;
		block-size: 20px;
		padding: 0 6px;
		border-radius: 999px;
		background: color-mix(in srgb, var(--ui-text) 5.5%, transparent);
		font-size: 11.5px;
		font-weight: 620;
		font-variant-numeric: tabular-nums;
	}
	.marketplace-group-toggle__chevron {
		transition: transform 180ms cubic-bezier(0.22, 1, 0.36, 1);
	}
	.marketplace-group-toggle[aria-expanded='false'] .marketplace-group-toggle__chevron {
		transform: rotate(-90deg);
	}
	.marketplace-installed-cards {
		display: flex;
		flex-direction: column;
		margin: 6px 0 14px;
		padding: 0;
		list-style: none;
	}
	.marketplace-management-section {
		margin-top: 26px;
	}

	/* 窗口内管理页（与详情安装页共享柔光产品头图 + 双卡控制中心） */
	.manage-view {
		width: 100%;
		padding: 14px 0 38px;
		animation: manage-view-in 210ms cubic-bezier(0.22, 1, 0.36, 1);
	}
	@keyframes manage-view-in {
		from {
			opacity: 0;
			transform: translate3d(10px, 0, 0);
		}
		to {
			opacity: 1;
			transform: translate3d(0, 0, 0);
		}
	}
	@media (prefers-reduced-motion: reduce) {
		.manage-view {
			animation: none;
		}
	}
	.manage-view__inner {
		width: 100%;
		max-width: 1060px;
		margin: 0 auto;
		display: flex;
		flex-direction: column;
		gap: 18px;
	}
	.manage-back-link {
		display: inline-flex;
		align-items: center;
		gap: 4px;
		width: fit-content;
		height: 30px;
		padding: 0 10px 0 4px;
		margin-inline-start: -6px;
		border: 0;
		border-radius: 999px;
		background: transparent;
		color: var(--ui-muted);
		font: inherit;
		font-size: 13px;
		font-weight: 560;
		cursor: pointer;
		transition:
			background-color 140ms ease,
			color 140ms ease;
	}
	.manage-back-link:hover {
		background: color-mix(in srgb, var(--ui-text) 6%, transparent);
		color: var(--ui-text);
	}

	/* 顶部柔彩马卡龙产品头图横幅 */
	.manage-hero {
		--_manage-accent: var(--ui-primary);
		--_ink: light-dark(
			color-mix(in srgb, var(--_manage-accent) 44%, #1f192d),
			color-mix(in srgb, var(--_manage-accent) 16%, #f4f1fb)
		);
		--_muted: light-dark(
			color-mix(in srgb, var(--_manage-accent) 30%, #554c68),
			color-mix(in srgb, var(--_manage-accent) 24%, #beb6d2)
		);
		--_edge: light-dark(
			color-mix(in srgb, var(--_manage-accent) 28%, transparent),
			color-mix(in srgb, var(--_manage-accent) 28%, transparent)
		);
		position: relative;
		isolation: isolate;
		overflow: hidden;
		display: grid;
		grid-template-columns: auto minmax(0, 1fr) auto;
		align-items: center;
		gap: 22px;
		padding: 26px 30px;
		border-radius: var(--ui-tile-radius, 22px);
		background: linear-gradient(
			150deg,
			light-dark(
				color-mix(in srgb, var(--_manage-accent) 10%, #ffffff),
				color-mix(in srgb, var(--_manage-accent) 21%, #1d1a2c)
			),
			light-dark(
				color-mix(in srgb, var(--_manage-accent) 20%, #ffffff),
				color-mix(in srgb, var(--_manage-accent) 31%, #241f36)
			)
		);
		color: var(--_ink);
		box-shadow:
			var(
				--ui-tile-shadow,
				0 10px 26px -10px light-dark(rgba(48, 36, 84, 0.14), rgba(0, 0, 0, 0.44)),
				0 2px 6px -1px light-dark(rgba(48, 36, 84, 0.06), rgba(0, 0, 0, 0.24))
			),
			inset 0 1px 0 var(--ui-tile-rim, rgba(255, 255, 255, 0.84)),
			inset 0 0 0 1px var(--_edge);
	}
	.manage-hero::before {
		content: '';
		position: absolute;
		inset: 0;
		z-index: 0;
		border-radius: inherit;
		background: var(
			--ui-tile-bloom,
			radial-gradient(
				ellipse 90% 68% at 12% 0%,
				light-dark(rgba(255, 255, 255, 0.66), rgba(255, 255, 255, 0.08)),
				transparent 66%
			)
		);
		pointer-events: none;
	}
	.manage-hero.is-disabled {
		--_manage-accent: light-dark(#767a84, #9ca0ab);
	}
	.manage-hero__icon {
		position: relative;
		z-index: 1;
		display: grid;
		place-items: center;
		inline-size: 72px;
		block-size: 72px;
		flex: none;
		border-radius: 20px;
		background: color-mix(in srgb, var(--_manage-accent) 12%, var(--ui-tile-icon-bg, rgba(255, 255, 255, 0.56)));
		color: var(--_ink);
		box-shadow:
			inset 0 1px 0 var(--ui-tile-rim, rgba(255, 255, 255, 0.88)),
			inset 0 0 0 1px color-mix(in srgb, var(--_edge) 92%, transparent);
	}
	.manage-hero__icon.is-disabled {
		filter: grayscale(0.75);
		opacity: 0.58;
		box-shadow: none;
	}
	.manage-hero__body {
		position: relative;
		z-index: 1;
		min-inline-size: 0;
	}
	.manage-hero__title {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 8px;
	}
	.manage-hero__title h2 {
		margin: 0;
		font-size: 24px;
		font-weight: 700;
		letter-spacing: -0.022em;
		line-height: 1.24;
		color: var(--_ink);
	}
	.manage-hero__chip {
		padding: 2px 9px;
		border-radius: 999px;
		background: var(--ui-tile-chip-bg, rgba(255, 255, 255, 0.58));
		color: var(--_muted);
		font-size: 11.5px;
		font-weight: 580;
	}
	.manage-hero__ver {
		padding: 2px 9px;
		border-radius: 999px;
		background: color-mix(in srgb, var(--_manage-accent) 14%, var(--ui-tile-chip-bg, rgba(255, 255, 255, 0.6)));
		color: var(--_ink);
		font-size: 11.5px;
		font-weight: 640;
		font-variant-numeric: tabular-nums;
	}
	.manage-hero__state {
		display: inline-flex;
		align-items: center;
		gap: 5px;
		padding: 2px 9px;
		border-radius: 999px;
		font-size: 11.5px;
		font-weight: 620;
	}
	.manage-hero__state::before {
		inline-size: 6px;
		block-size: 6px;
		border-radius: 999px;
		background: currentColor;
		content: '';
	}
	.manage-hero__state.is-active {
		background: color-mix(in srgb, var(--ui-success) 15%, var(--ui-tile-chip-bg, rgba(255, 255, 255, 0.65)));
		color: var(--ui-success);
	}
	.manage-hero__state.is-disabled {
		background: var(--ui-tile-chip-bg, rgba(255, 255, 255, 0.55));
		color: var(--_muted);
	}
	.manage-hero__desc {
		margin: 6px 0 0;
		font-size: 13.5px;
		line-height: 1.6;
		color: var(--_muted);
		overflow-wrap: anywhere;
	}
	.manage-hero__meta {
		margin-top: 8px;
		font-size: 12px;
		color: var(--_muted);
		opacity: 0.8;
		word-break: break-all;
	}
	.manage-hero__actions {
		position: relative;
		z-index: 1;
		display: flex;
		align-items: center;
		gap: 10px;
		flex: none;
	}
	.manage-hero__actions :deep([data-ui='button']) {
		--ui-button-height: 38px;
		--ui-button-radius: 999px;
		--ui-button-padding-inline: 20px;
		--ui-button-font-size: 13px;
		--ui-button-font-weight: 650;
		--ui-button-backdrop-filter: none;
	}
	.manage-hero__primary {
		--ui-button-background: var(--_manage-accent);
		--ui-button-background-image: none;
		--ui-button-text: light-dark(#ffffff, #161324);
		--ui-button-border: transparent;
		--ui-button-shadow: 0 4px 12px -6px color-mix(in srgb, var(--_manage-accent) 44%, transparent);
		--ui-button-hover-background: color-mix(in srgb, var(--_manage-accent) 88%, #000000);
		--ui-button-hover-text: light-dark(#ffffff, #161324);
		--ui-button-hover-border: transparent;
		--ui-button-hover-shadow: 0 6px 16px -6px color-mix(in srgb, var(--_manage-accent) 56%, transparent);
		--ui-button-active-background: color-mix(in srgb, var(--_manage-accent) 82%, #000000);
		--ui-button-active-text: light-dark(#ffffff, #161324);
	}
	.manage-hero__open {
		--ui-button-background: light-dark(rgba(255, 255, 255, 0.86), rgba(255, 255, 255, 0.12));
		--ui-button-background-image: none;
		--ui-button-text: var(--_ink);
		--ui-button-border: color-mix(in srgb, var(--_manage-accent) 26%, transparent);
		--ui-button-shadow: 0 3px 10px -6px color-mix(in srgb, var(--_manage-accent) 28%, rgba(28, 22, 58, 0.16));
		--ui-button-hover-background: color-mix(
			in srgb,
			var(--_manage-accent) 14%,
			light-dark(#ffffff, var(--ui-surface))
		);
		--ui-button-hover-text: var(--_ink);
		--ui-button-hover-border: color-mix(in srgb, var(--_manage-accent) 40%, transparent);
		--ui-button-hover-shadow: 0 4px 12px -6px color-mix(in srgb, var(--_manage-accent) 34%, rgba(28, 22, 58, 0.18));
		--ui-button-active-background: color-mix(
			in srgb,
			var(--_manage-accent) 22%,
			light-dark(#ffffff, var(--ui-surface))
		);
		--ui-button-active-text: var(--_ink);
	}

	/* 双卡控制中心 */
	.manage-grid {
		--_manage-accent: var(--ui-primary);
		display: grid;
		grid-template-columns: repeat(2, minmax(0, 1fr));
		gap: 18px;
		align-items: stretch;
	}
	.manage-card {
		display: flex;
		flex-direction: column;
		border-radius: var(--ui-tile-radius, 22px);
		background: linear-gradient(
			155deg,
			light-dark(
				color-mix(in srgb, var(--_manage-accent) 4%, #ffffff),
				color-mix(in srgb, var(--_manage-accent) 8%, #1d1a2c)
			),
			light-dark(
				color-mix(in srgb, var(--_manage-accent) 9%, #ffffff),
				color-mix(in srgb, var(--_manage-accent) 13%, #221e33)
			)
		);
		box-shadow:
			var(
				--ui-tile-shadow,
				0 10px 26px -10px light-dark(rgba(48, 36, 84, 0.14), rgba(0, 0, 0, 0.44)),
				0 2px 6px -1px light-dark(rgba(48, 36, 84, 0.06), rgba(0, 0, 0, 0.24))
			),
			inset 0 1px 0 var(--ui-tile-rim, rgba(255, 255, 255, 0.88)),
			inset 0 0 0 1px color-mix(in srgb, var(--_manage-accent) 20%, transparent);
		overflow: hidden;
	}
	.manage-card__head {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
		padding: 16px 20px 14px;
		border-bottom: 1px solid color-mix(in srgb, var(--ui-border) 44%, transparent);
	}
	.manage-card__title {
		display: flex;
		align-items: center;
		gap: 9px;
		min-inline-size: 0;
	}
	.manage-card__icon {
		display: grid;
		place-items: center;
		inline-size: 30px;
		block-size: 30px;
		border-radius: 9px;
		background: color-mix(in srgb, var(--_manage-accent, var(--ui-primary)) 12%, var(--ui-background));
		color: light-dark(
			color-mix(in srgb, var(--_manage-accent, var(--ui-primary)) 84%, #1e1832),
			var(--_manage-accent, var(--ui-primary))
		);
		flex: none;
	}
	.manage-card__icon--danger {
		background: color-mix(in srgb, var(--ui-danger) 14%, var(--ui-background));
		color: var(--ui-danger);
	}
	.manage-card__title h3 {
		margin: 0;
		font-size: 14.5px;
		font-weight: 660;
		color: var(--ui-text);
	}
	.manage-card__body {
		padding: 16px 20px 20px;
		flex: 1;
	}
	.manage-card__rows {
		display: flex;
		flex-direction: column;
		flex: 1;
	}
	.manage-card__footer {
		display: flex;
		align-items: center;
		justify-content: flex-end;
		gap: 10px;
		padding: 15px 22px;
		border-top: 1px solid color-mix(in srgb, var(--ui-border) 48%, transparent);
		background: light-dark(
			color-mix(in srgb, var(--ui-background) 38%, #ffffff),
			color-mix(in srgb, var(--ui-background) 42%, var(--ui-surface))
		);
	}
	.manage-card__footer :deep([data-ui='button']) {
		--ui-button-height: 40px;
		--ui-button-radius: 999px;
		--ui-button-padding-inline: 22px;
		--ui-button-font-size: 13.5px;
		--ui-button-font-weight: 640;
	}
	.manage-uninstall-body {
		display: grid;
		gap: 14px;
	}
	.manage-maint-body {
		display: flex;
		flex-direction: column;
		gap: 12px;
	}
	.manage-specs {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(100px, 1fr));
		gap: 8px;
		margin: 0;
	}
	.manage-spec {
		padding: 10px 12px;
		border-radius: 13px;
		background: var(--ui-tile-chip-bg, light-dark(rgba(255, 255, 255, 0.58), rgba(255, 255, 255, 0.07)));
		box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--_manage-accent) 14%, transparent);
	}
	.manage-spec dt {
		font-size: 11px;
		font-weight: 540;
		color: var(--ui-muted);
	}
	.manage-spec dd {
		margin: 3px 0 0;
		font-size: 13px;
		font-weight: 640;
		font-variant-numeric: tabular-nums;
		color: var(--ui-text);
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	.manage-update-callout {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
		padding: 12px 14px;
		border-radius: 14px;
		background: color-mix(in srgb, var(--ui-primary) 9%, light-dark(#ffffff, var(--ui-surface)));
		border: 1px solid color-mix(in srgb, var(--ui-primary) 22%, transparent);
	}
	.manage-danger-row {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
		margin-top: auto;
		padding: 12px 14px;
		border-radius: 14px;
		background: color-mix(in srgb, var(--ui-danger) 5%, light-dark(var(--ui-background), var(--ui-surface)));
		border: 1px solid color-mix(in srgb, var(--ui-danger) 14%, transparent);
	}
	.manage-panel__row {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 14px;
		padding: 15px 20px;
		border-bottom: 1px solid color-mix(in srgb, var(--ui-border) 46%, transparent);
	}
	.manage-panel__row:last-child {
		border-bottom: 0;
	}
	.manage-panel__row.is-disabled {
		opacity: 0.56;
	}
	.manage-panel__row.is-disabled .manage-panel__label strong {
		color: var(--ui-muted);
	}
	.manage-panel__label {
		min-inline-size: 0;
		flex: 1;
	}
	.manage-panel__label strong {
		display: block;
		font-size: 13.5px;
		font-weight: 630;
	}
	.manage-panel__label span {
		display: block;
		margin-top: 2px;
		font-size: 12px;
		color: var(--ui-muted);
		line-height: 1.45;
	}
	.manage-panel__pill {
		--ui-button-height: 31px;
		--ui-button-radius: 999px;
		--ui-button-padding-inline: 15px;
		--ui-button-font-size: 12.5px;
		--ui-button-font-weight: 640;
		--ui-button-border: transparent;
		--ui-button-shadow: none;
		flex: none;
	}
	.manage-update-callout .manage-panel__pill {
		--ui-button-background: light-dark(#ffffff, color-mix(in srgb, var(--ui-primary) 22%, var(--ui-surface)));
		--ui-button-text: var(--ui-primary);
		--ui-button-hover-background: var(--ui-primary);
		--ui-button-hover-text: var(--ui-primary-text);
	}
	.manage-panel__pill--danger {
		--ui-button-background: color-mix(in srgb, var(--ui-danger) 12%, light-dark(#ffffff, var(--ui-background)));
		--ui-button-text: var(--ui-danger);
		--ui-button-hover-background: var(--ui-danger);
		--ui-button-hover-text: #ffffff;
	}
	.marketplace-uninstall-data {
		--data-accent: var(--ui-muted);
		display: grid;
		grid-template-columns: auto minmax(0, 1fr) auto;
		align-items: center;
		gap: 10px;
		padding: 12px 14px;
		border: 1px solid color-mix(in srgb, var(--data-accent) 26%, var(--ui-border));
		border-radius: 12px;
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
	.marketplace-uninstall-data[data-disabled] {
		cursor: default;
	}
	:global(.marketplace-management-dialog),
	:global(.marketplace-management-dialog .marketplace-operation-details) {
		block-size: auto;
	}
	:global(.marketplace-management-dialog [data-empty] .impact-status) {
		min-block-size: calc(100% - 8px);
	}

	@container (min-width: 760px) {
		.marketplace-installed-cards {
			display: grid;
			grid-template-columns: repeat(auto-fill, minmax(345px, 1fr));
			gap: 12px 14px;
			margin: 10px 0 18px;
		}
	}
	@container (min-width: 1180px) {
		.marketplace-toolbar {
			padding: 15px 36px 13px;
		}
		.marketplace-toolbar :deep([data-ui='input']) {
			width: 260px;
			max-inline-size: 260px;
		}
		.marketplace-tools {
			flex-basis: 306px;
		}
		.marketplace-content {
			padding: 14px 36px 40px;
		}
		.marketplace-installed-cards {
			gap: 14px 16px;
		}
	}
	@container (max-width: 740px) {
		.manage-grid {
			grid-template-columns: 1fr;
			gap: 14px;
		}
		.manage-card {
			border-radius: 18px;
		}
		.manage-card__head {
			padding: 14px 16px 12px;
		}
		.manage-card__body {
			padding: 14px 16px 16px;
		}
		.manage-panel__row {
			padding: 14px 16px;
		}
	}
	@container (max-width: 660px) {
		.manage-view {
			padding: 10px 0 28px;
		}
		.manage-hero {
			grid-template-columns: auto minmax(0, 1fr);
			gap: 14px;
			padding: 18px;
			border-radius: 20px;
		}
		.manage-hero__icon {
			inline-size: 60px;
			block-size: 60px;
			border-radius: 17px;
		}
		.manage-hero__title h2 {
			font-size: 20px;
		}
		.manage-hero__desc {
			font-size: 12.5px;
		}
		.manage-hero__actions {
			grid-column: 1 / -1;
			flex-direction: column;
			align-items: stretch;
		}
		.manage-hero__actions :deep([data-ui='button']) {
			inline-size: 100%;
			--ui-button-radius: 999px;
		}
		.manage-card__footer {
			flex-direction: column-reverse;
			align-items: stretch;
			padding: 14px 16px;
		}
		.manage-card__footer :deep([data-ui='button']) {
			inline-size: 100%;
			--ui-button-radius: 13px;
		}
	}

	@container (max-width: 560px) {
		.marketplace-toolbar {
			padding: 9px 12px;
		}
		.marketplace-toolbar__inner {
			flex-wrap: wrap;
			gap: 6px;
		}
		.marketplace-toolbar__inner.is-no-search {
			flex-wrap: nowrap;
		}
		.marketplace-nav {
			padding: 2px;
			gap: 1px;
		}
		.marketplace-nav__item {
			height: 28px;
			padding: 0 9px;
			font-size: 12px;
		}
		.marketplace-tools {
			flex: 1 1 88px;
			gap: 5px;
			min-inline-size: 0;
			justify-content: flex-end;
		}
		.marketplace-tools.is-refresh-only {
			flex: 0 0 auto;
		}
		.marketplace-toolbar :deep([data-ui='input']) {
			--ui-control-height: 34px;
			--ui-control-padding-inline: 8px;
			flex: 1 1 0;
			min-inline-size: 52px;
			max-inline-size: none;
			width: 100%;
			padding-inline: 9px 4px;
		}
		.marketplace-refresh {
			--ui-button-height: 34px;
		}
		.marketplace-content {
			padding: 8px 14px 28px;
		}
	}
	@container (max-width: 390px) {
		.marketplace-toolbar {
			padding: 9px 10px;
		}
		.marketplace-nav__item {
			padding: 0 8px;
		}
		.marketplace-tools {
			flex: 1 1 76px;
		}
		.marketplace-tools.is-refresh-only {
			flex: 0 0 auto;
		}
	}
</style>
