<script setup lang="ts">
	import { AppWindow, ArrowRight, Check, Package, Puzzle, X } from '@lucide/vue';
	import { useTimeoutFn } from '@vueuse/core';
	import { computed, ref, useId, watch } from 'vue';
	import { useI18n } from 'vue-i18n';
	import type { PluginManifest } from '../../plugin/runtime/plugin-manifest-types.js';
	import { resolvePluginIcon } from '../../plugin/runtime/plugin-browser-api.js';
	import type { UiProgressState } from '../../ui/ui-component-types.js';
	import {
		UiBadge,
		UiButton,
		UiDialog,
		UiScrollArea,
		UiList,
		UiListItem,
		UiProgressRow,
		UiTransition,
	} from '../../ui/ui-components-api.js';
	import MarketplaceNotice from './MarketplaceNotice.vue';
	import MarketplaceDependencyResult from './MarketplaceDependencyResult.vue';
	import MarketplaceOperationButton from './MarketplaceOperationButton.vue';
	import MarketplaceStatusBadge from './MarketplaceStatusBadge.vue';
	import type { MarketplaceInstallIssue, MarketplaceInstallStep } from './marketplace-install-types.js';
	import type { MarketplaceInstallDialogState } from './marketplace-install-dialog-types.js';
	import { marketplaceDescription, marketplaceLabel, marketplacePackageName } from './marketplace-presentation.js';
	import { useMarketplaceLoading } from './use-marketplace-loading.js';

	const { installation, previewPackage, previewVersion, repositoryLabel, dependencyName } = defineProps<{
		repositoryLabel?: string;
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
	const targetIcon = computed(() => {
		const pack = targetPackage.value;
		if (!pack) return Package;
		return resolvePluginIcon(pack.nexus.icon) ?? (pack.nexus.kind === 'application' ? AppWindow : Puzzle);
	});
	const stages = ['details', 'resolve', 'install', 'configure'] as const;
	const failed = computed(() => installation?.submissionFailed || operation.value?.state === 'failed');
	const succeeded = computed(() => operation.value?.state === 'succeeded');
	const installing = computed(
		() => installation?.submitting || operation.value?.state === 'queued' || operation.value?.state === 'running',
	);
	// 快速完成时跳过进度页，已展开的进度至少保留到可以看清。
	const progressVisible = ref(false);
	const {
		isPending: holdingProgress,
		start: holdProgress,
		stop: stopHoldingProgress,
	} = useTimeoutFn(() => {}, 320, { immediate: false });
	const { start: revealProgress, stop: stopRevealingProgress } = useTimeoutFn(
		() => {
			progressVisible.value = true;
			holdProgress();
		},
		350,
		{ immediate: false },
	);
	watch([open, installing, succeeded, failed], ([isOpen, running, complete, hasFailed]) => {
		stopRevealingProgress();
		if (!isOpen || hasFailed || (!running && !complete)) {
			progressVisible.value = false;
			stopHoldingProgress();
		} else if (running && !complete && !progressVisible.value) {
			revealProgress();
		}
	});
	const stage = computed(() => {
		if (!installation) return 'details';
		if (succeeded.value) return holdingProgress.value ? 'install' : 'configure';
		return failed.value || progressVisible.value ? 'install' : 'resolve';
	});
	const confirmation = computed(
		() => installation?.requireConfirmation && stage.value === 'resolve' && !installing.value,
	);
	const dialogTitle = computed(() => {
		if (confirmation.value && update.value) return t('marketplace.installFlow.upgradePreview');
		return t(stage.value === 'details' ? 'marketplace.pluginDetails' : 'marketplace.installFlow.title');
	});
	const pendingResolution = computed(() => stage.value === 'resolve' && (planning.value || installing.value));
	const showResolution = useMarketplaceLoading(pendingResolution);
	const keepDetails = ref(false);
	watch([stage, pendingResolution], ([, pending], [previous]) => {
		keepDetails.value = pending && (previous === 'details' || keepDetails.value);
	});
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
	const reviewingPlan = ref(false);
	const bodyStage = computed(() => {
		if (resolutionView.value || (reviewingPlan.value && stage.value === 'configure')) return 'resolve';
		if (!pendingResolution.value) return stage.value;
		const matchesDetails = previewPackage?.name === targetId.value && previewVersion === targetVersion.value;
		return !confirmation.value && keepDetails.value && matchesDetails && !showResolution.value
			? 'details'
			: 'loading';
	});
	const nativePackages = computed(
		() =>
			installation?.nativeSteps.map((step) => {
				const source = step.distribution?.tarball ?? step.repository?.url;
				return { id: step.package.name, source: source && new URL(source).host };
			}) ?? [],
	);
	const stageScroll = ref<InstanceType<typeof UiScrollArea>>();
	const secondaryAction = ref<InstanceType<typeof UiButton>>();
	watch(
		stage,
		(current, previous) => {
			if (current !== 'configure') reviewingPlan.value = false;
			if (previous === 'details' && current !== 'details') secondaryAction.value?.focus({ preventScroll: true });
		},
		{ flush: 'post' },
	);
	watch(
		[bodyStage, visiblePlan],
		([stage, current], [previous, last]) => {
			if (stage === previous && current?.options?.length && last?.options?.length) return;
			stageScroll.value?.scrollTop();
		},
		{ flush: 'post' },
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
	// 手机上目标包名已在顶部显示。仅单一原生目标把下载主机移至同一个清单行，不能藏掉信任来源。
	const inlineNativeSource = computed(() => {
		const packages = nativePackages.value;
		if (!compareVersions.value && packages.length === 1 && packages[0].id === targetId.value)
			return packages[0].source;
	});
	const resolutionRows = computed(() => {
		const steps = visiblePlan.value?.steps ?? [];
		const rows =
			groupedUpdate.value || compareVersions.value
				? [...changes.value, ...steps.filter(({ action }) => action === 'reuse')]
				: steps;
		if (!compareVersions.value) return rows;
		const target = rows.find(({ package: item }) => item.name === targetId.value);
		return target ? [target, ...rows.filter((step) => step !== target)] : rows;
	});
	// 失败与成功共用同一组显示行。仅作展示，不把受阻项或无计划的错误传给提交入口。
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

	const installationRows = computed(() =>
		(plan.value?.steps ?? []).map<{ id: string; name: string; state: UiProgressState }>(({ package: pack }) => {
			const completed = succeeded.value || operation.value?.completedPackages?.includes(pack.name);
			const step = operation.value?.step;
			const current = step?.pluginId === pack.name && (step.phase === 'download' || step.phase === 'register');
			const state = completed ? 'succeeded' : current ? (failed.value ? 'failed' : 'running') : 'pending';
			return { id: pack.name, name: marketplacePackageName(pack, locale.value), state };
		}),
	);

	const configurationRows = computed(() =>
		(plan.value?.steps ?? []).map(({ package: pack }) => {
			const item = installation?.installed?.find(
				({ pluginId, version }) => pluginId === pack.name && version === pack.version,
			);
			const presentation = item && installation?.presentations.get(item.pluginId);
			return {
				id: pack.name,
				name: marketplacePackageName(pack, locale.value),
				version: pack.version,
				status: presentation?.status ?? (checking.value ? 'starting' : 'unavailable'),
				application: presentation?.configuration,
			};
		}),
	);
	const configured = computed(() =>
		configurationRows.value.every(({ status }) => status === 'available' || status === 'disabled'),
	);
	const stageSteps = computed(() => {
		const current = stages.indexOf(stage.value);
		const blocked = stage.value === 'resolve' && !planning.value && !hasInstallablePlan.value;
		const currentState = failed.value || blocked ? 'failed' : 'current';
		return stages.map((id, index) => {
			const complete =
				index < current ||
				(id === 'install' && succeeded.value) ||
				(id === 'configure' && stage.value === id && configured.value);
			return {
				id,
				current: index === current,
				state: complete ? 'complete' : index > current ? 'pending' : currentState,
			};
		});
	});
	const secondaryLabel = computed(() => {
		if (stage.value === 'configure')
			return t(reviewingPlan.value ? 'marketplace.installFlow.back' : 'marketplace.installFlow.reviewPlan');
		return t(installing.value || holdingProgress.value ? 'marketplace.close' : 'marketplace.cancel');
	});
	const primaryLabel = computed(() => {
		if (canRetry.value || retrying.value) return t('marketplace.retryInstallation');
		if (stage.value === 'configure')
			return t(configured.value ? 'marketplace.installFlow.done' : 'marketplace.installFlow.later');
		if ((canConfirmInstall.value || options.value.length) && !update.value)
			return t('marketplace.installFlow.confirmNative');
		return t(update.value ? 'marketplace.confirmUpdate' : 'marketplace.confirmInstall');
	});

	function secondary() {
		if (stage.value === 'configure') reviewingPlan.value = !reviewingPlan.value;
		else open.value = false;
	}

	function primary() {
		if (canRetry.value && !installation?.busy) emit('retry');
		else if (canConfirmInstall.value && !installation?.busy) emit('confirmInstall');
		else if (stage.value === 'configure') emit('finish');
	}
</script>

<template>
	<UiDialog
		v-model:open="open"
		@close-auto-focus="emit('closeAutoFocus', $event)"
		class="marketplace-install-dialog marketplace-operation-dialog"
		gutter="auto"
		draggable
		transition-preset="fade"
		persistence-key="marketplace.install"
		:title="dialogTitle"
		:close-label="t('closeApplication')"
	>
		<template #body>
			<UiScrollArea
				ref="stageScroll"
				class="install-scroll"
				role="region"
				:aria-label="t('marketplace.installFlow.' + stage)"
				tabindex="0"
			>
				<template #default>
					<div class="install-overview-frame">
						<div class="install-overview">
							<div v-if="targetName" class="install-target" :data-kind="targetPackage?.nexus.kind">
								<span class="install-target__icon" aria-hidden="true">
									<component :is="targetIcon" :size="20" />
								</span>
								<div class="install-target__identity" data-ui-selection="text">
									<strong :title="targetName">{{ targetName }}</strong>
									<span v-if="targetId !== targetName" :title="targetId">{{ targetId }}</span>
								</div>
								<UiBadge v-if="targetVersion" class="install-target__version" :title="targetVersion"
									>v{{ targetVersion }}</UiBadge
								>
							</div>
							<ol class="install-stages" role="list" :aria-label="t('marketplace.installFlow.title')">
								<li
									v-for="(step, index) in stageSteps"
									:key="step.id"
									:aria-label="t('marketplace.installFlow.' + step.id)"
									:aria-current="step.current ? 'step' : undefined"
									:data-state="step.state"
								>
									<span class="install-stages__marker" aria-hidden="true">
										<Check v-if="step.state === 'complete'" :size="15" />
										<X v-else-if="step.state === 'failed'" :size="15" />
										<template v-else>{{ index + 1 }}</template>
									</span>
									<span class="install-stages__label" aria-hidden="true">
										<span class="install-stages__label-full">{{
											t('marketplace.installFlow.' + step.id)
										}}</span>
										<span class="install-stages__label-compact">{{
											t('marketplace.installFlow.shortStage.' + step.id)
										}}</span>
									</span>
								</li>
							</ol>
						</div>
					</div>
					<div class="install-stage-body">
						<UiTransition preset="fade" :appear="false">
							<div
								:key="bodyStage === 'install' && failed ? 'install-failed' : bodyStage"
								class="install-stage-view"
								:aria-busy="pendingResolution || undefined"
							>
								<div v-if="bodyStage === 'details'" :inert="stage !== 'details'">
									<slot name="details" />
								</div>
								<MarketplaceDependencyResult
									v-else-if="bodyStage === 'loading'"
									pending
									resolving-install
									:immediate="showResolution"
								/>
								<template v-else-if="bodyStage === 'resolve'">
									<template v-if="options.length">
										<h3>{{ t('marketplace.installFlow.optionalFeatures') }}</h3>
										<UiList class="install-options">
											<li v-for="(option, index) in options" :key="option.pluginId">
												<label class="install-option">
													<input
														type="checkbox"
														:value="option.pluginId"
														:aria-label="option.name"
														:aria-describedby="
															option.description || option.issue
																? optionId + '-' + index
																: undefined
														"
														:checked="option.checked"
														:disabled="
															!!option.issue || !confirmation || installation?.busy
														"
														@change="
															emit(
																'selectOptional',
																option.pluginId,
																($event.target as HTMLInputElement).checked,
															)
														"
													/>
													<span class="install-option-text">
														<strong>{{ option.name }}</strong>
														<span
															v-if="option.description || option.issue"
															:id="optionId + '-' + index"
															class="install-option-description"
														>
															<span v-if="option.description">{{
																option.description
															}}</span>
															<span v-if="option.issue" class="install-option-issue">{{
																option.issue
															}}</span>
														</span>
														<small
															v-if="option.version && option.checked && !compareVersions"
														>
															{{ option.pluginId }} · v{{ option.version
															}}<template v-if="option.source">
																· {{ option.source }}</template
															>
														</small>
													</span>
												</label>
											</li>
										</UiList>
									</template>
									<h3>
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
										<ul
											v-else
											class="native-packages"
											:data-inline="inlineNativeSource ? true : undefined"
											data-ui-selection="text"
										>
											<li v-for="item in nativePackages" :key="item.id">
												{{ item.id }}<span v-if="item.source"> · {{ item.source }}</span>
											</li>
										</ul>
									</MarketplaceNotice>
									<UiList v-if="displayRows.length" class="install-plan">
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
													<span
														v-if="row.step && row.id === targetId && inlineNativeSource"
														class="install-native-source"
														>{{ inlineNativeSource }}</span
													>
												</small>
											</div>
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
									</UiList>
									<p v-if="groupedUpdate && hasInstallablePlan">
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
													<th scope="col">
														{{ t('marketplace.installFlow.pluginColumn') }}
													</th>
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
														{{
															t('marketplace.installFlow.unchangedVersion', {
																version: step.package.version,
															})
														}}
													</td>
													<template v-else>
														<td class="install-upgrade-version">
															{{
																step.previous
																	? `v${step.previous.version}`
																	: t('marketplace.installFlow.notInstalled')
															}}
														</td>
														<td class="install-upgrade-arrow" aria-hidden="true">
															<ArrowRight :size="14" />
														</td>
														<td class="install-upgrade-version install-upgrade-target">
															v{{ step.package.version }}
														</td>
													</template>
												</tr>
											</tbody>
										</table>
									</div>
									<MarketplaceDependencyResult
										v-if="visiblePlan?.affected?.length"
										:dependents="visiblePlan.affected"
									/>
								</template>
								<template v-else-if="bodyStage === 'install'">
									<h3>{{ t('marketplace.installFlow.install') }}</h3>
									<UiList class="install-progress">
										<li v-for="row in installationRows" :key="row.id">
											<UiProgressRow
												:label="row.name"
												:state="row.state"
												:status-label="t('marketplace.installFlow.progress.' + row.state)"
												:show-progress="false"
												status-display="icon"
											/>
										</li>
									</UiList>
									<MarketplaceDependencyResult
										v-if="plan?.affected?.length"
										:dependents="plan.affected"
									/>
								</template>
								<template v-else>
									<h3>{{ t('marketplace.installFlow.configure') }}</h3>
									<UiList>
										<UiListItem
											v-for="row in configurationRows"
											:key="row.id"
											:title="row.name"
											:description="row.version"
											class="install-configuration"
										>
											<template #actions>
												<MarketplaceStatusBadge :status="row.status" />
												<UiButton
													v-if="row.application"
													@click="emit('configure', row.application.key)"
												>
													{{ t('marketplace.installFlow.openConfiguration') }}
												</UiButton>
											</template>
										</UiListItem>
									</UiList>
								</template>
							</div>
						</UiTransition>
					</div>
				</template>
			</UiScrollArea>
		</template>
		<template #footer>
			<slot v-if="stage === 'details'" name="detailsFooter" />
			<template v-else>
				<UiButton ref="secondaryAction" class="install-secondary" @click="secondary">
					{{ secondaryLabel }}
				</UiButton>
				<MarketplaceOperationButton
					class="install-primary"
					:class="{ 'install-retry': canRetry || retrying }"
					:tone="stage !== 'configure' || configured ? 'primary' : 'neutral'"
					:appearance="stage !== 'configure' || configured ? 'solid' : 'soft'"
					:pending="stage !== 'configure' && !canRetry && !canConfirmInstall"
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
			</template>
		</template>
	</UiDialog>
</template>

<style scoped>
	:global(.marketplace-install-dialog) {
		--ui-dialog-footer-min-content-height: var(--ui-dialog-action-height, 40px);
	}

	:global(.marketplace-install-dialog[data-compact]) {
		block-size: 496px;
	}

	:global(.marketplace-install-dialog[data-ui='dialog'] [data-ui-part='dialog-header']),
	:global(.marketplace-install-dialog[data-ui='dialog'] [data-ui-part='dialog-footer']) {
		padding-inline: var(--ui-dialog-padding, 26px);
	}

	.install-primary[data-loading-placement='leading'] :deep([data-ui-part='button-leading']) {
		position: relative;
		inset-inline-start: auto;
	}

	.resolution-hint,
	.native-packages {
		margin: 6px 0 0;
		padding: 0;
		list-style: none;
		overflow-wrap: anywhere;
		font-size: 13px;
	}

	.install-scroll {
		flex: 1 1 0;
		min-block-size: 0;
		min-inline-size: 0;
		overflow: hidden;
	}

	.install-scroll :deep(> [data-ui-scroll-viewport]) {
		container-type: size;
		block-size: 100%;
		overscroll-behavior: contain;
		padding: 0 var(--ui-dialog-padding, 26px) 10px;
	}

	.install-overview-frame {
		position: sticky;
		inset-block-start: 0;
		z-index: 1;
		padding-block: 14px;
		background: var(--ui-dialog-background, var(--ui-surface));
	}

	@container (max-height: 260px) {
		.install-overview-frame {
			position: static;
		}
	}

	.install-overview {
		container-type: inline-size;
		overflow: hidden;
		border: 1px solid var(--ui-border);
		border-radius: 12px;
	}

	.install-target {
		--target-accent: var(--ui-primary);
		display: grid;
		grid-template-columns: auto minmax(0, 1fr) fit-content(32%);
		align-items: center;
		gap: 10px;
		min-width: 0;
		padding: 10px 12px;
		border-bottom: 1px solid var(--ui-border);
		background: color-mix(in srgb, var(--target-accent) 4%, var(--ui-surface));
	}

	.install-target[data-kind='extension'] {
		--target-accent: var(--ui-success);
	}

	.install-target__identity {
		display: grid;
		gap: 3px;
		min-width: 0;
	}

	.install-target__identity > * {
		min-width: 0;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.install-target__identity strong {
		font-size: 15px;
		font-weight: 650;
	}

	.install-target__identity span {
		color: var(--ui-muted);
		font-size: 11px;
	}

	.install-target__icon {
		display: grid;
		width: 36px;
		height: 36px;
		place-items: center;
		border-radius: 8px;
		background: color-mix(in srgb, var(--target-accent) 12%, transparent);
		color: var(--target-accent);
	}

	.install-target__version {
		display: block;
		min-width: 0;
		font-variant-numeric: tabular-nums;
		text-align: end;
		font-size: 13px;
		white-space: normal;
		overflow-wrap: anywhere;
	}

	@container (max-width:340px) {
		.install-target {
			grid-template-columns: auto minmax(0, 1fr);
			gap: 4px 8px;
		}
		.install-target__icon {
			grid-row: span 2;
		}
		.install-target__version {
			grid-column: 2;
			padding: 0;
			text-align: start;
			color: var(--ui-text);
			background: transparent;
		}
	}

	.marketplace-install-dialog[data-compact] .install-target:has(.install-target__version) {
		grid-template-columns: auto fit-content(50%) minmax(0, 1fr);
		gap: 3px 8px;
	}
	.marketplace-install-dialog[data-compact] .install-target:has(.install-target__version) .install-target__icon {
		grid-area: 1 / 1 / span 2;
	}
	.marketplace-install-dialog[data-compact] .install-target__identity:has(+ .install-target__version) {
		display: contents;
	}
	.marketplace-install-dialog[data-compact] .install-target__identity:has(+ .install-target__version) span {
		grid-area: 2 / 2 / auto / -1;
	}
	.marketplace-install-dialog[data-compact] .install-target__version {
		grid-area: 1 / 3;
		justify-self: start;
		font-size: 14px;
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
	}

	.install-stages {
		display: grid;
		grid-template-columns: repeat(4, minmax(0, 1fr));
		margin: 0;
		padding: 12px 0;
		list-style: none;
	}

	.install-stages li {
		--step-size: 28px;
		position: relative;
		display: grid;
		grid-template-rows: var(--step-size) auto;
		justify-items: center;
		align-content: start;
		gap: 5px;
		min-width: 0;
		padding-inline: 4px;
		color: var(--ui-muted);
	}

	.install-stages li:not(:last-child)::after {
		position: absolute;
		inset-block-start: calc((var(--step-size) - 2px) / 2);
		inset-inline-start: 50%;
		inline-size: 100%;
		block-size: 2px;
		background: var(--ui-border);
		content: '';
	}

	.install-stages li[data-state='complete']::after {
		background: var(--ui-primary);
	}

	.install-stages__marker {
		z-index: 1;
		display: grid;
		place-items: center;
		inline-size: var(--step-size);
		block-size: var(--step-size);
		border: 1px solid var(--ui-border);
		border-radius: 50%;
		background: var(--ui-surface);
		font-size: 12px;
		font-weight: 650;
		font-variant-numeric: tabular-nums;
	}

	.install-stages li:is([data-state='current'], [data-state='complete']) {
		color: var(--ui-primary);
	}

	.install-stages li[data-state='current'] .install-stages__marker {
		border-color: transparent;
		background: var(--ui-primary);
		color: var(--ui-primary-text, #fff);
	}

	.install-stages li[data-state='failed'] {
		color: var(--ui-danger);
	}

	.install-stages li:is([data-state='complete'], [data-state='failed']) .install-stages__marker {
		border-color: currentColor;
	}

	.install-stages__label {
		overflow-wrap: anywhere;
		font-size: 12px;
		font-weight: 600;
		line-height: 1.35;
		text-align: center;
	}

	.install-stages__label-compact {
		display: none;
	}

	@container (max-width: 540px) {
		.install-stages__label-full {
			display: none;
		}

		.install-stages__label-compact {
			display: inline;
		}
	}

	@container (max-width: 340px) {
		.install-stages li {
			--step-size: 24px;
			gap: 4px;
			padding-inline: 2px;
		}
		.install-stages__label {
			font-size: 12px;
		}
	}

	@media (max-width: 360px) {
		.install-secondary,
		.install-primary {
			--ui-button-padding-inline: 6px;
		}
		.install-retry {
			--ui-button-font-size: 13px;
		}
	}

	.install-stage-body {
		position: relative;
	}

	.install-stage-view {
		--marketplace-impact-content-height: max(170px, calc(100cqh - 230px));
		display: grid;
		gap: 8px;
		min-inline-size: 0;
	}

	.install-stage-view[inert] {
		position: absolute;
		inset: 0;
		overflow: clip;
		pointer-events: none;
	}

	.install-stage-body h3 {
		margin: 0;
		font-size: 14px;
		font-weight: 650;
	}

	.install-stage-body p {
		margin: 0;
		font-size: 13px;
		color: var(--ui-muted);
	}

	.install-stage-body :deep([data-ui='list-item']) {
		--ui-list-item-padding: 9px 12px;
		min-block-size: 52px;
	}

	@container (max-width:400px) {
		.install-stage-body .install-configuration {
			display: grid;
			grid-template-columns: minmax(0, 1fr);
			gap: 8px;
		}
		.install-configuration :deep([data-ui-part='list-item-actions']) {
			max-width: none;
			justify-content: space-between;
			gap: 8px;
		}
		.install-configuration :deep([data-ui='button']) {
			max-inline-size: 100%;
			height: auto;
			padding-block: 6px;
			white-space: normal;
			overflow-wrap: anywhere;
			line-height: 1.35;
		}
		.install-configuration :deep([data-ui-part='list-item-description']) {
			white-space: normal;
			overflow-wrap: anywhere;
		}
	}
	@container (min-width: 208px) and (max-width: 400px) {
		.marketplace-install-dialog[data-compact] .install-configuration {
			grid-template-columns: minmax(0, 1fr) fit-content(48%);
		}
		.marketplace-install-dialog[data-compact] .install-configuration :deep([data-ui-part='list-item-actions']) {
			display: contents;
		}
		.marketplace-install-dialog[data-compact] .install-configuration :deep([role='status']) {
			min-inline-size: 0;
			justify-self: end;
		}
		.marketplace-install-dialog[data-compact] .install-configuration :deep([data-ui='button']) {
			grid-column: 1 / -1;
			justify-self: stretch;
		}
	}

	.install-upgrade-comparison {
		--_plan-edge: color-mix(in srgb, var(--ui-primary) 14%, var(--ui-border));
		overflow: hidden;
		border: 1px solid var(--_plan-edge);
		border-radius: 12px;
		background: var(--ui-surface);
	}

	.install-upgrade-comparison table {
		inline-size: 100%;
		border-collapse: collapse;
		table-layout: fixed;
	}

	.install-upgrade-plugin-column {
		width: 42%;
	}

	.install-upgrade-arrow-column {
		width: 24px;
	}

	.install-upgrade-comparison :is(th, td) {
		padding: 9px clamp(6px, 2cqi, 14px);
		text-align: start;
		overflow-wrap: anywhere;
	}

	.install-upgrade-comparison thead {
		background: color-mix(in srgb, var(--ui-text) 4%, transparent);
		color: var(--ui-muted);
		font-size: 11px;
	}

	.install-upgrade-comparison tbody tr {
		border-block-start: 1px solid var(--_plan-edge);
	}

	.install-upgrade-comparison tbody tr[data-target] {
		background: color-mix(in srgb, var(--ui-primary) 6%, transparent);
	}

	.install-upgrade-comparison tbody th,
	.install-upgrade-version {
		font-size: 13px;
		font-weight: 620;
	}

	.install-upgrade-version,
	.install-upgrade-reuse {
		font-variant-numeric: tabular-nums;
	}

	.install-upgrade-comparison .install-upgrade-arrow {
		padding-inline: 0;
		color: var(--ui-muted);
		text-align: center;
	}

	.install-upgrade-arrow svg {
		vertical-align: middle;
	}

	.install-upgrade-target {
		color: var(--ui-primary);
	}

	.install-upgrade-reuse {
		color: var(--ui-muted);
		font-size: 12px;
	}

	.install-required-only {
		display: flex;
		margin-block-start: 8px;
		max-inline-size: 100%;
		height: auto;
		padding-block: 6px;
		white-space: normal;
		overflow-wrap: anywhere;
	}

	.install-options > li + li {
		border-block-start: 1px solid var(--ui-list-border, var(--ui-border));
	}

	.install-option {
		display: grid;
		grid-template-columns: auto minmax(0, 1fr);
		align-items: start;
		gap: 10px;
		padding: 10px 12px;
		min-block-size: 48px;
		cursor: pointer;
		line-height: 1.45;
	}

	.install-option:has(input:disabled) {
		cursor: default;
	}

	.install-option:has(input:enabled):is(:hover, :focus-within) {
		background: color-mix(in srgb, var(--ui-primary) 6%, transparent);
	}

	.install-option input {
		accent-color: var(--ui-primary);
		margin: 1px 0 0;
		inline-size: 18px;
		block-size: 18px;
		cursor: inherit;
	}

	.install-option-text,
	.install-option-description {
		display: grid;
		gap: 3px;
		overflow-wrap: anywhere;
		color: var(--ui-muted);
		font-size: 12px;
	}

	.install-option-text strong {
		font-size: 13px;
		font-weight: 600;
		color: var(--ui-text);
	}

	.install-option-text small {
		font-size: 11px;
	}

	.install-option-issue {
		color: var(--ui-danger);
	}

	.install-plan-row {
		display: grid;
		grid-template-columns: minmax(0, 1fr) minmax(0, 1.1fr) auto;
		align-items: start;
		gap: 6px 12px;
		padding: 9px 12px;
	}

	.install-plan-row + .install-plan-row {
		border-block-start: 1px solid var(--ui-list-border, var(--ui-border));
	}

	.install-plan-identity {
		display: grid;
		gap: 3px;
		overflow-wrap: anywhere;
	}

	.install-plan-identity strong {
		font-size: 13px;
		font-weight: 600;
	}

	.install-plan-identity small {
		display: flex;
		flex-wrap: wrap;
		gap: 2px 8px;
		min-inline-size: 0;
		color: var(--ui-muted);
		font-size: 11px;
	}

	.install-plan-identity small > span {
		max-inline-size: 100%;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.install-native-source {
		display: none;
	}

	.install-plan-action {
		grid-column: 3;
		justify-self: end;
	}

	.install-plan-versions {
		display: grid;
		grid-template-columns: repeat(2, minmax(0, 1fr));
		gap: 6px 10px;
		margin: 0;
		overflow-wrap: anywhere;
	}

	.install-plan-versions dt {
		color: var(--ui-muted);
		font-size: 11px;
	}

	.install-plan-versions dd {
		margin: 1px 0 0;
		color: var(--ui-text);
		font-size: 12px;
		font-variant-numeric: tabular-nums;
	}

	.install-plan-path,
	.install-plan-issue {
		grid-column: 1 / -1;
		color: var(--ui-muted);
		font-size: 12px;
		overflow-wrap: anywhere;
	}

	.install-plan-path summary {
		width: fit-content;
		padding-block: 8px;
		color: var(--ui-primary);
		cursor: pointer;
	}

	@container (max-width: 400px) {
		.install-stage-view .install-resolution-notice {
			min-block-size: 66px;
		}

		.native-packages[data-inline],
		.install-plan-identity small[data-target] > span:first-child:not(:only-child) {
			display: none;
		}

		.install-plan-identity small > .install-native-source {
			display: inline;
			white-space: normal;
			overflow-wrap: anywhere;
			overflow: visible;
		}

		.install-upgrade-arrow-column {
			width: 16px;
		}
		.install-upgrade-plugin-column {
			width: 32%;
		}

		.install-upgrade-comparison :is(th, td) {
			padding-inline: 5px;
		}

		.install-plan-row {
			grid-template-columns: minmax(0, 1fr) auto;
		}

		.install-plan-row .install-plan-versions {
			grid-area: 3 / 1 / auto / -1;
		}

		.install-plan-identity {
			display: contents;
		}

		.install-plan-identity small {
			grid-area: 2 / 1 / auto / -1;
		}

		.install-plan-action {
			grid-area: 1 / 2;
		}
	}

	@container (max-width: 265px) {
		.install-stage-view .install-resolution-notice {
			min-block-size: 78px;
			padding-block: 7px;
		}

		.install-plan-versions {
			grid-template-columns: minmax(0, 1fr);
		}

		.install-plan-versions > div {
			display: grid;
			grid-template-columns: 6rem minmax(0, 1fr);
			align-items: baseline;
			gap: 6px;
		}
	}

	.install-progress > li {
		padding: 8px 12px;
		min-block-size: 52px;
	}

	.install-progress > li + li {
		border-top: 1px solid var(--ui-border);
	}

	.install-progress :deep([data-ui-part='progress-row-label']) {
		font-weight: 600;
	}
</style>
