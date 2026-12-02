<script setup lang="ts">
	import { CircleAlert } from '@lucide/vue';
	import { useId, type Component } from 'vue';
	import { useI18n } from 'vue-i18n';
	import { UiDialog } from '../../ui/browser/ui-components-api.js';
	import MarketplaceOperationDetails from './MarketplaceOperationDetails.vue';

	defineProps<{
		title: string;
		name: string;
		pluginId: string;
		version?: string;
		icon?: Component;
		notice: string;
		noticeHint?: string;
		tone: 'warning' | 'danger';
		compact?: boolean;
		closeDisabled?: boolean;
	}>();
	const open = defineModel<boolean>('open', { required: true });
	const { t } = useI18n({ useScope: 'global' });
	const noticeId = useId();
</script>

<template>
	<UiDialog
		v-model:open="open"
		class="marketplace-action-dialog"
		:class="compact ? 'marketplace-action-dialog--compact' : 'marketplace-operation-dialog'"
		:title="title"
		:close-label="t('closeApplication')"
		:close-disabled="closeDisabled"
		:aria-describedby="noticeId"
		:draggable="!compact"
		:resizable="!compact"
		:transition-preset="compact ? undefined : 'fade'"
		:size="compact ? 'sm' : 'md'"
	>
		<MarketplaceOperationDetails :name="name" :plugin-id="pluginId" :version="version" :icon="icon">
			<div class="marketplace-action-notice" :data-tone="tone">
				<CircleAlert :size="16" aria-hidden="true" />
				<p :id="noticeId">
					{{ notice }}<span v-if="noticeHint">{{ ' ' }}{{ noticeHint }}</span>
				</p>
			</div>
			<slot />
		</MarketplaceOperationDetails>
		<template #footer><slot name="footer" /></template>
	</UiDialog>
</template>

<style scoped>
	:global(.marketplace-action-dialog--compact) {
		--ui-dialog-width: 420px;
		--ui-dialog-radius: 14px;
		--ui-dialog-padding: 18px;
		--ui-dialog-action-height: 36px;
		--ui-dialog-footer-gap: 8px;
	}

	:global(.marketplace-action-dialog--compact .ui-dialog__header) {
		align-items: center;
		padding-block: 12px;
	}

	:global(.marketplace-action-dialog--compact .ui-dialog__body) {
		padding-block-end: 16px;
	}

	:global(.marketplace-action-dialog .ui-dialog__footer) {
		--ui-button-padding-inline: 6px;
	}
	:global(.marketplace-action-dialog--compact .ui-dialog__footer) {
		padding-block: 12px;
		border-block-start: 1px solid var(--ui-border);
		background: color-mix(in srgb, var(--ui-text) 2%, var(--ui-surface));
	}

	:global(.marketplace-action-dialog--compact .ui-dialog__footer > [data-ui='button']) {
		--ui-button-radius: 6px;
	}

	.marketplace-action-notice {
		--_notice-tone: var(--ui-warning);
		display: grid;
		grid-template-columns: auto minmax(0, 1fr);
		min-block-size: 52px;
		align-items: center;
		gap: 10px;
		padding: 10px 12px;
		border: 1px solid color-mix(in srgb, var(--_notice-tone) 28%, var(--ui-border));
		border-radius: 10px;
		background: color-mix(in srgb, var(--_notice-tone) 7%, var(--ui-surface));
	}

	.marketplace-action-notice[data-tone='danger'] {
		--_notice-tone: var(--ui-danger);
	}

	.marketplace-action-notice svg {
		color: var(--_notice-tone);
	}

	.marketplace-action-notice p {
		margin: 0;
		color: var(--ui-text);
		font-size: 13px;
		font-weight: 560;
		line-height: 1.45;
		overflow-wrap: anywhere;
	}
	.marketplace-action-notice p span {
		display: inline-block;
	}
</style>
