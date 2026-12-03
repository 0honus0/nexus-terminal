<script setup lang="ts">
	import prerelease from 'semver/functions/prerelease.js';
	import { computed, ref, watch } from 'vue';
	import { useI18n } from 'vue-i18n';
	import { UiButton, UiDialog, UiSelect } from '../../ui/browser/ui-components-api.js';
	import type { MarketplaceCatalogPlugin, MarketplaceRepository } from '../marketplace-catalog-types.js';
	import type { MarketplaceRepositorySource } from '../marketplace-install-types.js';
	import type { MarketplacePlugin } from '../marketplace-types.js';
	import MarketplaceInstallDialog from './MarketplaceInstallDialog.vue';
	import type { MarketplaceInstallDialogState } from './marketplace-install-dialog-types.js';
	import { isMarketplaceUpdate, marketplaceDescription, marketplaceLabel } from './marketplace-presentation.js';

	const props = defineProps<{
		plugin: MarketplaceCatalogPlugin | undefined;
		repositories: readonly MarketplaceRepository[];
		installed?: MarketplacePlugin;
		update?: MarketplaceRepositorySource;
		installing: boolean;
		installation?: MarketplaceInstallDialogState;
		dependencyName(pluginId: string): string | undefined;
	}>();
	const emit = defineEmits<{
		manage: [id: string];
		install: [source: MarketplaceRepositorySource];
		confirmUpgrade: [];
		retry: [];
		configure: [key: string];
		finish: [];
	}>();
	const open = defineModel<boolean>('open', { default: false });
	const detailsOpen = computed(() => open.value && !props.installation);
	const { t, locale } = useI18n({ useScope: 'global' });
	const selection = ref('');
	const release = ref<'stable' | 'prerelease'>('stable');
	const dependenciesOpen = ref(false);
	const sorted = computed(() => props.plugin?.versions ?? []);
	const releaseOptions = computed(() => [
		{ value: 'stable', label: t('marketplace.stableRelease') },
		{ value: 'prerelease', label: t('marketplace.developmentRelease') },
	]);
	const versions = computed(() =>
		sorted.value
			.filter((version) => (prerelease(version.package.version) ? 'prerelease' : 'stable') === release.value)
			.map((version) => ({
				version,
				value: JSON.stringify([version.repositoryId, version.package.version]),
				label: `${version.package.version} · ${props.repositories.find((repository) => repository.id === version.repositoryId)?.label ?? version.repositoryId}`,
			})),
	);
	watch(
		[() => props.plugin?.id, sorted, release, detailsOpen],
		([id, all, , isOpen], previous) => {
			if (!isOpen || id !== previous?.[0]) dependenciesOpen.value = false;
			if (id !== previous?.[0] || (isOpen && !previous?.[3])) {
				// 优先正式版本；只有开发版本的包仍可直接查看和安装。
				const update = props.update;
				if (update) {
					release.value = prerelease(update.version) ? 'prerelease' : 'stable';
					selection.value = JSON.stringify([update.repositoryId, update.version]);
				} else {
					release.value = all.some((item) => !prerelease(item.package.version)) ? 'stable' : 'prerelease';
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
	// 空分类保留包介绍及分类切换，不把另一分类的版本伪装成当前选项，也不允许安装。
	const displayPackage = computed(
		() => selected.value?.package ?? sorted.value[0]?.package ?? props.plugin?.versions[0]?.package,
	);
	const description = computed(
		() => displayPackage.value && marketplaceDescription(displayPackage.value, locale.value),
	);
	const pluginDependencies = computed(() =>
		Object.entries(selected.value?.package.nexus.dependsOn ?? {}).map(([id, range]) => ({
			id,
			range,
			name: props.dependencyName(id) ?? marketplaceLabel(id),
		})),
	);
	const sharedDependencies = computed(() => Object.entries(selected.value?.package.peerDependencies ?? {}));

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
		:preview-package="displayPackage"
		:preview-version="selected?.package.version"
		@confirm-upgrade="emit('confirmUpgrade')"
		@retry="emit('retry')"
		@configure="emit('configure', $event)"
		@finish="emit('finish')"
	>
		<template v-if="plugin && displayPackage" #details>
			<div class="catalog-detail">
				<div class="catalog-detail__version">
					<div v-if="installed" class="catalog-detail__installed">
						<span>{{ t('marketplace.installed') }}</span>
						<strong data-ui-selection="text">{{ installed.version }}</strong>
						<UiButton
							v-if="selectedUpdate"
							class="catalog-detail__manage"
							:aria-label="t('marketplace.manageInstalled')"
							@click="emit('manage', plugin.id)"
						>
							{{ t('marketplace.manage') }}
						</UiButton>
					</div>
					<div class="catalog-detail__field">
						<span aria-hidden="true">{{ t('marketplace.releaseChannel') }}</span>
						<UiSelect
							v-model="release"
							:options="releaseOptions"
							:disabled="installing"
							block
							:aria-label="t('marketplace.releaseChannel')"
							content-align="start"
						/>
					</div>
					<div class="catalog-detail__field">
						<span aria-hidden="true">{{ t('marketplace.versionSource') }}</span>
						<UiSelect
							v-model="selection"
							:options="versions"
							:disabled="installing"
							block
							:aria-label="t('marketplace.versionSource')"
							:placeholder="t('marketplace.noReleaseVersions')"
							:title="selectedOption?.label"
							content-align="start"
						/>
					</div>
				</div>
				<p v-if="description" class="catalog-detail__description" data-ui-selection="text">{{ description }}</p>
			</div>
		</template>
		<template v-if="plugin && displayPackage" #detailsFooter>
			<UiButton
				:disabled="!selected"
				:aria-label="t('marketplace.dependencyDetails')"
				@click="dependenciesOpen = true"
				>{{ t('marketplace.details') }}</UiButton
			>
			<UiButton
				v-if="installed && !selectedUpdate"
				tone="primary"
				:aria-label="t('marketplace.manageInstalled')"
				@click="emit('manage', plugin.id)"
			>
				{{ t('marketplace.manage') }}
			</UiButton>
			<UiButton
				v-if="!installed || selectedUpdate"
				tone="primary"
				appearance="solid"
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
				{{ t(selectedUpdate ? 'marketplace.confirmUpdate' : 'marketplace.confirmInstall') }}
			</UiButton>
		</template>
	</MarketplaceInstallDialog>
	<UiDialog
		v-if="detailsOpen"
		v-model:open="dependenciesOpen"
		:title="t('marketplace.dependencyDetails')"
		:close-label="t('closeApplication')"
	>
		<template v-if="plugin && selected">
			<section class="catalog-dependencies__section">
				<h3>{{ t('marketplace.pluginDependencies') }}</h3>
				<dl v-if="pluginDependencies.length" class="catalog-dependencies__list">
					<div v-for="{ id, range, name } in pluginDependencies" :key="id">
						<dt class="catalog-dependencies__plugin" data-ui-selection="text">
							<strong :title="name">{{ name }}</strong>
							<span :title="id">{{ id }}</span>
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
			<section v-if="sharedDependencies.length" class="catalog-dependencies__section">
				<h3>{{ t('marketplace.sharedDependencies') }}</h3>
				<dl class="catalog-dependencies__list">
					<div v-for="[id, range] in sharedDependencies" :key="id">
						<dt data-ui-selection="text">{{ id }}</dt>
						<dd data-ui-selection="text">
							<code>{{ range }}</code>
						</dd>
					</div>
				</dl>
			</section>
		</template>
	</UiDialog>
</template>

<style scoped>
	.catalog-detail {
		display: grid;
		gap: 12px;
		min-width: 0;
	}
	.catalog-detail__description {
		margin: 0;
		padding: 12px 14px;
		border-inline-start: 2px solid color-mix(in srgb, var(--ui-primary) 48%, var(--ui-border));
		border-radius: 10px;
		background: color-mix(in srgb, var(--ui-primary) 6%, var(--ui-surface));
		font-size: 14px;
		line-height: 1.7;
		color: var(--ui-text);
		overflow-wrap: anywhere;
	}
	.catalog-detail__version {
		display: grid;
		padding: 0 14px;
		border: 1px solid var(--ui-border);
		border-radius: 12px;
		background: color-mix(in srgb, var(--ui-text) 2%, var(--ui-surface));
		font-size: 12px;
	}
	.catalog-detail__installed {
		display: flex;
		align-items: center;
		gap: 8px;
		padding-block: 10px;
		border-bottom: 1px solid var(--ui-border);
		color: var(--ui-muted);
	}
	.catalog-detail__installed strong {
		min-width: 0;
		color: var(--ui-text);
		font-weight: 600;
		font-variant-numeric: tabular-nums;
		overflow-wrap: anywhere;
	}
	.catalog-detail__manage {
		--ui-button-height: 30px;
		margin-inline-start: auto;
	}
	.catalog-detail__field {
		display: grid;
		grid-template-columns: 3.5rem minmax(0, 1fr);
		align-items: center;
		gap: 10px;
		min-width: 0;
		padding-block: 10px;
		font-weight: 550;
	}
	.catalog-detail__field + .catalog-detail__field {
		border-block-start: 1px solid var(--ui-border);
	}
	.catalog-dependencies__section + .catalog-dependencies__section {
		margin-top: 24px;
	}
	h3 {
		font-size: 12px;
		font-weight: 600;
		margin: 0 0 12px;
	}
	.catalog-dependencies__list {
		margin: 0;
	}
	.catalog-dependencies__list > div {
		display: flex;
		align-items: center;
		gap: 12px;
		padding: 8px 0;
		font-size: 12px;
		line-height: 1.6;
	}
	.catalog-dependencies__list dt {
		flex: 1;
		min-width: 0;
		overflow-wrap: anywhere;
	}
	.catalog-dependencies__list dd {
		min-width: 0;
		max-width: 45%;
		color: var(--ui-muted);
		margin: 0;
		text-align: end;
		overflow-wrap: anywhere;
	}
	.catalog-dependencies__plugin {
		display: flex;
		align-items: center;
		gap: 8px;
	}
	.catalog-dependencies__plugin > * {
		min-inline-size: 0;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	.catalog-dependencies__plugin > span {
		padding-inline-start: 8px;
		border-inline-start: 1px solid var(--ui-border);
		color: var(--ui-muted);
	}
	.catalog-dependencies__empty {
		color: var(--ui-muted);
		font-size: 12px;
		margin: 0;
	}
</style>
