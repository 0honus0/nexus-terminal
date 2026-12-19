<script setup lang="ts">
	import { AppWindow, Boxes, Check, Layers, Puzzle } from '@lucide/vue';
	import prerelease from 'semver/functions/prerelease.js';
	import { computed, ref, watch } from 'vue';
	import { useI18n } from 'vue-i18n';
	import { resolvePluginIconAppearance } from '../../plugin/runtime/plugin-browser-api.js';
	import { UiButton, UiDialog, UiSelect } from '../../ui/ui-components-api.js';
	import type { MarketplaceCatalogPlugin, MarketplaceRepository } from './marketplace-catalog-types.js';
	import type { MarketplaceRepositorySource } from './marketplace-install-types.js';
	import type { MarketplacePlugin } from './marketplace-types.js';
	import MarketplaceInstallDialog from './MarketplaceInstallDialog.vue';
	import type { MarketplaceInstallDialogState } from './marketplace-install-dialog-types.js';
	import {
		defaultMarketplaceRelease,
		isMarketplaceUpdate,
		marketplaceLabel,
		marketplacePackageName,
		marketplacePluginAccent,
	} from './marketplace-presentation.js';

	const props = defineProps<{
		plugin: MarketplaceCatalogPlugin | undefined;
		catalog?: readonly MarketplaceCatalogPlugin[];
		repositories: readonly MarketplaceRepository[];
		installed?: MarketplacePlugin;
		installedIds?: ReadonlySet<string>;
		update?: MarketplaceRepositorySource;
		installing: boolean;
		installation?: MarketplaceInstallDialogState;
		backLabel?: string;
		dependencyName(pluginId: string): string | undefined;
	}>();
	const emit = defineEmits<{
		closeAutoFocus: [event: Event];
		manage: [id: string];
		install: [source: MarketplaceRepositorySource];
		confirmInstall: [];
		selectOptional: [pluginId: string, checked: boolean];
		retry: [];
		clearOptional: [];
		configure: [key: string];
		openApplication: [key: string];
		backToDetails: [];
		finish: [];
	}>();
	const open = defineModel<boolean>('open', { default: false });
	const detailsOpen = computed(() => open.value && !props.installation);
	const { t, locale } = useI18n({ useScope: 'global' });
	const selection = ref('');
	const release = ref<'stable' | 'prerelease'>('stable');
	const dependenciesOpen = ref(false);
	const sorted = computed(() => props.plugin?.versions ?? []);
	const hasStable = computed(() => sorted.value.some((v) => !prerelease(v.package.version)));
	const hasPrerelease = computed(() => sorted.value.some((v) => !!prerelease(v.package.version)));
	const versions = computed(() =>
		sorted.value
			.filter((version) => (prerelease(version.package.version) ? 'prerelease' : 'stable') === release.value)
			.map((version) => ({
				version,
				value: JSON.stringify([version.repositoryId, version.package.version]),
				label: `v${version.package.version} · ${props.repositories.find((repository) => repository.id === version.repositoryId)?.label ?? version.repositoryId}`,
			})),
	);
	watch(
		[() => props.plugin?.id, sorted, release, detailsOpen],
		([id, all, , isOpen], previous) => {
			if (!isOpen || id !== previous?.[0]) dependenciesOpen.value = false;
			if (id !== previous?.[0] || (isOpen && !previous?.[3])) {
				const update = props.update;
				if (update) {
					release.value = prerelease(update.version) ? 'prerelease' : 'stable';
					selection.value = JSON.stringify([update.repositoryId, update.version]);
				} else {
					const preferred = defaultMarketplaceRelease(all);
					release.value = preferred && prerelease(preferred.package.version) ? 'prerelease' : 'stable';
					selection.value = versions.value[0]?.value ?? '';
				}
			}
			if (!versions.value.some((option) => option.value === selection.value))
				selection.value = versions.value[0]?.value ?? '';
		},
		{ immediate: true },
	);
	const selectedOption = computed(() => versions.value.find((option) => option.value === selection.value));
	const selected = computed(() => selectedOption.value?.version);
	const selectedUpdate = computed(() =>
		props.installed && selected.value && isMarketplaceUpdate(props.installed, selected.value)
			? selected.value
			: undefined,
	);
	const displayPackage = computed(() => selected.value?.package ?? defaultMarketplaceRelease(sorted.value)?.package);
	const selectedRepoLabel = computed(() => {
		const repoId = props.installation?.target.repositoryId ?? selected.value?.repositoryId;
		return repoId ? props.repositories.find((item) => item.id === repoId)?.label : undefined;
	});
	const detailAccent = computed(() => {
		const pack = displayPackage.value;
		const appearance = resolvePluginIconAppearance(pack?.nexus.icon);
		return marketplacePluginAccent(pack?.nexus.icon, pack?.nexus.kind, appearance?.color);
	});
	const catalogById = computed(() => new Map((props.catalog ?? []).map((item) => [item.id, item])));
	const pluginDependencies = computed(() =>
		Object.entries(selected.value?.package.nexus.dependsOn ?? {}).map(([id, range]) => {
			const depPack = defaultMarketplaceRelease(catalogById.value.get(id)?.versions ?? [])?.package;
			const appearance = resolvePluginIconAppearance(depPack?.nexus.icon);
			return {
				id,
				range,
				name: props.dependencyName(id) ?? marketplaceLabel(id),
				icon: appearance?.component ?? (depPack?.nexus.kind === 'application' ? AppWindow : Puzzle),
				accent: marketplacePluginAccent(depPack?.nexus.icon, depPack?.nexus.kind, appearance?.color),
				installed: !!props.installedIds?.has(id),
			};
		}),
	);
	const sharedDependencies = computed(() => Object.entries(selected.value?.package.peerDependencies ?? {}));
	const hostRange = computed(() => selected.value?.package.peerDependencies?.['nexus-terminal']);

	function install() {
		if (!props.plugin || !selected.value || props.installing || (props.installed && !selectedUpdate.value)) return;
		emit('install', {
			kind: 'repository',
			repositoryId: selected.value.repositoryId,
			pluginId: props.plugin.id,
			version: selected.value.package.version,
		});
	}
</script>

<template>
	<MarketplaceInstallDialog
		v-model:open="open"
		:installation="installation"
		:repository-label="selectedRepoLabel"
		:back-label="backLabel"
		:dependency-name="dependencyName"
		:preview-package="displayPackage"
		:preview-version="selected?.package.version"
		@close-auto-focus="emit('closeAutoFocus', $event)"
		@confirm-install="emit('confirmInstall')"
		@select-optional="(id, checked) => emit('selectOptional', id, checked)"
		@retry="emit('retry')"
		@clear-optional="emit('clearOptional')"
		@configure="emit('configure', $event)"
		@open-application="emit('openApplication', $event)"
		@back-to-details="emit('backToDetails')"
		@finish="emit('finish')"
	>
		<template v-if="plugin && displayPackage" #heroActions>
			<UiButton
				v-if="installed && selectedUpdate"
				class="detail-hero-secondary"
				density="large"
				appearance="soft"
				:aria-label="t('marketplace.manageInstalled')"
				@click="emit('manage', plugin.id)"
			>
				{{ t('marketplace.manage') }}
			</UiButton>
			<UiButton
				v-if="installed && !selectedUpdate"
				tone="primary"
				appearance="raised"
				density="large"
				:aria-label="t('marketplace.manageInstalled')"
				@click="emit('manage', plugin.id)"
			>
				{{ t('marketplace.manage') }}
			</UiButton>
			<UiButton
				v-if="!installed || selectedUpdate"
				class="detail-install-btn"
				tone="primary"
				appearance="raised"
				density="large"
				:loading="installing"
				:disabled="!selected"
				loading-animation="spinner"
				:aria-label="
					selectedUpdate
						? t('marketplace.updateVersion', { version: selectedUpdate.package.version })
						: undefined
				"
				@click="install"
			>
				{{
					selectedUpdate
						? t('marketplace.updateVersion', { version: selectedUpdate.package.version })
						: t('marketplace.installNow')
				}}
			</UiButton>
		</template>

		<template v-if="plugin && displayPackage" #details>
			<div class="detail-grid" :style="{ '--detail-accent': detailAccent }">
				<!-- 发行版本卡片 -->
				<section class="detail-card">
					<div class="detail-card__head">
						<div class="detail-card__title">
							<span class="detail-card__icon" aria-hidden="true">
								<Layers :size="16" :stroke-width="2" />
							</span>
							<h3>{{ t('marketplace.releaseSection') }}</h3>
						</div>
						<div class="version-seg" role="group" :aria-label="t('marketplace.releaseChannel')">
							<button
								type="button"
								class="version-seg__btn"
								:aria-pressed="release === 'stable'"
								:disabled="installing || !hasStable"
								@click="release = 'stable'"
							>
								{{ t('marketplace.stableRelease') }}
							</button>
							<button
								type="button"
								class="version-seg__btn"
								:aria-pressed="release === 'prerelease'"
								:disabled="installing || !hasPrerelease"
								@click="release = 'prerelease'"
							>
								{{ t('marketplace.developmentRelease') }}
							</button>
						</div>
					</div>

					<div class="detail-card__body detail-release-body">
						<div class="detail-release-label">
							<span>{{ t('marketplace.versionPickerLabel') }}</span>
							<span v-if="installed" class="detail-installed-pill">
								{{ t('marketplace.installed') }} · v{{ installed.version }}
							</span>
						</div>

						<div class="detail-select-wrap" :class="{ 'is-busy': installing }">
							<UiSelect
								v-model="selection"
								class="detail-version-select"
								appearance="filled"
								block
								:options="versions"
								:disabled="installing || !versions.length"
								:aria-label="t('marketplace.versionSource')"
								:placeholder="t('marketplace.noReleaseVersions')"
								:title="selectedOption?.label"
								content-align="start"
							/>
						</div>

						<dl class="detail-specs">
							<div v-if="selectedRepoLabel" class="detail-spec">
								<dt>{{ t('marketplace.sourceRepository') }}</dt>
								<dd>{{ selectedRepoLabel }}</dd>
							</div>
							<div v-if="hostRange" class="detail-spec">
								<dt>{{ t('marketplace.hostCompatibility') }}</dt>
								<dd>
									<code>{{ hostRange }}</code>
								</dd>
							</div>
							<div class="detail-spec">
								<dt>{{ t('marketplace.pluginType') }}</dt>
								<dd>{{ t('marketplace.kind.' + displayPackage.nexus.kind) }}</dd>
							</div>
						</dl>
					</div>
				</section>

				<!-- 依赖与环境卡片 -->
				<section class="detail-card">
					<div class="detail-card__head">
						<div class="detail-card__title">
							<span class="detail-card__icon" aria-hidden="true">
								<Boxes :size="16" :stroke-width="2" />
							</span>
							<h3>{{ t('marketplace.dependenciesSection') }}</h3>
						</div>
						<button
							v-if="selected"
							type="button"
							class="detail-deps-more"
							:aria-label="t('marketplace.viewDependencies')"
							@click="dependenciesOpen = true"
						>
							{{ t('marketplace.viewDependencies') }}
						</button>
					</div>

					<div class="detail-card__body">
						<ul v-if="pluginDependencies.length" class="detail-dep-list">
							<li
								v-for="dep in pluginDependencies"
								:key="dep.id"
								class="detail-dep-item"
								:style="{ '--dep-accent': dep.accent }"
							>
								<span class="detail-dep-item__icon" aria-hidden="true">
									<component :is="dep.icon" :size="16" :stroke-width="1.9" />
								</span>
								<div class="detail-dep-item__info" data-ui-selection="text">
									<strong>{{ dep.name }}</strong>
									<span>{{ dep.id }}</span>
								</div>
								<div class="detail-dep-item__meta">
									<code>{{ dep.range }}</code>
									<span class="detail-dep-item__state" :class="{ 'is-installed': dep.installed }">
										{{
											t(
												dep.installed
													? 'marketplace.dependencyInstalled'
													: 'marketplace.dependencyAutoInstall',
											)
										}}
									</span>
								</div>
							</li>
						</ul>
						<div v-else class="detail-dep-standalone">
							<span class="detail-dep-standalone__badge" aria-hidden="true">
								<Check :size="15" :stroke-width="2.4" />
							</span>
							<div>
								<strong>{{ t('marketplace.standalonePlugin') }}</strong>
								<p>{{ t('marketplace.noPluginDependencies') }}</p>
							</div>
						</div>
					</div>
				</section>
			</div>
		</template>
	</MarketplaceInstallDialog>

	<UiDialog
		v-if="detailsOpen"
		v-model:open="dependenciesOpen"
		class="catalog-dependencies-dialog"
		:title="t('marketplace.dependencyDetails')"
		:close-label="t('closeApplication')"
	>
		<div v-if="plugin && selected" class="catalog-dependencies">
			<div
				class="catalog-dependencies__target"
				:style="{ '--detail-accent': detailAccent }"
				data-ui-selection="text"
			>
				<h3>{{ marketplacePackageName(selected.package, locale) }}</h3>
				<span class="catalog-dependencies__identifier">{{ plugin.id }}</span>
				<code>v{{ selected.package.version }}</code>
			</div>
			<section>
				<h4>{{ t('marketplace.pluginDependencies') }}</h4>
				<dl v-if="pluginDependencies.length" class="catalog-dependencies__list">
					<div v-for="{ id, range, name } in pluginDependencies" :key="id" class="catalog-dependencies__row">
						<dt class="catalog-dependencies__plugin" data-ui-selection="text">
							<strong>{{ name }}</strong>
							<span v-if="name !== id" class="catalog-dependencies__identifier">{{ id }}</span>
						</dt>
						<dd data-ui-selection="text">
							<code>{{ range }}</code>
						</dd>
					</div>
				</dl>
				<p v-else class="catalog-dependencies__empty">
					{{ t('marketplace.noPluginDependencies') }}
				</p>
			</section>
			<section v-if="sharedDependencies.length">
				<h4>{{ t('marketplace.sharedDependencies') }}</h4>
				<dl class="catalog-dependencies__list">
					<div v-for="[id, range] in sharedDependencies" :key="id" class="catalog-dependencies__row">
						<dt data-ui-selection="text">{{ id }}</dt>
						<dd data-ui-selection="text">
							<code>{{ range }}</code>
						</dd>
					</div>
				</dl>
			</section>
		</div>
		<template #footer="{ close }">
			<UiButton @click="close">{{ t('marketplace.close') }}</UiButton>
		</template>
	</UiDialog>
</template>

<style scoped>
	.detail-install-btn {
		min-inline-size: 136px;
	}
	.detail-install-btn :deep([data-ui-part='button-content']) {
		position: relative;
	}
	.detail-install-btn :deep([data-ui-part='button-leading']) {
		position: absolute;
		inset-inline-start: auto;
		inset-inline-end: calc(100% + 8px);
	}
	.detail-hero-secondary {
		--ui-button-background: light-dark(rgba(255, 255, 255, 0.78), rgba(255, 255, 255, 0.08));
		--ui-button-border: color-mix(in srgb, var(--ui-border) 62%, transparent);
	}

	/* 详情双卡信息区 */
	.detail-grid {
		--detail-accent: var(--ui-primary);
		display: grid;
		grid-template-columns: minmax(0, 1.05fr) minmax(0, 1fr);
		gap: 18px;
		align-items: start;
	}
	.detail-card {
		display: flex;
		flex-direction: column;
		border-radius: var(--ui-tile-radius, 22px);
		background: linear-gradient(
			155deg,
			light-dark(
				color-mix(in srgb, var(--detail-accent) 4%, #ffffff),
				color-mix(in srgb, var(--detail-accent) 8%, #1d1a2c)
			),
			light-dark(
				color-mix(in srgb, var(--detail-accent) 9%, #ffffff),
				color-mix(in srgb, var(--detail-accent) 13%, #221e33)
			)
		);
		box-shadow:
			var(
				--ui-tile-shadow,
				0 10px 26px -10px light-dark(rgba(48, 36, 84, 0.14), rgba(0, 0, 0, 0.44)),
				0 2px 6px -1px light-dark(rgba(48, 36, 84, 0.06), rgba(0, 0, 0, 0.24))
			),
			inset 0 1px 0 var(--ui-tile-rim, rgba(255, 255, 255, 0.88)),
			inset 0 0 0 1px color-mix(in srgb, var(--detail-accent) 20%, transparent);
		overflow: hidden;
	}
	.detail-card__head {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 10px 12px;
		padding: 16px 20px 14px;
		border-bottom: 1px solid color-mix(in srgb, var(--ui-border) 44%, transparent);
	}
	.detail-card__title {
		display: flex;
		align-items: center;
		gap: 9px;
		min-inline-size: 0;
	}
	.detail-card__icon {
		display: grid;
		place-items: center;
		inline-size: 30px;
		block-size: 30px;
		border-radius: 9px;
		background: color-mix(in srgb, var(--detail-accent) 12%, var(--ui-background));
		color: light-dark(color-mix(in srgb, var(--detail-accent) 84%, #1e1832), var(--detail-accent));
		flex: none;
	}
	.detail-card__title h3 {
		margin: 0;
		font-size: 14.5px;
		font-weight: 660;
		color: var(--ui-text);
	}
	.detail-card__body {
		padding: 16px 20px 20px;
		flex: 1;
	}

	/* 发行渠道切换 & 全宽版本选择器 */
	.version-seg {
		display: inline-flex;
		align-items: center;
		gap: 2px;
		padding: 3px;
		border-radius: 10px;
		background: color-mix(in srgb, var(--ui-text) 5%, var(--ui-background));
		flex: none;
	}
	.version-seg__btn {
		height: 26px;
		padding: 0 11px;
		border: 0;
		border-radius: 7px;
		background: transparent;
		color: var(--ui-muted);
		font: inherit;
		font-size: 12px;
		font-weight: 560;
		white-space: nowrap;
		cursor: pointer;
		transition:
			background-color 140ms ease,
			color 140ms ease,
			box-shadow 140ms ease;
	}
	.version-seg__btn[aria-pressed='true'] {
		background: light-dark(#ffffff, var(--ui-surface));
		color: var(--ui-text);
		font-weight: 650;
		box-shadow: 0 1px 3px light-dark(rgba(24, 18, 48, 0.1), rgba(0, 0, 0, 0.42));
	}
	.version-seg__btn:disabled {
		opacity: 0.4;
		cursor: not-allowed;
	}
	.detail-release-body {
		display: flex;
		flex-direction: column;
		gap: 12px;
	}
	.detail-release-label {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 8px;
		font-size: 12px;
		font-weight: 560;
		color: var(--ui-muted);
	}
	.detail-installed-pill {
		padding: 2px 8px;
		border-radius: 999px;
		background: color-mix(in srgb, var(--ui-success) 13%, transparent);
		color: var(--ui-success);
		font-size: 11px;
		font-weight: 630;
		font-variant-numeric: tabular-nums;
	}
	.detail-select-wrap.is-busy {
		opacity: 0.56;
		pointer-events: none;
	}
	.detail-select-wrap :deep(.detail-version-select) {
		--ui-select-height: 42px;
		--ui-select-radius: 13px;
		--ui-select-font-size: 13.5px;
		--ui-control-padding-inline: 14px;
		font-weight: 600;
		font-variant-numeric: tabular-nums;
	}
	.detail-specs {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(92px, 1fr));
		gap: 8px;
		margin: 4px 0 0;
		padding-top: 2px;
	}
	.detail-spec {
		padding: 10px 12px;
		border-radius: 13px;
		background: var(--ui-tile-chip-bg, light-dark(rgba(255, 255, 255, 0.58), rgba(255, 255, 255, 0.07)));
		box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--detail-accent) 14%, transparent);
	}
	.detail-spec dt {
		font-size: 11px;
		font-weight: 540;
		color: var(--ui-muted);
	}
	.detail-spec dd {
		margin: 3px 0 0;
		font-size: 13px;
		font-weight: 640;
		color: var(--ui-text);
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	.detail-spec code {
		font:
			600 12.5px/1.3 var(--ui-font-numeral),
			monospace;
	}

	/* 依赖展示卡片 */
	.detail-deps-more {
		padding: 4px 10px;
		border: 0;
		border-radius: 999px;
		background: color-mix(in srgb, var(--ui-primary) 10%, transparent);
		color: var(--ui-primary);
		font: inherit;
		font-size: 12px;
		font-weight: 600;
		cursor: pointer;
		transition: background-color 140ms ease;
	}
	.detail-deps-more:hover {
		background: color-mix(in srgb, var(--ui-primary) 18%, transparent);
	}
	.detail-dep-list {
		margin: 0;
		padding: 0;
		list-style: none;
		display: grid;
		gap: 8px;
	}
	.detail-dep-item {
		--dep-accent: var(--ui-primary);
		display: grid;
		grid-template-columns: auto minmax(0, 1fr) auto;
		align-items: center;
		gap: 10px;
		padding: 9px 12px;
		border-radius: 14px;
		background: var(--ui-tile-chip-bg, light-dark(rgba(255, 255, 255, 0.58), rgba(255, 255, 255, 0.06)));
		box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--dep-accent) 14%, transparent);
	}
	.detail-dep-item__icon {
		display: grid;
		place-items: center;
		inline-size: 32px;
		block-size: 32px;
		border-radius: 9px;
		background: color-mix(in srgb, var(--dep-accent) 14%, var(--ui-tile-icon-bg, rgba(255, 255, 255, 0.54)));
		color: light-dark(
			color-mix(in srgb, var(--dep-accent) 68%, #1e1830),
			color-mix(in srgb, var(--dep-accent) 82%, #ffffff)
		);
		box-shadow:
			inset 0 1px 0 var(--ui-tile-rim, rgba(255, 255, 255, 0.8)),
			inset 0 0 0 1px color-mix(in srgb, var(--dep-accent) 26%, transparent);
		flex: none;
	}
	.detail-dep-item__info {
		min-inline-size: 0;
		display: grid;
		gap: 1px;
	}
	.detail-dep-item__info strong {
		font-size: 13.5px;
		font-weight: 640;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	.detail-dep-item__info span {
		font-size: 11.5px;
		color: var(--ui-muted);
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	.detail-dep-item__meta {
		display: inline-flex;
		align-items: center;
		justify-content: flex-end;
		gap: 8px;
		flex: none;
	}
	.detail-dep-item__meta code {
		font-family: var(--ui-font-numeral);
		font-size: 12px;
		font-weight: 560;
		line-height: 1;
		font-variant-numeric: tabular-nums;
		color: var(--ui-muted);
		white-space: nowrap;
		text-align: end;
	}
	.detail-dep-item__state {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		gap: 5px;
		min-inline-size: 64px;
		block-size: 23px;
		padding: 0 9px;
		border-radius: 7px;
		background: color-mix(in srgb, var(--ui-primary) 10%, transparent);
		color: var(--ui-primary);
		font-size: 11px;
		font-weight: 600;
		line-height: 1;
		white-space: nowrap;
	}
	.detail-dep-item__state.is-installed {
		background: color-mix(in srgb, var(--ui-success) 12%, transparent);
		color: var(--ui-success);
	}
	.detail-dep-item__state.is-installed::before {
		content: '';
		inline-size: 5px;
		block-size: 5px;
		border-radius: 50%;
		background: currentColor;
		flex: none;
	}
	.detail-dep-standalone {
		display: flex;
		align-items: center;
		gap: 12px;
		padding: 14px;
		border-radius: 14px;
		background: color-mix(in srgb, var(--ui-success) 7%, light-dark(#ffffff, var(--ui-surface)));
	}
	.detail-dep-standalone__badge {
		display: grid;
		place-items: center;
		inline-size: 32px;
		block-size: 32px;
		border-radius: 999px;
		background: color-mix(in srgb, var(--ui-success) 15%, transparent);
		color: var(--ui-success);
		flex: none;
	}
	.detail-dep-standalone strong {
		display: block;
		font-size: 13.5px;
		font-weight: 640;
	}
	.detail-dep-standalone p {
		margin: 2px 0 0;
		font-size: 12px;
		color: var(--ui-muted);
	}

	@container (max-width: 740px) {
		.detail-grid {
			grid-template-columns: 1fr;
			gap: 14px;
		}
		.detail-card {
			border-radius: 18px;
		}
		.detail-card__head {
			padding: 14px 16px 12px;
		}
		.detail-card__body {
			padding: 14px 16px 16px;
		}
	}

	/* 依赖详情弹窗 */
	:global(.catalog-dependencies-dialog) {
		--ui-dialog-width: 520px;
		--ui-dialog-padding: clamp(14px, 4vw, 22px);
		--ui-dialog-action-height: 36px;
	}
	.catalog-dependencies {
		display: grid;
		gap: 16px;
		container-type: inline-size;
		line-height: 1.45;
	}
	.catalog-dependencies__target,
	.catalog-dependencies__row {
		display: grid;
		grid-template-columns: minmax(0, 1fr) fit-content(44%);
		align-items: center;
		gap: 2px 10px;
		overflow-wrap: anywhere;
	}
	.catalog-dependencies__target {
		--detail-accent: var(--ui-primary);
		padding: 13px 14px;
		border: 1px solid color-mix(in srgb, var(--detail-accent) 24%, var(--ui-border));
		border-radius: 13px;
		background: linear-gradient(
			135deg,
			color-mix(in srgb, var(--detail-accent) 10%, light-dark(#ffffff, var(--ui-surface))),
			color-mix(in srgb, var(--detail-accent) 3%, light-dark(#ffffff, var(--ui-surface)))
		);
	}
	.catalog-dependencies__target h3 {
		margin: 0;
		font-size: 15px;
		font-weight: 660;
	}
	.catalog-dependencies__target code {
		grid-area: 1 / 2 / span 2;
		justify-self: end;
		color: var(--detail-accent);
	}
	.catalog-dependencies h4 {
		margin: 0 0 7px;
		font-size: 13px;
		font-weight: 650;
		color: var(--ui-muted);
	}
	.catalog-dependencies__list {
		margin: 0;
		overflow: hidden;
		border: 1px solid var(--ui-border);
		border-radius: 12px;
		background: light-dark(
			color-mix(in srgb, #ffffff 80%, var(--ui-surface)),
			color-mix(in srgb, var(--ui-surface) 96%, #000)
		);
	}
	.catalog-dependencies__row {
		min-height: 40px;
		padding: 8px 12px;
		font-size: 13px;
	}
	.catalog-dependencies__row + .catalog-dependencies__row {
		border-block-start: 1px solid color-mix(in srgb, var(--ui-border) 80%, transparent);
	}
	.catalog-dependencies__row dd {
		display: grid;
		justify-items: end;
		min-width: 0;
		margin: 0;
	}
	.catalog-dependencies__plugin strong,
	.catalog-dependencies__identifier {
		display: block;
	}
	.catalog-dependencies__identifier {
		color: var(--ui-muted);
		font-size: 12px;
	}
	.catalog-dependencies code {
		padding: 3px 8px;
		border: 1px solid color-mix(in srgb, var(--ui-border) 84%, transparent);
		border-radius: 7px;
		background: color-mix(in srgb, var(--ui-text) 4%, var(--ui-surface));
		font:
			11.5px/1.4 ui-monospace,
			monospace;
	}
	.catalog-dependencies__empty {
		color: var(--ui-muted);
		font-size: 12px;
		margin: 0;
	}
</style>
