<script setup lang="ts">
	import { Package } from '@lucide/vue';
	import { useTemplateRef, type Component } from 'vue';
	import { useI18n } from 'vue-i18n';
	import { UiBadge } from '../../ui/components/ui-components-api.js';

	defineProps<{
		name: string;
		pluginId: string;
		version?: string;
		icon?: Component;
		color?: string;
	}>();
	const details = useTemplateRef<HTMLDivElement>('details');
	defineExpose({ focus: () => details.value?.focus() });
	const { t } = useI18n({ useScope: 'global' });
</script>

<template>
	<div ref="details" class="marketplace-operation-details">
		<div class="marketplace-operation-target" :style="color ? { '--_op-accent': color } : undefined">
			<span class="marketplace-operation-target__icon" aria-hidden="true">
				<component :is="icon ?? Package" :size="20" :stroke-width="1.75" />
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
		--_op-accent: var(--ui-primary);
		display: grid;
		grid-template-columns: auto minmax(0, 1fr) fit-content(32%);
		grid-template-areas: 'icon name version' 'icon package version';
		align-items: center;
		gap: 2px 11px;
		min-width: 0;
		padding: 12px 14px;
		border: 1px solid color-mix(in srgb, var(--_op-accent) 22%, var(--ui-border));
		border-radius: 13px;
		background:
			radial-gradient(
				ellipse 65% 120% at 6% 0%,
				light-dark(rgba(255, 255, 255, 0.65), rgba(255, 255, 255, 0.06)),
				transparent 70%
			),
			linear-gradient(
				132deg,
				color-mix(in srgb, var(--_op-accent) 12%, light-dark(#ffffff, var(--ui-surface))),
				color-mix(in srgb, var(--_op-accent) 3%, light-dark(#ffffff, var(--ui-surface)))
			);
		box-shadow: inset 0 1px 0 light-dark(rgba(255, 255, 255, 0.88), rgba(255, 255, 255, 0.06));
	}
	.marketplace-operation-target h3 {
		grid-area: name;
		min-width: 0;
		margin: 0;
		font-size: 16px;
		font-weight: 660;
		line-height: 1.3;
		letter-spacing: -0.01em;
		overflow-wrap: anywhere;
	}
	.marketplace-operation-target__icon {
		display: grid;
		grid-area: icon;
		inline-size: 40px;
		block-size: 40px;
		place-items: center;
		border: 1px solid color-mix(in srgb, var(--_op-accent) 22%, light-dark(rgba(255, 255, 255, 0.9), transparent));
		border-radius: 11px;
		background: light-dark(rgba(255, 255, 255, 0.84), color-mix(in srgb, var(--_op-accent) 18%, var(--ui-surface)));
		color: var(--_op-accent);
		box-shadow:
			0 4px 10px -6px color-mix(in srgb, var(--_op-accent) 42%, transparent),
			inset 0 1px 0 light-dark(rgba(255, 255, 255, 0.96), rgba(255, 255, 255, 0.1));
	}
	.marketplace-operation-target__package {
		grid-area: package;
		min-width: 0;
		color: var(--ui-muted);
		font-size: 11.5px;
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
		font-size: 12px;
		font-weight: 580;
		font-variant-numeric: tabular-nums;
		line-height: 1.4;
		white-space: normal;
		overflow-wrap: anywhere;
		text-align: end;
	}
	@container (max-width: 340px) {
		.marketplace-operation-target {
			padding: 10px;
			column-gap: 9px;
		}
		.marketplace-operation-target h3 {
			font-size: 15px;
		}
		.marketplace-operation-target__icon {
			inline-size: 34px;
			block-size: 34px;
		}
		.marketplace-operation-target__version {
			padding-inline: 6px;
		}
	}
</style>
