<script setup lang="ts">
	import { AppWindow, ArrowRight, Check, Package, Puzzle, X } from '@lucide/vue';
	import { useTimeoutFn } from '@vueuse/core';
	import { computed, ref, watch } from 'vue';
	import { useI18n } from 'vue-i18n';
	import type { PluginManifest } from '../../plugin/runtime/plugin-manifest-types.js';
	import { resolvePluginIcon } from '../../plugin/runtime/plugin-browser-api.js';
	import type { UiProgressState } from '../../ui/ui-component-types.js';
	import {
		UiBadge,
		UiButton,
		UiDialog,
		UiList,
		UiListItem,
		UiProgressRow,
		UiScrollArea,
		UiSection,
		UiTransition,
	} from '../../ui/ui-components-api.js';
	import MarketplaceNotice from './MarketplaceNotice.vue';
	import MarketplaceDependencyResult from './MarketplaceDependencyResult.vue';
	import MarketplaceOperationButton from './MarketplaceOperationButton.vue';
	import MarketplaceStatusBadge from './MarketplaceStatusBadge.vue';
	import type { MarketplaceInstallDialogState } from './marketplace-install-dialog-types.js';
	import { marketplaceLabel, marketplacePackageName } from './marketplace-presentation.js';
	import { useMarketplaceLoading } from './use-marketplace-loading.js';

	const { installation, previewPackage, previewVersion } = defineProps<{
		installation?: MarketplaceInstallDialogState;
		previewPackage?: PluginManifest;
		previewVersion?: string;
	}>();
	const open = defineModel<boolean>('open', { required: true });
	const emit = defineEmits<{
		closeAutoFocus: [event: Event];
		confirmInstall: [];
		retry: [];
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
	const reviewingPlan = ref(false);
	const bodyStage = computed(() => {
		if (reviewingPlan.value && stage.value === 'configure') return 'resolve';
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
	const stageScroll = ref<HTMLElement>();
	const secondaryAction = ref<InstanceType<typeof UiButton>>();
	watch(
		stage,
		(current, previous) => {
			if (current !== 'configure') reviewingPlan.value = false;
			if (previous === 'details' && current !== 'details')
				secondaryAction.value?.$el.focus({ preventScroll: true });
		},
		{ flush: 'post' },
	);
	watch(bodyStage, () => stageScroll.value?.scrollTo({ top: 0 }), { flush: 'post' });
	const hasInstallablePlan = computed(() => !!plan.value?.steps.length && !plan.value.blockers.length);
	const canConfirmInstall = computed(() => confirmation.value && !planning.value && hasInstallablePlan.value);
	const canRetry = computed(
		() => failed.value || (stage.value === 'resolve' && !planning.value && !hasInstallablePlan.value),
	);
	const update = computed(() => installation?.installed?.some(({ pluginId }) => pluginId === targetId.value));
	const changes = computed(() => plan.value?.steps.filter(({ action }) => action !== 'reuse') ?? []);
	const hasUpdates = computed(() => changes.value.some(({ action }) => action === 'update'));
	const groupedUpdate = computed(() => hasUpdates.value && changes.value.length > 1);
	const compareVersions = computed(() => !!installation?.requireConfirmation && update.value);
	const resolutionRows = computed(() => {
		const steps = plan.value?.steps ?? [];
		const rows =
			groupedUpdate.value || compareVersions.value
				? [...changes.value, ...steps.filter(({ action }) => action === 'reuse')]
				: steps;
		if (!compareVersions.value) return rows;
		const target = rows.find(({ package: item }) => item.name === targetId.value);
		return target ? [target, ...rows.filter((step) => step !== target)] : rows;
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
		if (canRetry.value) return t('marketplace.retryInstallation');
		if (stage.value === 'configure')
			return t(configured.value ? 'marketplace.installFlow.done' : 'marketplace.installFlow.later');
		if (canConfirmInstall.value && !update.value) return t('marketplace.installFlow.confirmNative');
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
		draggable
		transition-preset="fade"
		persistence-key="marketplace.install"
		:title="dialogTitle"
		:close-label="t('closeApplication')"
	>
		<template #body>
			<UiScrollArea as-child gutter="symmetric">
				<div
					ref="stageScroll"
					class="install-body"
					role="region"
					:aria-label="t('marketplace.installFlow.' + stage)"
					tabindex="0"
				>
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
									<MarketplaceDependencyResult
										v-if="!plan || (!plan.steps.length && !plan.blockers.length)"
										resolving-install
										:error="t('notices.MARKETPLACE_INSTALL_PLAN_FAILED')"
									/>
									<template v-else>
										<h3>
											{{
												t(
													compareVersions && resolutionRows.length
														? 'marketplace.installFlow.versionChange'
														: 'marketplace.installFlow.resolve',
												)
											}}
										</h3>
										<MarketplaceNotice
											v-if="nativePackages.length && hasInstallablePlan"
											role="alert"
											:notice="t('marketplace.installFlow.nativeWarning')"
										>
											<ul class="native-packages" data-ui-selection="text">
												<li v-for="item in nativePackages" :key="item.id">
													{{ item.id }}<span v-if="item.source"> · {{ item.source }}</span>
												</li>
											</ul>
										</MarketplaceNotice>
										<UiSection v-if="plan.blockers.length" :title="t('marketplace.blockers')">
											<UiList>
												<UiListItem
													v-for="(issue, index) in plan.blockers"
													:key="index"
													class="install-blocker"
													:title="issue.pluginId"
												>
													<template #description>
														{{ t('marketplace.blocker.' + issue.code) }}
														<dl
															v-if="issue.required || issue.actual || issue.path?.length"
															class="install-plan-versions"
														>
															<div v-if="issue.required">
																<dt>
																	{{ t('marketplace.installFlow.requiredVersion') }}
																</dt>
																<dd>{{ issue.required }}</dd>
															</div>
															<div v-if="issue.actual">
																<dt>
																	{{ t('marketplace.installFlow.actualVersion') }}
																</dt>
																<dd>{{ issue.actual }}</dd>
															</div>
															<div v-if="issue.path?.length" class="install-plan-path">
																<dt>
																	{{ t('marketplace.installFlow.dependencyPath') }}
																</dt>
																<dd>{{ issue.path.join(' · ') }}</dd>
															</div>
														</dl>
													</template>
												</UiListItem>
											</UiList>
										</UiSection>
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
										<UiList v-else-if="resolutionRows.length" class="install-plan">
											<li
												v-for="step in resolutionRows"
												:key="step.package.name"
												class="install-plan-row"
											>
												<div class="install-plan-identity" data-ui-selection="text">
													<strong>{{ marketplacePackageName(step.package, locale) }}</strong>
													<small>
														<span :title="step.package.name">{{ step.package.name }}</span>
														<span v-if="step.repository" :title="step.repository.label">{{
															step.repository.label
														}}</span>
													</small>
												</div>
												<dl class="install-plan-versions" data-ui-selection="text">
													<div v-if="step.action === 'update' && step.previous">
														<dt>{{ t('marketplace.installFlow.currentVersion') }}</dt>
														<dd>{{ step.previous.version }}</dd>
													</div>
													<div>
														<dt>
															{{
																t(
																	step.action === 'update'
																		? 'marketplace.installFlow.targetVersion'
																		: 'marketplace.packageVersion',
																)
															}}
														</dt>
														<dd>{{ step.package.version }}</dd>
													</div>
												</dl>
												<UiBadge
													class="install-plan-action"
													:tone="step.action === 'update' ? 'primary' : 'neutral'"
												>
													{{ t('marketplace.planAction.' + step.action) }}
												</UiBadge>
											</li>
										</UiList>
										<MarketplaceDependencyResult
											v-if="plan.affected?.length"
											:dependents="plan.affected"
										/>
									</template>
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
				</div>
			</UiScrollArea>
		</template>
		<template #footer>
			<slot v-if="stage === 'details'" name="detailsFooter" />
			<template v-else>
				<UiButton ref="secondaryAction" @click="secondary">
					{{ secondaryLabel }}
				</UiButton>
				<MarketplaceOperationButton
					:class="{ 'install-retry': canRetry }"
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

	.native-packages {
		margin: 6px 0 0;
		padding: 0;
		list-style: none;
		overflow-wrap: anywhere;
		font-size: 13px;
	}

	.install-body {
		container-type: size;
		flex: 1 1 auto;
		min-block-size: 0;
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
		.install-retry {
			--ui-button-font-size: 13px;
			--ui-button-padding-inline: 6px;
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

	.install-plan-action {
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

	.install-plan-path {
		grid-column: 1 / -1;
	}

	.install-blocker :deep([data-ui-part='list-item-description']) {
		white-space: normal;
		overflow-wrap: anywhere;
	}

	.install-blocker .install-plan-versions {
		margin-block-start: 6px;
	}

	@container (max-width: 400px) {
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
		.install-plan-versions {
			grid-template-columns: minmax(0, 1fr);
		}

		.install-plan-versions > div:not(.install-plan-path) {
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
