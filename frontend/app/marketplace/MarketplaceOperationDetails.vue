<script setup lang="ts">
	import { Package } from '@lucide/vue';
	import { useTemplateRef, type Component } from 'vue';
	import { useI18n } from 'vue-i18n';
	import { UiBadge } from '../../ui/ui-components-api.js';

	defineProps<{
		name: string;
		pluginId: string;
		version?: string;
		icon?: Component;
	}>();
	const details = useTemplateRef<HTMLDivElement>('details');
	defineExpose({ focus: () => details.value?.focus() });
	const { t } = useI18n({ useScope: 'global' });
</script>

<template>
	<div ref="details" class="marketplace-operation-details">
		<div class="marketplace-operation-target">
			<span class="marketplace-operation-target__icon" aria-hidden="true">
				<component :is="icon ?? Package" :size="20" />
			</span>
			<h3
				:class="{ 'marketplace-operation-target__identifier': name === pluginId }"
				:title="name"
				data-ui-selection="text"
			>
				{{ name }}
			</h3>
			<UiBadge
				v-if="version"
				class="marketplace-operation-target__version"
				:title="t('marketplace.installedVersion', { version })"
				data-ui-selection="text"
				>v{{ version }}</UiBadge
			>
			<span
				v-if="name !== pluginId"
				class="marketplace-operation-target__package marketplace-operation-target__identifier"
				:title="pluginId"
				data-ui-selection="text"
			>
				{{ pluginId }}
			</span>
		</div>
		<slot />
	</div>
</template>

<style scoped>
	.marketplace-operation-details {
		container-type: inline-size;
		display: flex;
		flex-direction: column;
		gap: 14px;
		block-size: 100%;
	}
	.marketplace-operation-details > :deep(*) {
		flex: none;
	}
	.marketplace-operation-details > :deep(.marketplace-operation-impact) {
		/* 查询、空结果和列表共用两行高度，避免确认按钮随返回结果移动。 */
		--marketplace-impact-content-height: 88px;
	}
	.marketplace-operation-target {
		display: grid;
		grid-template-columns: auto minmax(0, 1fr) fit-content(32%);
		grid-template-areas: 'icon name version' 'icon package version';
		align-items: center;
		gap: 3px 10px;
		min-width: 0;
		padding: 12px;
		border: 1px solid color-mix(in srgb, var(--ui-primary) 16%, var(--ui-border));
		border-radius: 12px;
		background: color-mix(in srgb, var(--ui-primary) 6%, var(--ui-surface));
	}
	.marketplace-operation-target h3 {
		grid-area: name;
		min-width: 0;
		margin: 0;
		font-size: 17px;
		font-weight: 650;
		line-height: 1.3;
		overflow-wrap: anywhere;
	}
	.marketplace-operation-target__icon {
		display: grid;
		grid-area: icon;
		inline-size: 38px;
		block-size: 38px;
		place-items: center;
		border-radius: 8px;
		background: color-mix(in srgb, var(--ui-primary) 12%, transparent);
		color: var(--ui-primary);
	}
	.marketplace-operation-target__package {
		grid-area: package;
		min-width: 0;
		color: var(--ui-muted);
		font-size: 12px;
		line-height: 1.35;
	}
	.marketplace-operation-target__identifier {
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
		-webkit-user-select: all;
		user-select: all;
	}
	.marketplace-operation-target__version {
		display: block;
		grid-area: version;
		justify-self: end;
		min-width: 0;
		padding-block: 4px;
		font-size: 13px;
		font-variant-numeric: tabular-nums;
		line-height: 1.4;
		white-space: normal;
		overflow-wrap: anywhere;
		text-align: end;
	}
	@container (max-width: 340px) {
		.marketplace-operation-target {
			padding: 8px;
			column-gap: 8px;
		}
		.marketplace-operation-target h3 {
			font-size: 15px;
		}
		.marketplace-operation-target__icon {
			inline-size: 32px;
			block-size: 32px;
		}
		.marketplace-operation-target__version {
			padding-inline: 6px;
		}
	}
</style>
