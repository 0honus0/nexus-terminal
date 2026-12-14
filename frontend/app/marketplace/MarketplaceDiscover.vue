<script setup lang="ts">
	import { computed } from 'vue';
	import { AppWindow, Puzzle, Boxes, PackageOpen } from '@lucide/vue';
	import { useI18n } from 'vue-i18n';
	import { resolvePluginIcon } from '../../plugin/runtime/plugin-browser-api.js';
	import { UiButton, UiEmptyState, UiLoadingTiles, vSelectableAction } from '../../ui/ui-components-api.js';
	import type { MarketplaceCatalogPlugin } from './marketplace-catalog-types.js';
	import type { MarketplacePlugin } from './marketplace-types.js';
	import {
		defaultMarketplaceRelease,
		marketplaceDescription,
		marketplacePackageName,
	} from './marketplace-presentation.js';
	const props = defineProps<{
		plugins?: readonly MarketplaceCatalogPlugin[];
		installed?: readonly MarketplacePlugin[];
		query: string;
		refreshing: boolean;
	}>();
	const emit = defineEmits<{
		inspect: [pluginId: string, trigger: HTMLButtonElement];
		clearSearch: [];
	}>();
	const { t, n, locale } = useI18n({ useScope: 'global' });
	const loadingIcons = [AppWindow, PackageOpen, Boxes, Puzzle];
	const installedIds = computed(() => new Set(props.installed?.map(({ pluginId }) => pluginId)));
	const searchQuery = computed(() => props.query.trim().toLowerCase());
	const groups = computed(() =>
		(['application', 'extension'] as const)
			.map((kind) => ({
				kind,
				plugins: (props.plugins ?? []).flatMap((plugin) => {
					const pack = defaultMarketplaceRelease(plugin.versions)?.package;
					if (pack?.nexus.kind !== kind || installedIds.value.has(plugin.id)) return [];

					const name = marketplacePackageName(pack, locale.value);
					const search = [
						plugin.id,
						name,
						pack.displayName,
						pack.description,
						...Object.values(pack.nexus.i18n ?? {}).flatMap(({ description, displayName }) => [
							description,
							displayName,
						]),
					]
						.join(' ')
						.toLowerCase();
					return search.includes(searchQuery.value)
						? [
								{
									plugin,
									name,
									description: marketplaceDescription(pack, locale.value),
									icon: resolvePluginIcon(pack.nexus.icon),
								},
							]
						: [];
				}),
			}))
			.filter(({ plugins }) => !searchQuery.value || plugins.length),
	);
</script>

<template>
	<div class="market-discover">
		<div v-if="!searchQuery" class="market-hero">
			<div>
				<h1>{{ t('marketplace.heading') }}</h1>
			</div>
			<div class="market-hero__art" aria-hidden="true">
				<AppWindow :size="40" :stroke-width="1.3" /><Puzzle :size="26" :stroke-width="1.4" />
			</div>
		</div>
		<div v-if="refreshing && (plugins === undefined || installed === undefined)" class="catalog-placeholder">
			<UiLoadingTiles class="catalog-loading" :icons="loadingIcons" :label="t('marketplace.loadingCatalog')" />
		</div>
		<UiEmptyState
			v-else-if="plugins === undefined || installed === undefined"
			:icon="Puzzle"
			:title="t('marketplace.catalogUnavailable')"
		/>
		<UiEmptyState v-else-if="!groups.length" :icon="Puzzle" :title="t('marketplace.noMatchingPlugins')">
			<UiButton v-if="searchQuery" @click="emit('clearSearch')">{{ t('marketplace.clearSearch') }}</UiButton>
		</UiEmptyState>
		<template v-else>
			<section v-for="group in groups" :key="group.kind" class="catalog-section" :data-kind="group.kind">
				<header class="catalog-heading">
					<h2>
						{{ t(group.kind === 'application' ? 'applications' : 'marketplace.extensions')
						}}<span class="ui-count">{{ n(group.plugins.length) }}</span>
					</h2>
				</header>
				<div v-if="group.plugins.length" class="catalog-grid">
					<button
						v-selectable-action
						v-for="{ plugin, name, description, icon } in group.plugins"
						:key="plugin.id"
						type="button"
						class="catalog-card"
						:aria-label="t('marketplace.viewPlugin', { name: name })"
						@click="emit('inspect', plugin.id, $event.currentTarget as HTMLButtonElement)"
					>
						<div class="catalog-card__head">
							<div class="catalog-card__identity">
								<h3 class="catalog-card__name" :title="name" data-ui-selection="text">{{ name }}</h3>
								<span class="catalog-card__package" :title="plugin.id" data-ui-selection="text">
									{{ plugin.id }}
								</span>
							</div>
							<span class="catalog-card__art" aria-hidden="true">
								<component
									:is="icon ?? (group.kind === 'application' ? AppWindow : Puzzle)"
									:stroke-width="1.35"
								/>
							</span>
						</div>
						<p
							v-if="description"
							class="catalog-card__description"
							:title="description"
							data-ui-selection="text"
						>
							{{ description }}
						</p>
					</button>
				</div>
				<UiEmptyState
					v-else
					:icon="group.kind === 'application' ? AppWindow : Puzzle"
					:title="
						t(
							group.kind === 'application'
								? 'marketplace.emptyApplications'
								: 'marketplace.emptyExtensions',
						)
					"
				/>
			</section>
		</template>
	</div>
</template>

<style scoped>
	.market-discover {
		display: flex;
		flex: 1;
		flex-direction: column;
	}
	.catalog-placeholder {
		flex: 1;
		min-height: 160px;
		display: grid;
		place-items: center;
	}
	.catalog-loading {
		--ui-loading-tile-size: 40px;
		--ui-loading-tile-gap: 9px;
		--ui-loading-tile-radius: var(--marketplace-card-radius);
		--ui-loading-icon-size: 20px;
	}
	.market-hero {
		--hero-inset: clamp(20px, 5cqi - 5px, 30px);
		position: relative;
		display: flex;
		align-items: center;
		min-block-size: clamp(78px, 34cqi - 92px, 146px);
		padding: 8px var(--hero-inset);
		padding-inline-end: calc(var(--hero-inset) + clamp(0px, 66cqi - 330px, 132px));
		margin-bottom: 28px;
		overflow: hidden;
		border: 1px solid color-mix(in srgb, var(--ui-primary) 10%, transparent);
		border-radius: var(--marketplace-card-radius);
		background: linear-gradient(115deg, light-dark(#e5ddec, #30273f), light-dark(#f3edf5, #272331));
	}
	h1 {
		font-size: clamp(21px, 3cqi, 29px);
		font-weight: 620;
		letter-spacing: -0.8px;
		margin: 0;
	}
	.market-hero__art {
		position: absolute;
		inset-inline-end: var(--hero-inset);
		top: 50%;
		display: flex;
		align-items: center;
		color: var(--ui-primary);
		opacity: 0.55;
		opacity: clamp(0, (100cqi - 600px) / 180px, 0.55);
		transform: translateY(-50%) rotate(-10deg);
	}
	.market-hero__art > :first-child {
		box-sizing: content-box;
		padding: 23px;
		border: 1px solid color-mix(in srgb, var(--ui-primary) 20%, transparent);
		border-radius: 24px;
		background: color-mix(in srgb, var(--ui-surface) 55%, transparent);
	}
	.market-hero__art > :last-child {
		margin: 40px 0 0 -15px;
		padding: 8px;
		box-sizing: content-box;
		border-radius: 15px;
		background: var(--ui-surface);
	}
	.catalog-section + .catalog-section {
		margin-top: 30px;
	}
	.catalog-heading {
		margin-bottom: 14px;
	}
	h2 {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 9px;
		margin: 0;
		font-size: 17px;
		font-weight: 600;
	}
	.catalog-grid {
		display: grid;
		grid-template-columns: repeat(auto-fill, minmax(min(100%, 220px), 1fr));
		gap: 14px;
	}
	.catalog-card {
		display: grid;
		grid-template-rows: auto 1fr;
		min-inline-size: 0;
		text-align: start;
		padding: 0;
		font: inherit;
		border: 1px solid var(--ui-border);
		border-radius: var(--marketplace-card-radius);
		background: color-mix(in srgb, var(--ui-surface) 72%, transparent);
		color: var(--ui-text);
		overflow: hidden;
		cursor: pointer;
		transition:
			border-color var(--ui-motion-duration),
			background var(--ui-motion-duration);
	}
	.catalog-card:hover {
		border-color: color-mix(in srgb, var(--ui-primary) 60%, var(--ui-border));
		background: var(--ui-surface);
	}
	.catalog-card__head {
		--catalog-accent: var(--ui-primary);
		container-type: inline-size;
		position: relative;
		isolation: isolate;
		display: flex;
		align-items: center;
		min-block-size: 100px;
		padding: 18px clamp(12px, 6%, 20px);
		overflow: hidden;
		border-bottom: 1px solid color-mix(in srgb, var(--ui-border) 65%, transparent);
		background: linear-gradient(
			130deg,
			color-mix(in srgb, var(--catalog-accent) 13%, var(--ui-surface)),
			color-mix(in srgb, var(--catalog-accent) 3%, var(--ui-surface))
		);
	}
	.catalog-card:nth-child(3n + 2) .catalog-card__head {
		--catalog-accent: var(--ui-success);
	}
	.catalog-card:nth-child(3n) .catalog-card__head {
		--catalog-accent: var(--ui-warning);
	}
	.catalog-card__art {
		position: absolute;
		inset-block-start: 50%;
		inset-inline-end: clamp(6px, 3.5cqi, 14px);
		z-index: -1;
		inline-size: clamp(48px, 29cqi, 72px);
		aspect-ratio: 1;
		color: var(--catalog-accent);
		mask-image: linear-gradient(to right, transparent, #000 38%);
		opacity: 0.3;
		pointer-events: none;
		transform: translateY(-50%) rotate(-9deg);
	}
	.catalog-card__art :deep(svg) {
		display: block;
		inline-size: 100%;
		block-size: 100%;
	}
	.catalog-card__identity {
		display: grid;
		gap: 6px;
		min-inline-size: 0;
		inline-size: 100%;
		padding-inline-end: clamp(28px, 17cqi, 48px);
	}
	.catalog-card__name,
	.catalog-card__description {
		display: -webkit-box;
		margin: 0;
		overflow: hidden;
		overflow-wrap: anywhere;
		-webkit-box-orient: vertical;
		-webkit-line-clamp: 2;
	}
	.catalog-card__name {
		min-inline-size: 0;
		font-size: clamp(22px, 10cqi, 24px);
		font-weight: 650;
		line-height: 1.25;
	}
	.catalog-card__package {
		min-inline-size: 0;
		overflow: hidden;
		color: var(--ui-muted);
		font-size: 11px;
		font-weight: 430;
		line-height: 1.35;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	.catalog-card__description {
		align-self: start;
		margin: 14px 20px 16px;
		color: color-mix(in srgb, var(--ui-text) 20%, var(--ui-muted));
		font-size: 14px;
		font-weight: 430;
		line-height: 1.55;
		-webkit-line-clamp: 3;
	}
	@container (max-width: 600px) {
		.market-hero__art {
			display: none;
		}
	}
	@container (max-width: 520px) {
		.catalog-card__head {
			min-block-size: 82px;
			padding: 12px 16px;
		}
		.catalog-card__description {
			margin-inline: 16px;
		}
		.catalog-grid {
			grid-template-columns: 1fr;
		}
	}
</style>
