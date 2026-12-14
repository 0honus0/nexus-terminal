<script setup lang="ts">
	import { AppWindow, CircleArrowUp, Package, Puzzle } from '@lucide/vue';
	import { computed, useTemplateRef, type Component } from 'vue';
	import { useI18n } from 'vue-i18n';
	import { UiButton } from '../../ui/ui-components-api.js';
	import type { MarketplaceDependencyBlock, MarketplacePlugin } from './marketplace-types.js';
	import MarketplaceStatusBadge from './MarketplaceStatusBadge.vue';
	import { marketplaceStatusTones, type MarketplaceInstalledStatus } from './marketplace-presentation.js';

	const props = defineProps<{
		name: string;
		pluginId?: string;
		description?: string;
		kind: MarketplacePlugin['kind'];
		status: MarketplaceInstalledStatus;
		icon?: Component;
		version: string;
		openable?: boolean;
		recovery?: { kind: MarketplaceDependencyBlock['reason'] | 'multiple'; pending: boolean };
		updateVersion?: string;
		updateDisabled?: boolean;
	}>();
	defineEmits<{ manage: []; open: []; recover: []; update: [trigger: HTMLButtonElement] }>();
	const manage = useTemplateRef<InstanceType<typeof UiButton>>('manage');
	defineExpose({
		get pluginId() {
			return props.pluginId;
		},

		focusManage: () => manage.value?.focus(),
	});
	const { t } = useI18n({ useScope: 'global' });
	const icon = computed(
		() => props.icon ?? (props.kind === 'application' ? AppWindow : props.kind === 'extension' ? Puzzle : Package),
	);
	const actionMessages = computed(() => {
		if (props.recovery)
			return {
				label: 'marketplace.dependency.card.' + props.recovery.kind,
				named: 'marketplace.dependency.cardNamed.' + props.recovery.kind,
			};
		if (props.status === 'configuration')
			return { label: 'marketplace.configureApplication', named: 'marketplace.configureNamedApplication' };
		return { label: 'marketplace.open', named: 'marketplace.openNamedApplication' };
	});
</script>

<template>
	<li class="installed-card-item" :data-marketplace-plugin="pluginId">
		<article class="installed-card" :data-tone="marketplaceStatusTones[status]" :data-status="status">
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
						@click="$emit('update', $event.currentTarget as HTMLButtonElement)"
					>
						<CircleArrowUp :size="15" aria-hidden="true" />
					</UiButton>
				</div>
			</header>
			<div class="installed-card__body" data-ui-selection="text">
				<p v-if="description" class="installed-card__description" :title="description">
					{{ description }}
				</p>
				<MarketplaceStatusBadge
					v-if="
						status !== 'available' && status !== 'disabled' && marketplaceStatusTones[status] !== 'warning'
					"
					class="installed-card__status"
					:status="status"
					plain
				/>
			</div>
			<footer class="installed-card__actions">
				<UiButton
					ref="manage"
					class="installed-card__action installed-card__manage"
					appearance="soft"
					density="compact"
					:aria-label="t('marketplace.manageBuiltin', { name })"
					@click="$emit('manage')"
				>
					{{ t('marketplace.manage') }}
				</UiButton>
				<UiButton
					v-if="openable || recovery"
					class="installed-card__action"
					appearance="soft"
					density="compact"
					:loading="recovery?.pending"
					loading-focusable
					:aria-label="t(actionMessages.named, { name })"
					@click="recovery ? $emit('recover') : $emit('open')"
				>
					{{ t(actionMessages.label) }}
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
		--_card-accent: light-dark(#626772, #b3b8c1);
		--_card-surface: light-dark(#fafafb, #292a2e);
		--_card-border: light-dark(#d8dae0, #44464d);
		--_card-title: light-dark(#25262b, #eceef1);
		--_card-summary: light-dark(#575a62, #b4b7c0);
		position: relative;
		isolation: isolate;
		display: grid;
		grid-template-columns: minmax(0, 1fr);
		grid-template-rows: auto minmax(54px, 1fr) var(--_action-height);
		min-inline-size: 0;
		min-block-size: calc(124px + var(--_action-height));
		row-gap: 6px;
		padding: 8px 11px;
		border: 1px solid var(--_card-border);
		border-radius: var(--marketplace-card-radius);
		background: var(--_card-surface);
		color: var(--_card-title);
		overflow: clip;
	}
	.installed-card[data-tone='success'] {
		--_card-accent: var(--ui-app-violet);
		--_card-surface: light-dark(#f5f0fa, #302a3a);
		--_card-border: light-dark(#ddcfea, #4d405e);
	}
	.installed-card[data-tone='warning'] {
		--_card-accent: var(--ui-warning);
		--_card-surface: light-dark(#faf5e6, #332d23);
		--_card-border: light-dark(#e6d8b7, #554832);
	}
	.installed-card[data-status='disabled'] {
		--_card-surface: light-dark(#e9e9e9, #232326);
		--_card-border: light-dark(#cdcdcf, #3f3f43);
		--_card-title: light-dark(#424245, #d0d0d4);
	}
	.installed-card[data-tone='danger'] .installed-card__status {
		color: var(--ui-danger);
	}
	.installed-card__art {
		overflow: clip;
		position: absolute;
		inset: 0;
		z-index: -1;
		display: flex;
		align-items: center;
		justify-content: end;
		color: var(--_card-accent);
		mask-image: linear-gradient(to left, #000, transparent min(108px, 46%));
		opacity: 0.1;
		pointer-events: none;
	}
	.installed-card__art > :deep(svg) {
		inline-size: clamp(56px, 28cqi, 78px);
		block-size: auto;
		transform: translate(8%, -6%) rotate(-10deg);
	}
	.installed-card__header {
		display: flex;
		flex-wrap: wrap;
		align-items: flex-start;
		gap: 4px 6px;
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
		flex: 1 1 4em;
		min-inline-size: 0;
		font-size: clamp(15px, 7cqi, 16px);
		font-weight: 670;
		line-height: 20px;
	}
	.installed-card__description {
		color: var(--_card-summary);
		font-size: 13px;
		font-weight: 430;
		line-height: 17px;
	}
	.installed-card .installed-card__status {
		color: var(--_card-accent);
		white-space: nowrap;
	}
	.installed-card__release {
		display: flex;
		flex: none;
		align-items: center;
		gap: 2px;
		max-inline-size: 100%;
		min-block-size: 20px;
		margin-inline-start: auto;
		padding: 2px 8px;
		border-radius: 10px;
		background: color-mix(in srgb, var(--_card-title) 7%, transparent);
	}
	.installed-card__release:has(.installed-card__update) {
		padding-block: 0;
		padding-inline: 6px 0;
	}
	.installed-card__version {
		min-inline-size: 0;
		font-size: 11px;
		font-weight: 670;
		font-variant-numeric: tabular-nums;
		line-height: 16px;
		overflow-wrap: anywhere;
		text-align: end;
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
		--ui-button-height: var(--_action-height);
		--ui-button-radius: 8px;
		--ui-button-padding-inline: 8px;
		--ui-button-font-size: 12px;
		--ui-button-font-weight: 650;
		--ui-button-text: var(--_card-title);
		--ui-button-border: var(--_card-border);
		--ui-button-hover-border: color-mix(in srgb, var(--_card-accent) 32%, var(--_card-border));
		--ui-button-background: color-mix(in srgb, var(--_card-title) 5%, transparent);
		--ui-button-hover-background: color-mix(in srgb, var(--_card-title) 9%, transparent);
		--ui-button-active-background: color-mix(in srgb, var(--_card-title) 13%, transparent);
		--ui-button-background-image: none;
		--ui-button-shadow: none;
		--ui-button-backdrop-filter: none;
	}
	.installed-card__manage {
		--ui-button-background: transparent;
		--ui-button-text: var(--_card-summary);
		--ui-button-font-weight: 600;
	}
	.installed-card[data-tone='warning'] .installed-card__action:not(.installed-card__manage) {
		--ui-button-text: var(--_card-accent);
	}
	@media (any-pointer: coarse) {
		.installed-card {
			--_action-height: 46px;
		}
		.installed-card__update {
			--ui-button-height: 28px;
		}
	}
</style>
