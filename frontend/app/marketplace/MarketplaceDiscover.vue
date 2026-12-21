<script setup lang="ts">
	import { computed, ref } from 'vue';
	import { AppWindow, Boxes, ChevronDown, PackageOpen, Puzzle } from '@lucide/vue';
	import { useI18n } from 'vue-i18n';
	import { resolvePluginIconAppearance } from '../../plugin/runtime/plugin-browser-api.js';
	import {
		UiButton,
		UiEmptyState,
		UiLoadingTiles,
		vSelectableAction,
	} from '../../ui/components/ui-components-api.js';
	import type { MarketplaceCatalogPlugin, MarketplaceRepository } from './marketplace-catalog-types.js';
	import type { InstalledPlugin } from '../../plugin/registry/registry-types.js';
	import {
		defaultMarketplaceRelease,
		marketplaceDescription,
		marketplacePackageName,
		marketplacePluginAccent,
	} from './marketplace-presentation.js';

	type DiscoverKind = 'application' | 'extension';

	const props = defineProps<{
		plugins?: readonly MarketplaceCatalogPlugin[];
		installed?: readonly InstalledPlugin[];
		repositories?: readonly MarketplaceRepository[];
		query: string;
		refreshing: boolean;
	}>();
	const emit = defineEmits<{
		inspect: [pluginId: string, trigger: HTMLButtonElement];
		clearSearch: [];
	}>();
	const { t, locale } = useI18n({ useScope: 'global' });
	const loadingIcons = [AppWindow, PackageOpen, Boxes, Puzzle];
	const installedIds = computed(() => new Set(props.installed?.map(({ pluginId }) => pluginId)));
	const searchQuery = computed(() => props.query.trim().toLowerCase());
	const collapsed = ref<Partial<Record<DiscoverKind, boolean>>>({});

	function isCollapsed(kind: DiscoverKind): boolean {
		return !searchQuery.value && !!collapsed.value[kind];
	}

	function toggleGroup(kind: DiscoverKind): void {
		collapsed.value[kind] = !isCollapsed(kind);
	}

	const groups = computed(() =>
		(['application', 'extension'] as const)
			.map((kind) => ({
				kind,
				plugins: (props.plugins ?? []).flatMap((plugin) => {
					const release = defaultMarketplaceRelease(plugin.versions);
					const pack = release?.package;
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
					if (!search.includes(searchQuery.value)) return [];
					const appearance = resolvePluginIconAppearance(pack.nexus.icon);
					return [
						{
							plugin,
							name,
							description: marketplaceDescription(pack, locale.value),
							icon: appearance?.component,
							accent: marketplacePluginAccent(pack.nexus.icon, kind, appearance?.color),
						},
					];
				}),
			}))
			.filter(({ plugins }) => plugins.length > 0),
	);
</script>

<template>
	<div class="market-discover">
		<div v-if="refreshing && (plugins === undefined || installed === undefined)" class="catalog-placeholder">
			<UiLoadingTiles class="catalog-loading" :icons="loadingIcons" :label="t('marketplace.loadingCatalog')" />
		</div>
		<UiEmptyState
			v-else-if="plugins === undefined || installed === undefined"
			class="catalog-empty"
			:icon="Puzzle"
			:title="t('marketplace.catalogUnavailable')"
		/>
		<UiEmptyState
			v-else-if="!groups.length"
			class="catalog-empty"
			:icon="Puzzle"
			:title="t(searchQuery ? 'marketplace.noMatchingPlugins' : 'marketplace.tile.emptyCatalog')"
		>
			<UiButton v-if="searchQuery" @click="emit('clearSearch')">{{ t('marketplace.clearSearch') }}</UiButton>
		</UiEmptyState>
		<template v-else>
			<section v-for="group in groups" :key="group.kind" class="catalog-section" :data-kind="group.kind">
				<h2 class="catalog-heading">
					<button
						type="button"
						class="catalog-heading__toggle"
						:aria-expanded="!isCollapsed(group.kind)"
						@click="toggleGroup(group.kind)"
					>
						<span class="catalog-heading__label">
							{{ t(group.kind === 'application' ? 'applications' : 'marketplace.extensions') }}
						</span>
						<span class="catalog-heading__meta" aria-hidden="true">
							<span class="catalog-heading__count">{{ group.plugins.length }}</span>
							<ChevronDown class="catalog-heading__chevron" :size="15" :stroke-width="2" />
						</span>
					</button>
				</h2>

				<div v-if="!isCollapsed(group.kind)" class="catalog-list" :class="`catalog-list--${group.kind}`">
					<button
						v-selectable-action
						v-for="{ plugin, name, description, icon, accent } in group.plugins"
						:key="plugin.id"
						type="button"
						class="catalog-card"
						:class="group.kind === 'application' ? 'catalog-card--poster' : 'catalog-card--extension'"
						:style="{ '--catalog-accent': accent }"
						:aria-label="t('marketplace.viewPlugin', { name })"
						@click="emit('inspect', plugin.id, $event.currentTarget as HTMLButtonElement)"
					>
						<span class="catalog-card__watermark" aria-hidden="true">
							<component
								:is="icon ?? (group.kind === 'application' ? AppWindow : Puzzle)"
								:size="64"
								:stroke-width="1.25"
							/>
						</span>
						<span class="catalog-card__head">
							<span class="catalog-card__art" aria-hidden="true">
								<component
									:is="icon ?? (group.kind === 'application' ? AppWindow : Puzzle)"
									:size="17"
									:stroke-width="1.8"
								/>
							</span>
							<span class="catalog-card__name" :title="name" data-ui-selection="text">{{ name }}</span>
						</span>
						<span
							v-if="description"
							class="catalog-card__description"
							:title="description"
							data-ui-selection="text"
						>
							{{ description }}
						</span>
					</button>
				</div>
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
		min-height: 180px;
		display: grid;
		place-items: center;
	}
	.catalog-empty {
		flex: 1;
		padding-block: 24px 62px;
	}
	.catalog-loading {
		--ui-loading-tile-size: 40px;
		--ui-loading-tile-gap: 9px;
		--ui-loading-tile-radius: 13px;
		--ui-loading-icon-size: 20px;
	}
	.catalog-section + .catalog-section {
		margin-top: 4px;
	}
	.catalog-heading {
		margin: 0;
		line-height: 1;
	}
	/* 整条可点击的分组标题栏：左标题、右数量与展开箭头 */
	.catalog-heading__toggle {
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
		transition: background-color var(--ui-motion-duration, 140ms) ease;
	}
	.catalog-heading__toggle:hover {
		background: color-mix(in srgb, var(--ui-text) 4.5%, transparent);
	}
	.catalog-heading__toggle:focus-visible {
		outline: 2px solid color-mix(in srgb, var(--ui-primary) 55%, transparent);
		outline-offset: -2px;
	}
	.catalog-heading__label {
		font-size: 14px;
		font-weight: 700;
		letter-spacing: -0.015em;
		line-height: 1.3;
	}
	.catalog-heading__meta {
		display: inline-flex;
		align-items: center;
		gap: 5px;
		color: var(--ui-muted);
		flex: none;
	}
	.catalog-heading__count {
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
	.catalog-heading__chevron {
		transition: transform calc(180ms * var(--ui-motion-scale, 1)) cubic-bezier(0.22, 1, 0.36, 1);
	}
	.catalog-heading__toggle[aria-expanded='false'] .catalog-heading__chevron {
		transform: rotate(-90deg);
	}

	/* 紧凑精致柔彩马卡龙网格：左边图标 + 右边名称 + 下面介绍 */
	.catalog-list {
		display: grid;
		grid-template-columns: 1fr;
		gap: 9px;
		margin: 8px 0 14px;
	}
	.catalog-card {
		--catalog-accent: var(--ui-primary);
		--_ink: light-dark(
			color-mix(in srgb, var(--catalog-accent) 44%, #1f192d),
			color-mix(in srgb, var(--catalog-accent) 16%, #f4f1fb)
		);
		--_muted: light-dark(
			color-mix(in srgb, var(--catalog-accent) 32%, #554c68),
			color-mix(in srgb, var(--catalog-accent) 26%, #beb6d2)
		);
		--_art: light-dark(
			color-mix(in srgb, var(--catalog-accent) 78%, #ffffff),
			color-mix(in srgb, var(--catalog-accent) 76%, #ffffff)
		);
		--_edge: light-dark(
			color-mix(in srgb, var(--catalog-accent) 28%, transparent),
			color-mix(in srgb, var(--catalog-accent) 26%, transparent)
		);
		position: relative;
		isolation: isolate;
		display: flex;
		flex-direction: column;
		justify-content: flex-start;
		gap: 8px;
		min-inline-size: 0;
		padding: 12px 14px 13px;
		font: inherit;
		text-align: start;
		border: 0;
		border-radius: 16px;
		overflow: hidden;
		background: linear-gradient(
			150deg,
			light-dark(
				color-mix(in srgb, var(--catalog-accent) 11%, #ffffff),
				color-mix(in srgb, var(--catalog-accent) 22%, #1d1a2c)
			),
			light-dark(
				color-mix(in srgb, var(--catalog-accent) 20%, #ffffff),
				color-mix(in srgb, var(--catalog-accent) 32%, #252038)
			)
		);
		color: var(--_ink);
		box-shadow:
			0 6px 18px -10px light-dark(rgba(48, 36, 84, 0.14), rgba(0, 0, 0, 0.44)),
			0 1px 4px -1px light-dark(rgba(48, 36, 84, 0.06), rgba(0, 0, 0, 0.24)),
			inset 0 1px 0 var(--ui-tile-rim, rgba(255, 255, 255, 0.84)),
			inset 0 0 0 1px var(--_edge);
		cursor: pointer;
		transition:
			transform calc(190ms * var(--ui-motion-scale, 1)) cubic-bezier(0.22, 1, 0.36, 1),
			box-shadow calc(190ms * var(--ui-motion-scale, 1)) ease;
	}
	/* 桌面同源左上柔光高光晕 */
	.catalog-card::before {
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
	.catalog-card--extension {
		background: linear-gradient(
			150deg,
			light-dark(
				color-mix(in srgb, var(--catalog-accent) 8%, #ffffff),
				color-mix(in srgb, var(--catalog-accent) 18%, #1d1a2c)
			),
			light-dark(
				color-mix(in srgb, var(--catalog-accent) 15%, #ffffff),
				color-mix(in srgb, var(--catalog-accent) 26%, #241f35)
			)
		);
	}
	.catalog-card:hover {
		transform: translateY(-2px);
		box-shadow:
			0 12px 24px -10px light-dark(rgba(48, 36, 84, 0.2), rgba(0, 0, 0, 0.54)),
			0 2px 6px -1px light-dark(rgba(48, 36, 84, 0.08), rgba(0, 0, 0, 0.3)),
			inset 0 1px 0 var(--ui-tile-rim, rgba(255, 255, 255, 0.92)),
			inset 0 0 0 1px color-mix(in srgb, var(--catalog-accent) 44%, transparent);
	}
	.catalog-card:active {
		transform: translateY(0);
	}
	.catalog-card:focus-visible {
		outline: 2px solid color-mix(in srgb, var(--ui-primary) 58%, transparent);
		outline-offset: 2px;
	}

	/* 右侧柔和旋转水印 */
	.catalog-card__watermark {
		position: absolute;
		inset-block-start: 50%;
		inset-inline-end: 6px;
		z-index: 0;
		display: grid;
		place-items: center;
		color: var(--_art);
		opacity: 0.13;
		transform: translateY(-50%) rotate(-9deg);
		pointer-events: none;
		transition:
			transform calc(240ms * var(--ui-motion-scale, 1)) cubic-bezier(0.22, 1, 0.36, 1),
			opacity calc(180ms * var(--ui-motion-scale, 1)) ease;
	}
	.catalog-card:hover .catalog-card__watermark {
		transform: translateY(-50%) rotate(-5deg) scale(1.06);
		opacity: 0.19;
	}

	/* 顶部：左边图标 + 右边名称 */
	.catalog-card__head {
		position: relative;
		z-index: 1;
		display: flex;
		align-items: center;
		gap: 9px;
		min-inline-size: 0;
	}
	.catalog-card__art {
		display: grid;
		place-items: center;
		inline-size: 32px;
		block-size: 32px;
		border-radius: 10px;
		flex: none;
		background: color-mix(in srgb, var(--catalog-accent) 12%, var(--ui-tile-icon-bg, rgba(255, 255, 255, 0.52)));
		box-shadow:
			inset 0 1px 0 var(--ui-tile-rim, rgba(255, 255, 255, 0.84)),
			inset 0 0 0 1px color-mix(in srgb, var(--_edge) 90%, transparent);
		color: var(--_ink);
		transition: transform calc(190ms * var(--ui-motion-scale, 1)) cubic-bezier(0.22, 1, 0.36, 1);
	}
	.catalog-card:hover .catalog-card__art {
		transform: scale(1.05);
	}
	.catalog-card__name {
		min-inline-size: 0;
		flex: 1;
		font-size: 14px;
		font-weight: 670;
		line-height: 1.28;
		letter-spacing: -0.012em;
		color: var(--_ink);
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	/* 下方：紧凑两行介绍 */
	.catalog-card__description {
		position: relative;
		z-index: 1;
		display: -webkit-box;
		-webkit-line-clamp: 2;
		-webkit-box-orient: vertical;
		overflow: hidden;
		font-size: 12px;
		font-weight: 430;
		line-height: 1.46;
		color: var(--_muted);
	}

	/* 桌面 / 宽屏：自然紧凑自适应网格（窗口 3 列、宽屏 4–5 列，单卡始终小巧精致） */
	@container (min-width: 540px) {
		.catalog-list {
			grid-template-columns: repeat(auto-fill, minmax(236px, 1fr));
			gap: 11px 12px;
			margin: 10px 0 18px;
		}
		.catalog-card {
			padding: 13px 15px 14px;
			border-radius: 17px;
			gap: 8px;
		}
		.catalog-card__art {
			inline-size: 34px;
			block-size: 34px;
			border-radius: 10px;
		}
		.catalog-card__name {
			font-size: 14.5px;
		}
	}

	@container (min-width: 1160px) {
		.catalog-list {
			grid-template-columns: repeat(auto-fill, minmax(248px, 1fr));
			gap: 12px 13px;
		}
	}

	/* 手机窄屏：小巧紧凑卡片 */
	@container (max-width: 539px) {
		.catalog-heading__label {
			font-size: 13.5px;
		}
		.catalog-card {
			padding: 11px 13px 12px;
			gap: 6px;
			border-radius: 15px;
		}
		.catalog-card__watermark {
			inset-inline-end: 4px;
			transform: translateY(-50%) rotate(-9deg) scale(0.82);
		}
		.catalog-card:hover .catalog-card__watermark {
			transform: translateY(-50%) rotate(-5deg) scale(0.86);
		}
	}
</style>
