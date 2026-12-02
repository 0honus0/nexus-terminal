<script setup lang="ts">
	import { AppWindow, Package, Puzzle } from '@lucide/vue';
	import { computed, type Component } from 'vue';
	import { useI18n } from 'vue-i18n';
	import { UiBadge, UiButton, UiCard } from '../../ui/browser/ui-components-api.js';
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
		<UiCard
			class="installed-card"
			:title="name"
			:description="description"
			:action-label="t('marketplace.manageBuiltin', { name })"
			:data-status="status"
			:data-rail-tone="status === 'available' ? undefined : marketplaceStatusTones[status]"
			@select="$emit('manage')"
		>
			<template #icon>
				<component :is="icon" :size="20" aria-hidden="true" />
				<MarketplaceStatusBadge v-if="status !== 'available'" :status="status" plain />
			</template>
			<template #title-end>
				<UiBadge class="installed-card__version" :title="version">v{{ version }}</UiBadge>
			</template>
			<template #footer>
				<div class="installed-card__actions">
					<UiButton
						v-if="updateVersion"
						appearance="ghost"
						density="compact"
						:disabled="updateDisabled"
						:aria-label="t('marketplace.updateNamed', { name, version: updateVersion })"
						:title="t('marketplace.updateVersion', { version: updateVersion })"
						@click="$emit('update')"
					>
						{{ t('marketplace.confirmUpdate') }}
					</UiButton>
					<UiButton
						v-if="openable"
						appearance="soft"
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
					<UiButton
						v-else
						appearance="soft"
						density="compact"
						:aria-description="name"
						@click="$emit('manage')"
					>
						{{ t('marketplace.manage') }}
					</UiButton>
				</div>
			</template>
		</UiCard>
	</li>
</template>

<style scoped>
	.installed-card-item {
		display: grid;
		min-width: 0;
	}
	.installed-card {
		--_icon-width: 50px;
		--_rail-color: var(--_card-accent);
		--_action-width: 66px;
		--_action-height: 28px;
		--_action-padding: 4px;
		--_inset: 10px;
		--_column-gap: 8px;
		--_content-start: calc(var(--_icon-width) + var(--_column-gap));
		--_inner-radius: calc(var(--marketplace-card-radius) - 1px);
		--ui-card-radius: var(--marketplace-card-radius);
		--ui-card-padding: 10px var(--_inset) 8px var(--_content-start);
		--ui-card-footer-padding: 0 var(--_inset) 8px 0;
		grid-template-rows: 1fr;
		min-block-size: 82px;
	}
	.installed-card[data-rail-tone='warning'] {
		--_rail-color: var(--ui-warning);
	}
	.installed-card[data-rail-tone='neutral'] {
		--_rail-color: var(--ui-muted);
	}
	.installed-card[data-rail-tone='danger'] {
		--_rail-color: var(--ui-danger);
	}
	.installed-card:has(.installed-card__actions > :nth-child(2)) {
		--_action-width: 60px;
		--_action-padding: 1px;
		--ui-card-padding: 10px var(--_inset) 0 var(--_content-start);
		--ui-card-footer-padding: 5px var(--_inset) 8px 0;
		grid-template-rows: 1fr auto;
	}
	.installed-card:has(.installed-card__actions > :nth-child(2)) :deep(.ui-card__body) {
		grid-template-rows: 20px 1fr;
	}
	.installed-card:has(.installed-card__actions > :nth-child(2)) :deep(.ui-card__description) {
		grid-column: 1 / -1;
		align-self: start;
	}
	.installed-card:has(.installed-card__actions > :nth-child(2)) :deep(.ui-card__footer) {
		grid-row: 2;
	}
	.installed-card :deep(.ui-card__main) {
		grid-row: 1;
		align-items: stretch;
	}
	.installed-card :deep(.ui-card__icon) {
		position: absolute;
		inset-block: 0;
		inset-inline-start: 0;
		display: flex;
		flex-direction: column;
		align-self: stretch;
		align-items: center;
		justify-content: center;
		gap: 6px;
		width: var(--_icon-width);
		height: auto;
		padding: 4px 2px;
		border-radius: 0;
		border-start-start-radius: var(--_inner-radius);
		border-end-start-radius: var(--_inner-radius);
		background: color-mix(in srgb, var(--_rail-color) 10%, transparent);
		color: var(--_rail-color);
	}
	.installed-card :deep(.ui-card__icon > svg) {
		flex: none;
	}
	.installed-card :deep(.ui-card__body) {
		display: grid;
		grid-template-columns: minmax(0, 1fr) var(--_action-width);
		grid-template-rows: 20px minmax(var(--_action-height), 1fr);
		gap: 5px var(--_column-gap);
		width: 100%;
	}
	.installed-card :deep(.ui-card__title-line) {
		grid-column: 1 / -1;
		gap: var(--_column-gap);
	}
	.installed-card :deep(.ui-card__title-line strong) {
		flex: 1;
		font-size: 13px;
		font-weight: 650;
	}
	.installed-card :deep(.ui-card__title-end) {
		inline-size: var(--_action-width);
		min-width: 0;
	}
	.installed-card :deep(.ui-card__description) {
		display: -webkit-box;
		grid-column: 1;
		align-self: center;
		line-height: 1.4;
		overflow-wrap: anywhere;
		text-wrap: balance;
		white-space: normal;
		-webkit-box-orient: vertical;
		-webkit-line-clamp: 3;
	}
	.installed-card :deep(.ui-card__footer) {
		grid-row: 1;
		align-self: end;
		justify-self: end;
	}
	.installed-card__version {
		display: block;
		inline-size: 100%;
		min-width: 0;
		overflow: hidden;
		padding-block: 0;
		font-variant-numeric: tabular-nums;
		line-height: 20px;
		text-align: center;
		text-overflow: ellipsis;
	}
	.installed-card__actions {
		display: grid;
		grid-auto-flow: column;
		grid-auto-columns: var(--_action-width);
		align-items: center;
		gap: 4px;
	}
	.installed-card__actions :deep(.ui-button) {
		--ui-button-radius: 5px;
		--ui-button-padding-inline: var(--_action-padding);
		--ui-button-height: var(--_action-height);
		--ui-button-font-size: 11px;
	}
	@container (max-width: 560px) {
		.installed-card {
			--_action-height: 36px;
			min-block-size: 90px;
		}
	}
</style>
