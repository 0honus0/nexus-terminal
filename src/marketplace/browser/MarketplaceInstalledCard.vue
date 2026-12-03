<script setup lang="ts">
	import { AppWindow, CircleArrowUp, Package, Puzzle } from '@lucide/vue';
	import { computed, type Component } from 'vue';
	import { useI18n } from 'vue-i18n';
	import { UiButton } from '../../ui/browser/ui-components-api.js';
	import type { MarketplacePlugin } from '../marketplace-types.js';
	import MarketplaceStatusBadge from './MarketplaceStatusBadge.vue';
	import { marketplaceStatusTones, type MarketplaceInstalledStatus } from './marketplace-presentation.js';

	const props = defineProps<{
		name: string;
		description?: string;
		kind: MarketplacePlugin['kind'];
		status: MarketplaceInstalledStatus;
		icon?: Component;
		version: string;
		openable?: boolean;
		updateVersion?: string;
		updateDisabled?: boolean;
	}>();
	defineEmits<{ manage: []; open: []; update: [] }>();
	const { t } = useI18n({ useScope: 'global' });
	const icon = computed(
		() => props.icon ?? (props.kind === 'application' ? AppWindow : props.kind === 'extension' ? Puzzle : Package),
	);
</script>

<template>
	<li class="installed-card-item">
		<article
			class="installed-card"
			:data-tone="status === 'available' ? 'primary' : marketplaceStatusTones[status]"
			:data-status="status"
		>
			<div class="installed-card__art" aria-hidden="true">
				<component :is="icon" :stroke-width="1.35" />
			</div>
			<header class="installed-card__header" data-ui-selection="text">
				<h3 class="installed-card__name" :title="name">{{ name }}</h3>
				<div class="installed-card__release">
					<span class="installed-card__version" :title="version">v{{ version }}</span>
					<UiButton
						v-if="updateVersion"
						class="installed-card__update"
						appearance="ghost"
						tone="primary"
						density="compact"
						icon-only
						:disabled="updateDisabled"
						:aria-label="t('marketplace.updateNamed', { name, version: updateVersion })"
						:title="t('marketplace.updateVersion', { version: updateVersion })"
						@click="$emit('update')"
					>
						<CircleArrowUp :size="15" aria-hidden="true" />
					</UiButton>
				</div>
			</header>
			<div class="installed-card__body" data-ui-selection="text">
				<p v-if="description" class="installed-card__description" :title="description">{{ description }}</p>
				<MarketplaceStatusBadge
					v-if="status !== 'available' && status !== 'configuration'"
					class="installed-card__status"
					:status="status"
					plain
				/>
			</div>
			<footer class="installed-card__actions">
				<UiButton
					class="installed-card__action installed-card__manage"
					appearance="soft"
					density="compact"
					:aria-label="t('marketplace.manageBuiltin', { name })"
					@click="$emit('manage')"
				>
					{{ t('marketplace.manage') }}
				</UiButton>
				<UiButton
					v-if="openable"
					class="installed-card__action"
					appearance="soft"
					tone="primary"
					density="compact"
					:aria-label="
						t(
							status === 'configuration'
								? 'marketplace.configureNamedApplication'
								: 'marketplace.openNamedApplication',
							{ name },
						)
					"
					@click="$emit('open')"
				>
					{{ t(status === 'configuration' ? 'marketplace.configureApplication' : 'marketplace.open') }}
				</UiButton>
			</footer>
		</article>
	</li>
</template>

<style scoped>
	.installed-card-item {
		display: grid;
		min-width: 0;
		container-type: inline-size;
	}
	.installed-card {
		--_action-height: 32px;
		--_card-accent: var(--ui-primary);
		--_card-tint: 16%;
		--_art-opacity: 0.16;
		position: relative;
		isolation: isolate;
		display: grid;
		grid-template-columns: minmax(0, 1fr);
		grid-template-rows: auto minmax(54px, 1fr) var(--_action-height);
		min-inline-size: 0;
		min-block-size: calc(124px + var(--_action-height));
		row-gap: 6px;
		padding: 8px 11px;
		border: 1px solid var(--ui-border);
		border-radius: var(--marketplace-card-radius);
		background: linear-gradient(
			105deg,
			color-mix(in srgb, var(--_card-accent) 5%, var(--ui-surface)),
			color-mix(in srgb, var(--_card-accent) var(--_card-tint), var(--ui-surface))
		);
		color: var(--ui-text);
		overflow: clip;
	}
	.installed-card[data-tone='warning'] {
		--_card-accent: var(--ui-warning);
	}
	.installed-card[data-tone='neutral'] {
		--_card-accent: var(--ui-muted);
	}
	.installed-card[data-tone='danger'] {
		--_card-accent: var(--ui-danger);
	}
	.installed-card:is([data-tone='warning'], [data-tone='neutral']) {
		--_card-tint: 27%;
		--_art-opacity: 0.23;
	}
	.installed-card__art {
		position: absolute;
		inset: 0;
		z-index: -1;
		display: flex;
		align-items: center;
		justify-content: end;
		color: var(--_card-accent);
		mask-image: linear-gradient(to left, #000 22%, transparent 78%);
		opacity: var(--_art-opacity);
		pointer-events: none;
	}
	.installed-card__art > :deep(svg) {
		inline-size: clamp(124px, 52cqi, 168px);
		block-size: auto;
		filter: blur(1px);
		transform: translate(12%, -6%) rotate(-10deg);
	}
	.installed-card__header {
		display: grid;
		grid-template-columns: minmax(0, 1fr) fit-content(clamp(80px, 28cqi, 100px));
		align-items: start;
		column-gap: 6px;
	}
	.installed-card__body {
		display: flex;
		flex-direction: column;
		align-self: center;
		min-inline-size: 0;
		gap: 3px;
	}
	.installed-card__name,
	.installed-card__description {
		display: -webkit-box;
		margin: 0;
		overflow: hidden;
		overflow-wrap: anywhere;
		-webkit-box-orient: vertical;
		-webkit-line-clamp: 2;
	}
	.installed-card__name {
		font-size: clamp(15px, 7cqi, 16px);
		font-weight: 670;
		line-height: 20px;
	}
	.installed-card__description {
		color: color-mix(in srgb, var(--ui-text) 22%, var(--ui-muted));
		font-size: 13px;
		font-weight: 430;
		line-height: 17px;
	}
	.installed-card .installed-card__status {
		color: var(--_card-accent);
		white-space: nowrap;
	}
	.installed-card__release {
		justify-self: end;
		display: flex;
		align-items: center;
		gap: 2px;
		min-inline-size: 0;
		max-inline-size: 100%;
		block-size: 20px;
		padding-inline: 8px;
		border-radius: 999px;
		background: color-mix(in srgb, var(--ui-text) 7%, transparent);
	}
	.installed-card__release:has(.installed-card__update) {
		padding-inline: 6px 0;
	}
	.installed-card__version {
		min-inline-size: 0;
		overflow: hidden;
		color: var(--ui-text);
		font-size: 11px;
		font-weight: 670;
		font-variant-numeric: tabular-nums;
		line-height: 16px;
		white-space: nowrap;
		text-overflow: ellipsis;
	}
	.installed-card__update {
		--ui-button-height: 24px;
		--ui-button-radius: 999px;
		--ui-button-text: var(--ui-primary);
		--ui-button-shadow: none;
		--ui-button-disabled-background: transparent;
		--ui-button-disabled-border: transparent;
		--ui-button-disabled-backdrop-filter: none;
		flex: none;
	}
	.installed-card__actions {
		display: grid;
		grid-auto-flow: column;
		grid-auto-columns: minmax(0, 1fr);
		gap: 8px;
	}
	.installed-card__action {
		--_action-color: var(--ui-primary);
		--ui-button-height: var(--_action-height);
		--ui-button-radius: 10px;
		--ui-button-padding-inline: 8px;
		--ui-button-font-size: 12px;
		--ui-button-font-weight: 650;
		--ui-button-text: var(--_action-color);
		--ui-button-border: color-mix(in srgb, var(--_action-color) 30%, var(--ui-border));
		--ui-button-hover-border: color-mix(in srgb, var(--_action-color) 52%, var(--ui-border));
		--ui-button-background: color-mix(in srgb, var(--_action-color) 9%, var(--ui-surface));
		--ui-button-hover-background: color-mix(in srgb, var(--_action-color) 17%, var(--ui-surface));
		--ui-button-active-background: color-mix(in srgb, var(--_action-color) 24%, var(--ui-surface));
		--ui-button-background-image: none;
		--ui-button-shadow: none;
		--ui-button-backdrop-filter: none;
	}
	.installed-card__manage {
		--_action-color: var(--ui-muted);
	}
	@media (any-pointer: coarse) {
		.installed-card {
			--_action-height: 44px;
		}
		.installed-card__update {
			--ui-button-height: 28px;
		}
	}
</style>
