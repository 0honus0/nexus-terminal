<script setup lang="ts">
	import { AppWindow, ArrowRight, Check, ChevronLeft, Package, Puzzle } from '@lucide/vue';
	import { useTimeoutFn } from '@vueuse/core';
	import { computed, ref, useId, watch } from 'vue';
	import { useI18n } from 'vue-i18n';
	import type { PluginManifest } from '../../plugin/runtime/plugin-manifest-types.js';
	import { resolvePluginIconAppearance } from '../../plugin/runtime/plugin-browser-api.js';
	import type { UiProgressState } from '../../ui/ui-component-types.js';
	import { UiBadge, UiButton, UiProgressRow, UiTransition } from '../../ui/ui-components-api.js';
	import MarketplaceNotice from './MarketplaceNotice.vue';
	import MarketplaceDependencyResult from './MarketplaceDependencyResult.vue';
	import MarketplaceOperationButton from './MarketplaceOperationButton.vue';
	import type { MarketplaceInstallIssue, MarketplaceInstallStep } from './marketplace-install-types.js';
	import type { MarketplaceInstallDialogState } from './marketplace-install-dialog-types.js';
	import {
		marketplaceDescription,
		marketplaceLabel,
		marketplacePackageName,
		marketplacePluginAccent,
	} from './marketplace-presentation.js';
	import { useMarketplaceLoading } from './use-marketplace-loading.js';

	const { installation, previewPackage, previewVersion, repositoryLabel, backLabel, dependencyName } = defineProps<{
		repositoryLabel?: string;
		backLabel?: string;
		dependencyName?(pluginId: string): string | undefined;
		installation?: MarketplaceInstallDialogState;
		previewPackage?: PluginManifest;
		previewVersion?: string;
	}>();
	const open = defineModel<boolean>('open', { required: true });
	const emit = defineEmits<{
		closeAutoFocus: [event: Event];
		confirmInstall: [];
		selectOptional: [pluginId: string, checked: boolean];
		retry: [];
		clearOptional: [];
		configure: [key: string];
		openApplication: [key: string];
		backToDetails: [];
		finish: [];
	}>();
	const { t, locale } = useI18n({ useScope: 'global' });
	const plan = computed(() => installation?.plan);
	const planning = computed(() => !!installation?.planning);
	const operation = computed(() => installation?.operation);
	const targetId = computed(() => installation?.target.pluginId ?? previewPackage?.name);
	const targetVersion = computed(() => installation?.target.version ?? previewVersion);
	const targetPackage = computed(() => {
		if (!installation) return previewPackage;
		const { target, targetPackage: pack } = installation;
		return pack ?? plan.value?.steps.find(({ package: item }) => item.name === target.pluginId)?.package;
	});
	const targetName = computed(() =>
		targetPackage.value
			? marketplacePackageName(targetPackage.value, locale.value)
			: targetId.value && marketplaceLabel(targetId.value),
	);
	const targetDescription = computed(
		() => targetPackage.value && marketplaceDescription(targetPackage.value, locale.value),
	);
	const targetKind = computed(() => targetPackage.value?.nexus.kind);
	const targetAppearance = computed(() => resolvePluginIconAppearance(targetPackage.value?.nexus.icon));
	const targetIcon = computed(() => {
		const pack = targetPackage.value;
		if (!pack) return Package;
		return targetAppearance.value?.component ?? (pack.nexus.kind === 'application' ? AppWindow : Puzzle);
	});
	const targetAccent = computed(() => {
		const pack = targetPackage.value;
		return marketplacePluginAccent(pack?.nexus.icon, pack?.nexus.kind, targetAppearance.value?.color);
	});
	const failed = computed(() => installation?.submissionFailed || operation.value?.state === 'failed');
	const succeeded = computed(() => operation.value?.state === 'succeeded');
	const installing = computed(
		() => installation?.submitting || operation.value?.state === 'queued' || operation.value?.state === 'running',
	);
	// 提交后留 350ms 宽限期，避免极快响应时闪动；完成后始终保留 100% 进度视图。
	const progressVisible = ref(false);
	const { start: revealProgress, stop: stopRevealingProgress } = useTimeoutFn(
		() => {
			progressVisible.value = true;
		},
		350,
		{ immediate: false },
	);
	watch(
		[open, installing, succeeded, failed],
		([isOpen, running, complete, hasFailed]) => {
			stopRevealingProgress();
			if (!isOpen || (!running && !complete && !hasFailed)) {
				progressVisible.value = false;
			} else if (complete || hasFailed) {
				progressVisible.value = true;
			} else if (running && !progressVisible.value) {
				revealProgress();
			}
		},
		{ immediate: true },
	);
	const stage = computed<'details' | 'resolve' | 'install'>(() => {
		if (!installation) return 'details';
		if (succeeded.value || failed.value || progressVisible.value) return 'install';
		return 'resolve';
	});
	const confirmation = computed(
		() => installation?.requireConfirmation && stage.value === 'resolve' && !installing.value,
	);
	const pendingResolution = computed(() => stage.value === 'resolve' && (planning.value || installing.value));
	const showResolution = useMarketplaceLoading(pendingResolution, 350);
	const keepDetails = ref(false);
	watch(
		[stage, pendingResolution],
		([, pending], [previous]) => {
			keepDetails.value = pending && (previous === 'details' || keepDetails.value);
		},
		{ flush: 'sync' },
	);
	// 仅保留同一目标已显示的解析结果。重试仍只认本次请求的计划，不能拿旧计划确认安装。
	const resolutionView = computed<MarketplaceInstallDialogState | undefined>((previous) => {
		if (!open.value || !installation || stage.value !== 'resolve') return;
		if (!pendingResolution.value) return installation;
		const { target } = installation;
		if (
			!previous ||
			previous.target.pluginId !== target.pluginId ||
			previous.target.repositoryId !== target.repositoryId ||
			previous.target.version !== target.version
		)
			return;
		return installation.plan ? installation : previous;
	});
	const visiblePlan = computed(() => resolutionView.value?.plan ?? plan.value);
	const retrying = computed(() => planning.value && !plan.value && !!resolutionView.value);
	const optionId = useId();
	const options = computed(() => {
		const selected = new Set(installation?.selectedOptionalServices ?? visiblePlan.value?.optionalServices);
		return (visiblePlan.value?.options ?? []).map(({ pluginId, issue }) => {
			const step = visiblePlan.value?.steps.find((step) => step.package.name === pluginId);
			const pack = step?.package ?? installation?.optionalPackages?.get(pluginId);
			return {
				pluginId,
				name: pack ? marketplacePackageName(pack, locale.value) : pluginId,
				description: pack && marketplaceDescription(pack, locale.value),
				version: step?.package.version,
				source: step?.repository?.label,
				issue:
					issue &&
					t(
						issue.code === 'PLUGIN_DEPENDENCY_MISSING' && issue.pluginId === pluginId
							? 'marketplace.installFlow.optionalMissing'
							: 'marketplace.blocker.' + issue.code,
					),
				checked: selected.has(pluginId),
			};
		});
	});
	const bodyStage = computed<'details' | 'loading' | 'resolve' | 'install'>(() => {
		if (resolutionView.value) return 'resolve';
		if (!pendingResolution.value) return stage.value;
		const matchesDetails = previewPackage?.name === targetId.value && previewVersion === targetVersion.value;
		return keepDetails.value && matchesDetails && !showResolution.value ? 'details' : 'loading';
	});
	const nativePackages = computed(
		() =>
			installation?.nativeSteps.map((step) => {
				const source = step.distribution?.tarball ?? step.repository?.url;
				return { id: step.package.name, source: source && new URL(source).host };
			}) ?? [],
	);
	const hasInstallablePlan = computed(() => !!plan.value?.steps.length && !plan.value.blockers.length);
	const canConfirmInstall = computed(() => confirmation.value && !planning.value && hasInstallablePlan.value);
	const canRetry = computed(
		() => failed.value || (stage.value === 'resolve' && !planning.value && !hasInstallablePlan.value),
	);
	const update = computed(() => installation?.installed?.some(({ pluginId }) => pluginId === targetId.value));
	const changes = computed(() => visiblePlan.value?.steps.filter(({ action }) => action !== 'reuse') ?? []);
	const hasUpdates = computed(() => changes.value.some(({ action }) => action === 'update'));
	const groupedUpdate = computed(() => hasUpdates.value && changes.value.length > 1);
	const compareVersions = computed(
		() => !!(resolutionView.value ?? installation)?.requireConfirmation && update.value,
	);
	const resolutionRows = computed(() => {
		const steps = visiblePlan.value?.steps ?? [];
		const rows =
			groupedUpdate.value || compareVersions.value
				? [...changes.value, ...steps.filter(({ action }) => action !== 'reuse')]
				: steps;
		if (!compareVersions.value) return rows;
		const target = rows.find(({ package: item }) => item.name === targetId.value);
		return target ? [target, ...rows.filter((step) => step !== target)] : rows;
	});
	const resolutionError = computed(() => {
		const current = visiblePlan.value;
		const first = current?.blockers[0];
		if (!first) {
			if (current?.steps.length) return;
			return {
				title: t('notices.MARKETPLACE_INSTALL_PLAN_FAILED'),
				hint: t('marketplace.resolveRetry'),
			};
		}
		if (current?.blockers.some((issue) => issue.code !== first.code))
			return { title: t('marketplace.blockers'), hint: t('marketplace.resolveIssues'), multiple: true };
		return { title: t('marketplace.blocker.' + first.code), hint: t('marketplace.blockerAction.' + first.code) };
	});

	interface ResolutionRow {
		id: string;
		name: string;
		source?: string;
		version?: string;
		step?: MarketplaceInstallStep;
		issue?: MarketplaceInstallIssue;
	}

	const displayRows = computed(() => {
		const rows: ResolutionRow[] = [];
		if (resolutionError.value) {
			const blockers = visiblePlan.value?.blockers;
			for (const issue of blockers?.length ? blockers : [undefined]) {
				const id = issue?.pluginId ?? targetId.value ?? '';
				const target = id === targetId.value;
				rows.push({
					id,
					issue,
					name: (target ? targetName.value : dependencyName?.(id)) ?? marketplaceLabel(id),
					source: target ? repositoryLabel : undefined,
					version: target && !issue?.required && !issue?.actual ? targetVersion.value : undefined,
				});
			}
		}
		if (!compareVersions.value)
			for (const step of resolutionRows.value) {
				if (options.value.some(({ pluginId }) => pluginId === step.package.name)) continue;
				rows.push({
					id: step.package.name,
					name: marketplacePackageName(step.package, locale.value),
					source: step.repository?.label,
					version: step.package.version,
					step,
				});
			}
		return rows;
	});

	const checking = computed(() => !installation?.installed || installation.loadingInstalled);
	const configurationById = computed(() => {
		const map = new Map<string, { key: string }>();
		for (const { package: pack } of plan.value?.steps ?? []) {
			const item = installation?.installed?.find(
				({ pluginId, version }) => pluginId === pack.name && version === pack.version,
			);
			const config = item && installation?.presentations.get(item.pluginId)?.configuration;
			if (config) map.set(pack.name, config);
		}
		return map;
	});

	const installationRows = computed(() =>
		(plan.value?.steps ?? []).map<{
			id: string;
			name: string;
			state: UiProgressState;
			configureKey?: string;
		}>(({ package: pack }) => {
			const completed = succeeded.value || operation.value?.completedPackages?.includes(pack.name);
			const step = operation.value?.step;
			const current = step?.pluginId === pack.name && (step.phase === 'download' || step.phase === 'register');
			const state: UiProgressState = completed
				? 'succeeded'
				: current
					? failed.value
						? 'failed'
						: 'running'
					: 'pending';
			return {
				id: pack.name,
				name: marketplacePackageName(pack, locale.value),
				state,
				configureKey: succeeded.value ? configurationById.value.get(pack.name)?.key : undefined,
			};
		}),
	);

	const progressPercent = computed(() => {
		if (succeeded.value) return 100;
		const rows = installationRows.value;
		if (!rows.length) return installing.value ? 18 : 0;
		const completed = rows.filter((row) => row.state === 'succeeded').length;
		const running = rows.some((row) => row.state === 'running') ? 0.5 : 0;
		return Math.min(96, Math.max(12, Math.round(((completed + running) / rows.length) * 100)));
	});

	const targetPresentation = computed(() =>
		targetId.value ? installation?.presentations.get(targetId.value) : undefined,
	);
	const targetConfigKey = computed(
		() =>
			(targetId.value && configurationById.value.get(targetId.value)?.key) ??
			[...configurationById.value.values()][0]?.key,
	);
	const targetLaunchKey = computed(() => installation?.launchKey);
	const targetStarting = computed(() => {
		if (!succeeded.value || targetLaunchKey.value || targetConfigKey.value) return false;
		if (targetKind.value !== 'application') return false;
		if (checking.value) return true;
		const status = targetPresentation.value?.status;
		return !status || status === 'starting';
	});

	const progressHeading = computed(() => {
		if (failed.value) return t('marketplace.installFlow.failedTitle');
		if (succeeded.value) {
			if (targetConfigKey.value) return t('marketplace.installFlow.completedConfigureTitle');
			if (targetStarting.value) return t('marketplace.installFlow.completedStartingTitle');
			return t('marketplace.installFlow.completedTitle');
		}
		if (!operation.value && installation?.submitting) return t('marketplace.installFlow.preparingTitle');
		return t('marketplace.installFlow.installingTitle');
	});

	const canGoBackToDetails = computed(() => stage.value === 'resolve' && !!previewPackage);
	const backActionLabel = computed(() => {
		if (succeeded.value) return t('marketplace.returnToList');
		if (canGoBackToDetails.value) return t('marketplace.installFlow.back');
		return backLabel || t('marketplace.returnToList');
	});

	const primaryLabel = computed(() => {
		if (canRetry.value || retrying.value) return t('marketplace.retryInstallation');
		if (succeeded.value) {
			if (targetConfigKey.value) return t('marketplace.installFlow.openConfiguration');
			if (targetLaunchKey.value) return t('marketplace.openApp');
			if (targetStarting.value) return t('marketplace.installFlow.starting');
			return t('marketplace.installFlow.done');
		}
		if (stage.value === 'install' && installing.value) return t('marketplace.attemptState.installing');
		if (!update.value) return t('marketplace.installFlow.confirmNative');
		return t('marketplace.confirmUpdate');
	});

	const primaryPending = computed(() => {
		if (succeeded.value) return targetStarting.value;
		return !canRetry.value && !canConfirmInstall.value;
	});

	function closeView(): void {
		open.value = false;
	}

	function handleBack(): void {
		if (succeeded.value) emit('finish');
		else if (canGoBackToDetails.value) emit('backToDetails');
		else closeView();
	}

	function primary(): void {
		if (canRetry.value && !installation?.busy) emit('retry');
		else if (canConfirmInstall.value && !installation?.busy) emit('confirmInstall');
		else if (succeeded.value) {
			if (targetConfigKey.value) emit('configure', targetConfigKey.value);
			else if (targetLaunchKey.value) emit('openApplication', targetLaunchKey.value);
			else if (!targetStarting.value) emit('finish');
		}
	}
</script>

<template>
	<div v-if="open" class="install-view" role="region" :aria-label="targetName || t('marketplace.pluginDetails')">
		<div class="install-view__inner">
			<button type="button" class="install-back-link" @click="handleBack">
				<ChevronLeft :size="16" :stroke-width="2" aria-hidden="true" />
				<span>{{ backActionLabel }}</span>
			</button>

			<header v-if="targetName" class="install-hero" :style="{ '--target-accent': targetAccent }">
				<span class="install-hero__icon" aria-hidden="true">
					<component :is="targetIcon" :size="32" :stroke-width="1.8" />
				</span>
				<div class="install-hero__body" data-ui-selection="text">
					<div class="install-hero__title">
						<h2>{{ targetName }}</h2>
						<span v-if="targetKind" class="install-hero__chip">
							{{ t('marketplace.kind.' + targetKind) }}
						</span>
						<span v-if="targetVersion" class="install-hero__ver">v{{ targetVersion }}</span>
					</div>
					<p v-if="targetDescription" class="install-hero__desc">{{ targetDescription }}</p>
					<div class="install-hero__meta">
						<span v-if="targetId">{{ targetId }}</span>
						<span v-if="repositoryLabel"> · {{ repositoryLabel }}</span>
					</div>
				</div>
				<div class="install-hero__actions">
					<slot v-if="bodyStage === 'details'" name="heroActions" />
					<MarketplaceOperationButton
						v-else
						class="install-primary"
						:class="{ 'install-retry': canRetry || retrying }"
						tone="primary"
						appearance="solid"
						:pending="primaryPending"
						:disabled="(canRetry || canConfirmInstall) && installation?.busy"
						:aria-label="
							canConfirmInstall && update && targetVersion
								? t('marketplace.updateVersion', { version: targetVersion })
								: undefined
						"
						@click="primary"
					>
						{{ primaryLabel }}
					</MarketplaceOperationButton>
				</div>
			</header>

			<div class="install-stage-body">
				<UiTransition preset="fade" mode="out-in" :appear="false">
					<div
						:key="bodyStage === 'install' && failed ? 'install-failed' : bodyStage"
						class="install-stage-view"
						:data-replanning="(bodyStage === 'resolve' && planning && !!resolutionView) || undefined"
						:aria-busy="pendingResolution || undefined"
					>
						<div v-if="bodyStage === 'details'" :inert="stage !== 'details'">
							<slot name="details" />
						</div>

						<div v-else-if="bodyStage === 'loading'" class="install-panel">
							<div class="install-panel--padded">
								<MarketplaceDependencyResult pending resolving-install :immediate="showResolution" />
							</div>
						</div>

						<div v-else-if="bodyStage === 'resolve'" class="install-panel">
							<div class="install-resolve-grid" :class="{ 'has-options': options.length > 0 }">
								<div v-if="options.length" class="install-resolve-col install-resolve-col--options">
									<div class="install-panel__section-head">
										<h4>{{ t('marketplace.installFlow.optionalFeatures') }}</h4>
									</div>
									<ul class="install-options">
										<li v-for="(option, index) in options" :key="option.pluginId">
											<label class="install-option">
												<span class="install-option-text">
													<strong>{{ option.name }}</strong>
													<span
														v-if="option.description || option.issue"
														:id="optionId + '-' + index"
														class="install-option-description"
													>
														<span v-if="option.description">{{ option.description }}</span>
														<span v-if="option.issue" class="install-option-issue">{{
															option.issue
														}}</span>
													</span>
													<small v-if="option.version && !compareVersions">
														{{ option.pluginId }} · v{{ option.version
														}}<template v-if="option.source">
															· {{ option.source }}</template
														>
													</small>
												</span>
												<input
													type="checkbox"
													class="install-option-switch"
													:value="option.pluginId"
													:aria-label="option.name"
													:aria-describedby="
														option.description || option.issue
															? optionId + '-' + index
															: undefined
													"
													:checked="option.checked"
													:disabled="!!option.issue || !confirmation || installation?.busy"
													@change="
														emit(
															'selectOptional',
															option.pluginId,
															($event.target as HTMLInputElement).checked,
														)
													"
												/>
											</label>
										</li>
									</ul>
								</div>

								<div class="install-resolve-col install-panel__section">
									<h3 class="install-panel__heading">
										{{
											t(
												compareVersions && resolutionRows.length
													? 'marketplace.installFlow.versionChange'
													: options.length
														? 'marketplace.installFlow.requiredPackages'
														: 'marketplace.installFlow.resolve',
											)
										}}
									</h3>
									<MarketplaceNotice
										v-if="resolutionError || (nativePackages.length && hasInstallablePlan)"
										class="install-resolution-notice"
										role="alert"
										:notice="resolutionError?.title ?? t('marketplace.installFlow.nativeWarning')"
									>
										<div v-if="resolutionError" class="resolution-hint">
											{{ resolutionError.hint }}
											<UiButton
												v-if="installation?.selectedOptionalServices?.length && !options.length"
												class="install-required-only"
												:disabled="planning || installation.busy"
												@click="emit('clearOptional')"
											>
												{{ t('marketplace.installFlow.previewRequired') }}
											</UiButton>
										</div>
										<ul v-else class="native-packages" hidden data-ui-selection="text">
											<li v-for="item in nativePackages" :key="item.id">
												{{ item.id }}<span v-if="item.source"> · {{ item.source }}</span>
											</li>
										</ul>
									</MarketplaceNotice>
									<ul v-if="displayRows.length" class="install-plan">
										<li
											v-for="(row, index) in displayRows"
											:key="row.id + ':' + index"
											class="install-plan-row"
											:class="{ 'install-blocker': !row.step }"
										>
											<div class="install-plan-identity" data-ui-selection="text">
												<strong>{{ row.name }}</strong>
												<small :data-target="row.id === targetId || undefined">
													<span :title="row.id">{{ row.id }}</span>
													<span v-if="row.source" :title="row.source">{{ row.source }}</span>
												</small>
											</div>
											<div class="install-plan-meta">
												<dl
													v-if="row.version || row.issue?.required || row.issue?.actual"
													class="install-plan-versions"
													data-ui-selection="text"
												>
													<div v-if="row.step?.action === 'update' && row.step.previous">
														<dt>{{ t('marketplace.installFlow.currentVersion') }}</dt>
														<dd>{{ row.step.previous.version }}</dd>
													</div>
													<div v-if="row.version">
														<dt>
															{{
																t(
																	row.step?.action === 'update'
																		? 'marketplace.installFlow.targetVersion'
																		: 'marketplace.packageVersion',
																)
															}}
														</dt>
														<dd>{{ row.version }}</dd>
													</div>
													<div v-if="row.issue?.required">
														<dt>{{ t('marketplace.installFlow.requiredVersion') }}</dt>
														<dd>{{ row.issue.required }}</dd>
													</div>
													<div v-if="row.issue?.actual">
														<dt>{{ t('marketplace.installFlow.actualVersion') }}</dt>
														<dd>{{ row.issue.actual }}</dd>
													</div>
												</dl>
												<UiBadge
													class="install-plan-action"
													:tone="
														!row.step
															? 'danger'
															: row.step.action === 'update'
																? 'primary'
																: 'neutral'
													"
												>
													{{
														row.step
															? t('marketplace.planAction.' + row.step.action)
															: t('marketplace.planAction.blocked')
													}}
												</UiBadge>
											</div>
											<div
												v-if="row.issue && resolutionError?.multiple"
												class="install-plan-issue"
											>
												{{ t('marketplace.blocker.' + row.issue.code) }}
												{{ t('marketplace.blockerAction.' + row.issue.code) }}
											</div>
											<details
												v-if="row.issue?.path?.length"
												class="install-plan-path"
												data-ui-selection="text"
											>
												<summary>{{ t('marketplace.installFlow.dependencyPath') }}</summary>
												{{ row.issue.path.join(' → ') }}
											</details>
										</li>
									</ul>
									<p v-if="groupedUpdate && hasInstallablePlan" class="install-panel__hint">
										{{ t('marketplace.installFlow.groupedUpdate') }}
									</p>
									<div
										v-if="compareVersions && resolutionRows.length"
										class="install-upgrade-comparison"
										data-ui-selection="text"
									>
										<table :aria-label="t('marketplace.installFlow.versionChange')">
											<colgroup>
												<col class="install-upgrade-plugin-column" />
												<col />
												<col class="install-upgrade-arrow-column" />
												<col />
											</colgroup>
											<thead>
												<tr>
													<th scope="col">{{ t('marketplace.installFlow.pluginColumn') }}</th>
													<th scope="col">
														{{ t('marketplace.installFlow.currentVersion') }}
													</th>
													<th scope="col" aria-hidden="true"></th>
													<th scope="col">
														{{ t('marketplace.installFlow.targetVersion') }}
													</th>
												</tr>
											</thead>
											<tbody>
												<tr
													v-for="step in resolutionRows"
													:key="step.package.name"
													:data-target="step.package.name === targetId || undefined"
												>
													<th scope="row" :title="step.package.name">
														{{ marketplacePackageName(step.package, locale) }}
													</th>
													<td
														v-if="step.action === 'reuse'"
														class="install-upgrade-reuse"
														colspan="3"
													>
														<span class="install-upgrade-reuse-detail">
															<span
																class="install-upgrade-version"
																:title="step.package.version"
															>
																{{ step.package.version }}
															</span>
															<UiBadge class="install-upgrade-reuse-badge" tone="neutral">
																{{ t('marketplace.planAction.reuse') }}
															</UiBadge>
														</span>
													</td>
													<template v-else>
														<td
															class="install-upgrade-version"
															:title="step.previous?.version"
														>
															{{ step.previous?.version ?? '—' }}
														</td>
														<td class="install-upgrade-arrow" aria-hidden="true">
															<ArrowRight :size="14" />
														</td>
														<td
															class="install-upgrade-version"
															:title="step.package.version"
														>
															{{ step.package.version }}
														</td>
													</template>
												</tr>
											</tbody>
										</table>
									</div>
								</div>
							</div>
						</div>

						<!-- 安装进度与完成保留视图：完成后维持 100% 绿色状态，顶部主按钮直接转为「打开应用」 -->
						<div v-else class="install-panel">
							<div class="install-progress-panel">
								<div class="install-progress-head">
									<div class="install-progress-head__left">
										<div
											class="install-progress-title"
											:class="{ 'is-done': succeeded, 'is-failed': failed }"
										>
											<Check v-if="succeeded" :size="16" :stroke-width="2.5" aria-hidden="true" />
											<span>{{ progressHeading }}</span>
										</div>
										<div v-if="targetVersion" class="install-progress-sub">
											{{ t('marketplace.installFlow.targetRelease', { version: targetVersion }) }}
											<template v-if="repositoryLabel"> · {{ repositoryLabel }}</template>
										</div>
									</div>
									<span
										class="install-progress-pct"
										:class="{ 'is-done': succeeded, 'is-failed': failed }"
									>
										{{ progressPercent }}%
									</span>
								</div>

								<div class="install-progress-bar" aria-hidden="true">
									<div
										class="install-progress-bar__fill"
										:class="{ 'is-done': succeeded, 'is-failed': failed }"
										:style="{ width: `${progressPercent}%` }"
									/>
								</div>

								<ul class="install-progress">
									<li
										v-for="row in installationRows"
										:key="row.id"
										class="install-progress-item"
										:data-state="row.state"
									>
										<UiProgressRow
											:label="row.name"
											:state="row.state"
											:status-label="t('marketplace.installFlow.progress.' + row.state)"
											:show-progress="false"
											status-display="icon"
										/>
										<span class="install-progress-item__status">
											{{ t('marketplace.installFlow.progress.' + row.state) }}
										</span>
										<UiButton
											v-if="row.configureKey"
											class="install-progress-item__cfg"
											appearance="soft"
											density="compact"
											tone="primary"
											@click="emit('configure', row.configureKey)"
										>
											{{ t('marketplace.configureApplication') }}
										</UiButton>
									</li>
								</ul>

								<MarketplaceDependencyResult
									v-if="plan?.affected?.length"
									:dependents="plan.affected"
								/>
							</div>
						</div>
					</div>
				</UiTransition>
			</div>
		</div>
	</div>
</template>

<style scoped>
	.install-view {
		width: 100%;
		padding: 14px 0 38px;
		animation: install-view-in 210ms cubic-bezier(0.22, 1, 0.36, 1);
	}
	@keyframes install-view-in {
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
		.install-view {
			animation: none;
		}
	}
	.install-view__inner {
		width: 100%;
		max-width: 1060px;
		margin: 0 auto;
		display: flex;
		flex-direction: column;
		gap: 18px;
	}
	.install-back-link {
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
	.install-back-link:hover {
		background: color-mix(in srgb, var(--ui-text) 6%, transparent);
		color: var(--ui-text);
	}

	/* 顶部柔彩马卡龙产品头图横幅 */
	.install-hero {
		--target-accent: var(--ui-primary);
		--_ink: light-dark(
			color-mix(in srgb, var(--target-accent) 44%, #1f192d),
			color-mix(in srgb, var(--target-accent) 16%, #f4f1fb)
		);
		--_muted: light-dark(
			color-mix(in srgb, var(--target-accent) 30%, #554c68),
			color-mix(in srgb, var(--target-accent) 24%, #beb6d2)
		);
		--_edge: light-dark(
			color-mix(in srgb, var(--target-accent) 28%, transparent),
			color-mix(in srgb, var(--target-accent) 28%, transparent)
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
				color-mix(in srgb, var(--target-accent) 10%, #ffffff),
				color-mix(in srgb, var(--target-accent) 21%, #1d1a2c)
			),
			light-dark(
				color-mix(in srgb, var(--target-accent) 20%, #ffffff),
				color-mix(in srgb, var(--target-accent) 31%, #241f36)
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
	.install-hero::before {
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
	.install-hero__icon {
		position: relative;
		z-index: 1;
		display: grid;
		place-items: center;
		inline-size: 72px;
		block-size: 72px;
		flex: none;
		border-radius: 20px;
		background: color-mix(in srgb, var(--target-accent) 12%, var(--ui-tile-icon-bg, rgba(255, 255, 255, 0.56)));
		color: var(--_ink);
		box-shadow:
			inset 0 1px 0 var(--ui-tile-rim, rgba(255, 255, 255, 0.88)),
			inset 0 0 0 1px color-mix(in srgb, var(--_edge) 92%, transparent);
	}
	.install-hero__body {
		position: relative;
		z-index: 1;
		min-inline-size: 0;
	}
	.install-hero__title {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 8px;
	}
	.install-hero__title h2 {
		margin: 0;
		font-size: 24px;
		font-weight: 700;
		letter-spacing: -0.022em;
		line-height: 1.24;
		color: var(--_ink);
	}
	.install-hero__chip {
		display: inline-flex;
		align-items: center;
		padding: 2px 9px;
		border-radius: 999px;
		background: var(--ui-tile-chip-bg, rgba(255, 255, 255, 0.58));
		color: var(--_muted);
		font-size: 11.5px;
		font-weight: 580;
	}
	.install-hero__ver {
		display: inline-flex;
		align-items: center;
		padding: 2px 9px;
		border-radius: 999px;
		background: color-mix(in srgb, var(--target-accent) 14%, var(--ui-tile-chip-bg, rgba(255, 255, 255, 0.6)));
		color: var(--_ink);
		font-size: 11.5px;
		font-weight: 640;
		font-variant-numeric: tabular-nums;
	}
	.install-hero__desc {
		margin: 6px 0 0;
		font-size: 13.5px;
		line-height: 1.6;
		color: var(--_muted);
		overflow-wrap: anywhere;
	}
	.install-hero__meta {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 4px 6px;
		margin-top: 8px;
		font-size: 12px;
		color: var(--_muted);
		opacity: 0.8;
		word-break: break-all;
	}
	.install-hero__actions {
		position: relative;
		z-index: 1;
		display: flex;
		align-items: center;
		gap: 10px;
		flex: none;
	}
	.install-hero__actions :deep([data-ui='button']) {
		--ui-button-height: 38px;
		--ui-button-radius: 999px;
		--ui-button-padding-inline: 20px;
		--ui-button-font-size: 13px;
		--ui-button-font-weight: 650;
		--ui-button-backdrop-filter: none;
	}
	.install-hero__actions :deep([data-ui='button'][data-appearance='solid'][data-tone='primary']) {
		--ui-button-background: var(--target-accent);
		--ui-button-background-image: none;
		--ui-button-text: light-dark(#ffffff, #161324);
		--ui-button-border: transparent;
		--ui-button-shadow: 0 4px 12px -6px color-mix(in srgb, var(--target-accent) 44%, transparent);
		--ui-button-hover-background: color-mix(in srgb, var(--target-accent) 88%, #000000);
		--ui-button-hover-text: light-dark(#ffffff, #161324);
		--ui-button-hover-border: transparent;
		--ui-button-hover-shadow: 0 6px 16px -6px color-mix(in srgb, var(--target-accent) 56%, transparent);
		--ui-button-active-background: color-mix(in srgb, var(--target-accent) 82%, #000000);
		--ui-button-active-text: light-dark(#ffffff, #161324);
	}
	.install-stage-view[data-replanning] {
		opacity: 0.72;
		transition: opacity 160ms ease;
	}

	/* 统一主操作面板 */
	.install-panel {
		border-radius: var(--ui-tile-radius, 22px);
		background: linear-gradient(
			155deg,
			light-dark(
				color-mix(in srgb, #ffffff 96%, var(--ui-surface)),
				color-mix(in srgb, var(--ui-text) 4.2%, var(--ui-surface))
			),
			light-dark(
				color-mix(in srgb, var(--ui-primary) 5%, #ffffff),
				color-mix(in srgb, var(--ui-primary) 6%, var(--ui-surface))
			)
		);
		box-shadow:
			var(
				--ui-tile-shadow,
				0 10px 26px -10px light-dark(rgba(48, 36, 84, 0.14), rgba(0, 0, 0, 0.44)),
				0 2px 6px -1px light-dark(rgba(48, 36, 84, 0.06), rgba(0, 0, 0, 0.24))
			),
			inset 0 1px 0 var(--ui-tile-rim, rgba(255, 255, 255, 0.88)),
			inset 0 0 0 1px color-mix(in srgb, var(--ui-primary) 16%, var(--ui-border));
		overflow: hidden;
	}
	.install-panel--padded {
		padding: 24px 26px;
	}
	.install-primary {
		min-inline-size: 136px;
	}
	.install-primary :deep([data-ui-part='button-content']) {
		position: relative;
	}
	.install-primary :deep([data-ui-part='button-leading']) {
		position: absolute;
		inset-inline-start: auto;
		inset-inline-end: calc(100% + 8px);
	}

	/* 确认页双栏（存在可选功能时宽屏分栏） */
	.install-resolve-grid {
		display: grid;
		grid-template-columns: 1fr;
	}
	.install-resolve-col {
		min-inline-size: 0;
	}
	.install-panel__section-head {
		padding: 16px 22px 6px;
	}
	.install-panel__section-head h4,
	.install-panel__heading {
		margin: 0;
		font-size: 12.5px;
		font-weight: 650;
		color: var(--ui-muted);
		letter-spacing: 0.01em;
	}
	.install-panel__section {
		display: grid;
		gap: 12px;
		padding: 18px 22px 12px;
	}
	.install-panel__hint {
		margin: 0;
		font-size: 12px;
		color: var(--ui-muted);
		line-height: 1.5;
	}

	/* 可选功能开关 */
	.install-options {
		margin: 0;
		padding: 0;
		list-style: none;
	}
	.install-options li {
		border-bottom: 1px solid color-mix(in srgb, var(--ui-border) 48%, transparent);
	}
	.install-options li:last-child {
		border-bottom: 0;
	}
	.install-option {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 16px;
		padding: 14px 22px;
		cursor: pointer;
		transition: background-color 140ms ease;
	}
	.install-option:hover {
		background: color-mix(in srgb, var(--ui-text) 2.5%, transparent);
	}
	.install-option-text {
		display: grid;
		gap: 2px;
		min-inline-size: 0;
		flex: 1;
	}
	.install-option-text strong {
		font-size: 14px;
		font-weight: 640;
		color: var(--ui-text);
	}
	.install-option-description {
		display: grid;
		gap: 2px;
		font-size: 12.5px;
		line-height: 1.48;
		color: var(--ui-muted);
	}
	.install-option-issue {
		color: var(--ui-warning);
		font-weight: 560;
	}
	.install-option-text small {
		margin-top: 2px;
		font-size: 11.5px;
		color: var(--ui-muted);
		opacity: 0.78;
		overflow-wrap: anywhere;
	}
	.install-option-switch {
		position: relative;
		appearance: none;
		inline-size: 40px;
		block-size: 24px;
		flex: none;
		margin: 0;
		border: 0;
		border-radius: 999px;
		background: color-mix(in srgb, var(--ui-text) 18%, var(--ui-background));
		cursor: pointer;
		transition: background-color 160ms ease;
	}
	.install-option-switch::after {
		position: absolute;
		top: 3px;
		left: 3px;
		inline-size: 18px;
		block-size: 18px;
		border-radius: 999px;
		background: #ffffff;
		box-shadow: 0 1px 3px rgba(0, 0, 0, 0.22);
		content: '';
		transition: transform 180ms cubic-bezier(0.22, 1, 0.36, 1);
	}
	.install-option-switch:checked {
		background: var(--ui-primary);
	}
	.install-option-switch:checked::after {
		transform: translateX(16px);
	}
	.install-option-switch:disabled {
		opacity: 0.45;
		cursor: not-allowed;
	}
	.install-option-switch:focus-visible {
		outline: 2px solid color-mix(in srgb, var(--ui-primary) 55%, transparent);
		outline-offset: 2px;
	}

	/* 依赖与包变更列表 */
	.resolution-hint {
		display: grid;
		gap: 8px;
		font-size: 12.5px;
		line-height: 1.5;
	}
	.install-required-only {
		justify-self: start;
	}
	.native-packages {
		display: none;
	}
	.install-plan {
		margin: 0;
		padding: 0;
		list-style: none;
		border-top: 1px solid color-mix(in srgb, var(--ui-border) 48%, transparent);
	}
	.install-plan-row {
		display: grid;
		grid-template-columns: minmax(0, 1fr) auto;
		align-items: center;
		gap: 6px 14px;
		padding: 12px 0;
		border-bottom: 1px solid color-mix(in srgb, var(--ui-border) 44%, transparent);
	}
	.install-plan-row:last-child {
		border-bottom: 0;
	}
	.install-plan-identity {
		min-inline-size: 0;
		display: grid;
		gap: 2px;
	}
	.install-plan-identity strong {
		font-size: 13.5px;
		font-weight: 630;
		line-height: 1.35;
	}
	.install-plan-identity small {
		display: flex;
		flex-wrap: wrap;
		gap: 2px 8px;
		font-size: 11.5px;
		line-height: 1.4;
		color: var(--ui-muted);
		overflow-wrap: anywhere;
	}
	.install-plan-meta {
		display: inline-flex;
		align-items: center;
		justify-content: flex-end;
		gap: 10px;
		justify-self: end;
		align-self: center;
		flex: none;
	}
	.install-plan-versions {
		display: inline-flex;
		align-items: center;
		justify-content: flex-end;
		gap: 8px;
		margin: 0;
		font-size: 12px;
		line-height: 1;
		font-variant-numeric: tabular-nums;
	}
	.install-plan-versions > div {
		display: inline-flex;
		align-items: center;
		gap: 4px;
	}
	.install-plan-versions dt {
		display: none;
	}
	.install-plan-versions dd {
		margin: 0;
		line-height: 1;
		color: var(--ui-muted);
		font-weight: 560;
		white-space: nowrap;
		text-align: end;
	}
	.install-plan-action[data-ui='badge'] {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		min-inline-size: 46px;
		block-size: 24px;
		padding: 0 9px;
		line-height: 1;
		flex: none;
	}
	.install-plan-issue,
	.install-plan-path {
		grid-column: 1 / -1;
		font-size: 12px;
		color: var(--ui-danger);
	}
	.install-plan-path {
		color: var(--ui-muted);
	}
	.install-upgrade-comparison {
		overflow-x: auto;
	}
	.install-upgrade-comparison table {
		width: 100%;
		border-collapse: collapse;
		font-size: 13px;
	}
	.install-upgrade-comparison th,
	.install-upgrade-comparison td {
		padding: 8px 6px;
		text-align: start;
		border-bottom: 1px solid color-mix(in srgb, var(--ui-border) 48%, transparent);
	}
	.install-upgrade-comparison thead th {
		font-size: 11.5px;
		font-weight: 600;
		color: var(--ui-muted);
	}
	.install-upgrade-version {
		font-variant-numeric: tabular-nums;
		white-space: nowrap;
	}
	.install-upgrade-arrow {
		color: var(--ui-muted);
		text-align: center;
	}
	.install-upgrade-reuse-detail {
		display: inline-flex;
		align-items: center;
		gap: 8px;
		line-height: 1;
	}
	.install-upgrade-reuse-badge[data-ui='badge'] {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		block-size: 22px;
		padding: 0 8px;
		line-height: 1;
	}

	/* 进度与 100% 完成保留面板 */
	.install-progress-panel {
		padding: 22px 24px 24px;
		display: grid;
		gap: 16px;
	}
	.install-progress-head {
		display: flex;
		align-items: flex-start;
		justify-content: space-between;
		gap: 12px;
	}
	.install-progress-title {
		display: inline-flex;
		align-items: center;
		gap: 7px;
		font-size: 15.5px;
		font-weight: 670;
		color: var(--ui-text);
	}
	.install-progress-title.is-done {
		color: var(--ui-success);
	}
	.install-progress-title.is-failed {
		color: var(--ui-danger);
	}
	.install-progress-sub {
		margin-top: 3px;
		font-size: 12.5px;
		color: var(--ui-muted);
		font-variant-numeric: tabular-nums;
	}
	.install-progress-pct {
		font-family: var(--ui-font-numeral);
		font-size: 18px;
		font-weight: 760;
		font-variant-numeric: tabular-nums;
		color: var(--ui-primary);
	}
	.install-progress-pct.is-done {
		color: var(--ui-success);
	}
	.install-progress-pct.is-failed {
		color: var(--ui-danger);
	}
	.install-progress-bar {
		height: 7px;
		border-radius: 999px;
		background: color-mix(in srgb, var(--ui-text) 8%, var(--ui-background));
		overflow: hidden;
	}
	.install-progress-bar__fill {
		height: 100%;
		border-radius: 999px;
		background: var(--ui-primary);
		transition:
			width 320ms cubic-bezier(0.22, 1, 0.36, 1),
			background-color 240ms ease;
	}
	.install-progress-bar__fill.is-done {
		background: var(--ui-success);
	}
	.install-progress-bar__fill.is-failed {
		background: var(--ui-danger);
	}
	.install-progress {
		margin: 0;
		padding: 0;
		list-style: none;
		display: grid;
		gap: 10px;
	}
	.install-progress-item {
		display: flex;
		align-items: center;
		gap: 10px;
		padding: 10px 14px;
		border-radius: 13px;
		background: light-dark(
			color-mix(in srgb, var(--ui-background) 50%, #ffffff),
			color-mix(in srgb, var(--ui-background) 54%, var(--ui-surface))
		);
		min-inline-size: 0;
	}
	.install-progress-item :deep([data-ui='progress-row']) {
		flex: 1;
		min-inline-size: 0;
		--ui-progress-row-padding-block: 0;
	}
	.install-progress-item__status {
		font-size: 12px;
		color: var(--ui-muted);
		white-space: nowrap;
		flex: none;
	}
	.install-progress-item[data-state='running'] .install-progress-item__status {
		color: var(--ui-primary);
		font-weight: 600;
	}
	.install-progress-item[data-state='succeeded'] .install-progress-item__status {
		color: var(--ui-success);
		font-weight: 560;
	}
	.install-progress-item[data-state='failed'] .install-progress-item__status {
		color: var(--ui-danger);
		font-weight: 600;
	}
	.install-progress-item__cfg {
		--ui-button-height: 26px;
		--ui-button-radius: 999px;
		--ui-button-padding-inline: 11px;
		--ui-button-font-size: 11.5px;
		flex: none;
	}

	@container (min-width: 760px) {
		.install-resolve-grid.has-options {
			grid-template-columns: minmax(0, 1fr) minmax(0, 1.1fr);
		}
		.install-resolve-grid.has-options .install-resolve-col--options {
			border-inline-end: 1px solid color-mix(in srgb, var(--ui-border) 48%, transparent);
		}
	}

	@container (max-width: 660px) {
		.install-view {
			padding: 10px 0 28px;
		}
		.install-hero {
			grid-template-columns: auto minmax(0, 1fr);
			gap: 14px;
			padding: 18px;
			border-radius: 20px;
		}
		.install-hero__icon {
			inline-size: 60px;
			block-size: 60px;
			border-radius: 17px;
		}
		.install-hero__title h2 {
			font-size: 20px;
		}
		.install-hero__desc {
			font-size: 12.5px;
		}
		.install-hero__actions {
			grid-column: 1 / -1;
			flex-direction: column;
			align-items: stretch;
		}
		.install-hero__actions :deep([data-ui='button']) {
			inline-size: 100%;
			--ui-button-radius: 999px;
		}
		.install-panel {
			border-radius: 18px;
		}
		.install-panel__section {
			padding: 16px 16px 8px;
		}
		.install-progress-panel {
			padding: 16px;
		}
		.install-option {
			padding: 13px 16px;
		}
	}
</style>
