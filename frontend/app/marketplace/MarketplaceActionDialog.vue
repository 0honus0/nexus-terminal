<script setup lang="ts">
	import MarketplaceNotice from './MarketplaceNotice.vue';
	import { useId, type Component } from 'vue';
	import { useI18n } from 'vue-i18n';
	import { UiDialog } from '../../ui/components/ui-components-api.js';
	import MarketplaceOperationDetails from './MarketplaceOperationDetails.vue';

	defineProps<{
		title: string;
		name: string;
		pluginId: string;
		version?: string;
		icon?: Component;
		color?: string;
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
		<MarketplaceOperationDetails :name="name" :plugin-id="pluginId" :version="version" :icon="icon" :color="color">
			<MarketplaceNotice :id="noticeId" :tone="tone" :notice="notice" :hint="noticeHint" />
			<slot />
		</MarketplaceOperationDetails>
		<template #footer><slot name="footer" /></template>
	</UiDialog>
</template>

<style scoped>
	:global(.marketplace-action-dialog--compact) {
		--ui-dialog-width: 420px;
		--ui-dialog-radius: 16px;
		--ui-dialog-padding: 18px;
		--ui-dialog-action-height: 36px;
		--ui-dialog-footer-gap: 8px;
	}

	:global(.marketplace-action-dialog--compact [data-ui-part='dialog-body']) {
		padding-block-end: 16px;
	}

	:global(.marketplace-action-dialog [data-ui-part='dialog-footer']) {
		--ui-button-padding-inline: 6px;
	}
	:global(.marketplace-action-dialog--compact [data-ui-part='dialog-footer']) {
		padding-block: 12px;
	}

	:global(.marketplace-action-dialog--compact [data-ui-part='dialog-footer'] > [data-ui='button']) {
		--ui-button-radius: 9px;
	}
</style>
